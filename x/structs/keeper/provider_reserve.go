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
