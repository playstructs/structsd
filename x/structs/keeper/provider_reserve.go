package keeper

import (
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

// Recompute independently of the running ledger. Only the issuer's exceptional
// confiscation path and full audits read the provider's agreement index.
func (cc *CurrentContext) checkProviderReserve(p types.Provider, initialize bool) (math.Int, error) {
	zero := math.ZeroInt()
	cache := cc.GetProvider(p.Id)
	if p.ReserveSetAside {
		// Its agreements could not be priced at the upgrade, so the stored
		// reserve is the pool it held then. Only its funding can be checked.
		reserve, pending, err := p.Accounting()
		if err != nil {
			return zero, err
		}
		return reserve.Ceil().TruncateInt().SafeAdd(pending)
	}
	ids := cc.k.GetAllAgreementIdByProviderIndex(cc.ctx, p.Id)
	rows := make([]types.Agreement, 0, len(ids))
	for _, id := range ids {
		a, ok := cc.k.GetAgreement(cc.ctx, id)
		if !ok || a.Id != id || a.ProviderId != p.Id {
			return zero, fmt.Errorf("provider %s invalid agreement index %s", p.Id, id)
		}
		if _, err := cc.GetExistingAssetOwner(a.Owner); err != nil {
			return zero, err
		}
		rows = append(rows, a)
	}
	if len(rows) > 0 || p.PendingEarnings != "" {
		if _, err := cc.GetExistingAssetOwner(p.Owner); err != nil {
			return zero, err
		}
		if err := types.ValidateProviderRate(p.Rate); err != nil {
			return zero, err
		}
		if err := p.ValidatePenalties(); err != nil {
			return zero, err
		}
	}
	height := uint64(sdk.UnwrapSDKContext(cc.ctx).BlockHeight())
	expected, load, err := p.ReserveAtCheckpoint(rows, cache.GetCheckpointBlock(), height)
	if err != nil {
		return zero, err
	}
	if load != cache.GetAgreementLoad() {
		return zero, fmt.Errorf("provider %s inconsistent load: expected %d, got %d", p.Id, load, cache.GetAgreementLoad())
	}
	reserve, pending, err := p.Accounting()
	if err != nil {
		return zero, err
	}
	if initialize && p.CollateralReserve == "" {
		reserve = expected
	}
	if !expected.Equal(reserve) {
		return zero, fmt.Errorf("provider %s reserve mismatch: expected %s, got %s", p.Id, expected, reserve)
	}
	required, err := reserve.Ceil().TruncateInt().SafeAdd(pending)
	if err != nil {
		return zero, err
	}
	if initialize {
		if p.RateCapacity == 0 {
			cache.Provider.RateCapacity = 1
			cache.Changed = true
		}
		cache.setReserve(expected)
	}
	return required, nil
}

// AuditProviderReserves is for genesis, upgrades and the registered invariant
// only. Check primary rows too, so an orphan cannot hide behind a missing index.
func (k Keeper) AuditProviderReserves(ctx sdk.Context, initialize bool) error {
	cc := k.NewCurrentContext(ctx)
	providers := k.GetAllProvider(ctx)
	state := types.GenesisState{ProviderList: providers, AgreementList: k.GetAllAgreement(ctx)}
	if err := state.ValidateProviderPricing(); err != nil {
		return err
	}
	for _, a := range state.AgreementList {
		if !k.hasAgreementProviderIndex(ctx, a.ProviderId, a.Id) {
			return fmt.Errorf("agreement %s missing provider index", a.Id)
		}
	}
	for _, p := range providers {
		cache := cc.GetProvider(p.Id)
		cache.Provider, cache.ProviderLoaded = p, true
		required, err := cc.checkProviderReserve(p, initialize)
		if err != nil {
			return fmt.Errorf("provider %s: %w", p.Id, err)
		}
		if required.IsZero() {
			continue
		}
		held := k.bankKeeper.SpendableCoin(ctx, cache.GetCollateralPoolLocation(), p.Rate.Denom).Amount
		if held.LT(required) {
			return fmt.Errorf("provider %s collateral pool holds %s%s but owes %s%s (deficit %s)", p.Id, held, p.Rate.Denom, required, p.Rate.Denom, required.Sub(held))
		}
	}
	if initialize {
		cc.CommitAll()
	}
	return nil
}

// MigrateProviderReserves initializes the ledger in the v0.24.0 upgrade, whose
// errors halt the chain, so each provider converts in its own branch. One whose
// legacy rows cannot be priced is set aside rather than refusing the upgrade:
// its whole collateral balance is reserved, so consumers keep first claim and
// its revenue waits for a repair. A historical shortfall is reported, never
// repaired from a new deposit.
func (k Keeper) MigrateProviderReserves(ctx sdk.Context) {
	logger := k.Logger().With("phase", "provider_reserves")
	for _, a := range k.GetAllAgreement(ctx) {
		if !k.hasAgreementProviderIndex(ctx, a.ProviderId, a.Id) {
			logger.Error("agreement missing provider index", "agreementId", a.Id, "providerId", a.ProviderId)
		}
	}
	for _, p := range k.GetAllProvider(ctx) {
		branch, write := ctx.CacheContext()
		err := k.initializeProviderReserve(branch, p)
		if err != nil {
			logger.Error("provider reserve set aside", "providerId", p.Id, "error", err)
			branch, write = ctx.CacheContext()
			err = k.setAsideProviderReserve(branch, p)
		}
		if err != nil {
			logger.Error("provider reserve left uninitialized", "providerId", p.Id, "error", err)
			continue
		}
		write()
	}
}

func (k Keeper) initializeProviderReserve(ctx sdk.Context, p types.Provider) error {
	if err := (types.GenesisState{ProviderList: []types.Provider{p}}).ValidateProviderPricing(); err != nil {
		return err
	}
	cc := k.NewCurrentContext(ctx)
	cache := cc.GetProvider(p.Id)
	cache.Provider, cache.ProviderLoaded = p, true
	required, err := cc.checkProviderReserve(p, true)
	if err != nil {
		return err
	}
	if required.IsPositive() {
		held := k.bankKeeper.SpendableCoin(ctx, cache.GetCollateralPoolLocation(), p.Rate.Denom).Amount
		if held.LT(required) {
			k.Logger().Error("provider collateral pool short at upgrade", "providerId", p.Id,
				"held", held.String(), "owed", required.String(), "denom", p.Rate.Denom)
		}
	}
	return cc.CommitAll()
}

func (k Keeper) setAsideProviderReserve(ctx sdk.Context, p types.Provider) error {
	_, pending, err := p.Accounting()
	if err != nil {
		return err
	}
	cc := k.NewCurrentContext(ctx)
	cache := cc.GetProvider(p.Id)
	cache.Provider, cache.ProviderLoaded = p, true
	reserve := math.ZeroInt()
	if p.Rate.Denom != "" {
		reserve = k.bankKeeper.SpendableCoin(ctx, cache.GetCollateralPoolLocation(), p.Rate.Denom).Amount.Sub(pending)
	}
	if !reserve.IsPositive() {
		reserve = math.ZeroInt()
	}
	cache.setReserve(math.LegacyNewDecFromInt(reserve))
	cache.Provider.ReserveSetAside = true
	cache.Changed = true
	if p.RateCapacity == 0 {
		cache.Provider.RateCapacity = 1
		cache.Changed = true
	}
	return cc.CommitAll()
}
