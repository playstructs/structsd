package keeper

import (
	"fmt"
	stdmath "math"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

// Only migration and full audits read every agreement. Price from primary rows
// so an incomplete secondary index cannot hide a consumer. Iterate providers
// and each provider's agreements in store order, never in map order.
func agreementsByProvider(rows []types.Agreement) map[string][]types.Agreement {
	grouped := make(map[string][]types.Agreement)
	for _, a := range rows {
		grouped[a.ProviderId] = append(grouped[a.ProviderId], a)
	}
	return grouped
}

// The live finalizer relies on both the total load and the provider prefix.
// Reconcile both from the same primary rows before the first checkpoint.
func (cache *ProviderCache) reconcileAgreementLoad(rows []types.Agreement, repair bool) error {
	k, ctx := cache.CC.k, cache.CC.ctx
	ids := k.GetAllAgreementIdByProviderIndex(ctx, cache.ID())
	index := make(map[string]bool, len(ids))
	for _, id := range ids {
		index[id] = true
	}
	var load uint64
	var overflow bool
	for _, a := range rows {
		if repair && !k.hasAgreementExpiration(ctx, a) {
			if err := k.SetAgreementExpirationIndex(ctx, a.EndBlock, a.Id); err != nil {
				return err
			}
			k.Logger().Info("restored agreement expiration", "agreementId", a.Id, "endBlock", a.EndBlock)
		}
		if !index[a.Id] {
			if !repair {
				return fmt.Errorf("agreement %s missing provider index", a.Id)
			}
			if err := k.SetAgreementProviderIndex(ctx, cache.ID(), a.Id); err != nil {
				return err
			}
			k.Logger().Info("restored agreement provider index", "agreementId", a.Id, "providerId", cache.ID())
		}
		delete(index, a.Id)
		if a.Capacity > stdmath.MaxUint64-load {
			overflow = true
			continue
		}
		load += a.Capacity
	}
	for _, id := range ids {
		if !index[id] {
			continue
		}
		if !repair {
			return fmt.Errorf("provider %s invalid agreement index %s", cache.ID(), id)
		}
		if err := k.RemoveAgreementProviderIndex(ctx, cache.ID(), id); err != nil {
			return err
		}
		k.Logger().Info("removed stale agreement provider index", "agreementId", id, "providerId", cache.ID())
	}
	if overflow {
		return fmt.Errorf("provider %s load overflow", cache.ID())
	}
	if stored := cache.GetAgreementLoad(); load != stored {
		if !repair {
			return fmt.Errorf("provider %s inconsistent load: expected %d, got %d", cache.ID(), load, stored)
		}
		k.Logger().Info("reconciled provider load", "providerId", cache.ID(), "old", stored, "new", load)
		cache.CC.SetGridAttribute(cache.AgreementLoadAttributeId, load)
	}
	return nil
}

type reserveCheck uint8

const (
	auditReserve reserveCheck = iota
	migrateReserve
	importReserve
)

// Only import may carry an unresolved pool without repricing it. Migration
// and the direct invariant must diagnose the original liability and any deficit.
func (cache *ProviderCache) checkReserve(rows []types.Agreement, mode reserveCheck) error {
	cc, p := cache.CC, cache.GetProvider()
	reserve, pending, err := p.Accounting()
	if err != nil {
		return err
	}
	expected := reserve
	if !p.ReserveSetAside || mode != importReserve {
		for _, a := range rows {
			if _, err := cc.GetExistingAssetOwner(a.Owner); err != nil {
				return err
			}
		}
		// Legacy genesis can contain idle offers without a funded ledger.
		// The direct check also verifies their readiness for a first deposit.
		if mode != importReserve || len(rows) > 0 || p.PendingEarnings != "" {
			if _, err := cc.GetExistingAssetOwner(p.Owner); err != nil {
				return err
			}
			if err := p.ValidateTerms(); err != nil {
				return err
			}
		}
		height := uint64(sdk.UnwrapSDKContext(cc.ctx).BlockHeight())
		expected, _, err = p.ReserveAtCheckpoint(rows, cache.GetCheckpointBlock(), height)
		if err != nil {
			return err
		}
		if mode != auditReserve && p.CollateralReserve == "" {
			reserve = expected
		}
	}
	// A set-aside may include historical excess, or be smaller than the
	// obligation. An audit must protect the larger of the two.
	required := reserve
	if expected.GT(reserve) {
		required = expected
	}
	whole, err := required.Ceil().TruncateInt().SafeAdd(pending)
	if err != nil {
		return err
	}
	if whole.IsPositive() {
		if err := sdk.ValidateDenom(p.Rate.Denom); err != nil {
			return err
		}
		held := cc.k.bankKeeper.SpendableCoin(cc.ctx, cache.GetCollateralPoolLocation(), p.Rate.Denom).Amount
		if held.LT(whole) {
			return fmt.Errorf("collateral pool holds %s%s but owes %s%s (deficit %s)", held, p.Rate.Denom, whole, p.Rate.Denom, whole.Sub(held))
		}
	}
	if reserve.LT(expected) || (!p.ReserveSetAside && reserve.GT(expected)) {
		return fmt.Errorf("reserve mismatch: expected %s, got %s", expected, reserve)
	}
	if mode != auditReserve {
		cache.setReserve(reserve)
	}
	return nil
}

// AuditProviderReserves initializes legacy genesis ledgers or verifies the
// committed state. An unresolved set-aside always needs operator attention.
func (k Keeper) AuditProviderReserves(ctx sdk.Context, initialize bool) error {
	cc := k.NewCurrentContext(ctx)
	state := types.GenesisState{ProviderList: k.GetAllProvider(ctx), AgreementList: k.GetAllAgreement(ctx)}
	if err := state.ValidateProviderPricing(); err != nil {
		return err
	}
	rows := agreementsByProvider(state.AgreementList)
	mode := auditReserve
	if initialize {
		mode = importReserve
	}
	var unresolved string
	for _, p := range state.ProviderList {
		cache := cc.GetProvider(p.Id)
		cache.Provider, cache.ProviderLoaded = p, true
		if err := cache.reconcileAgreementLoad(rows[p.Id], false); err != nil {
			return err
		}
		if err := cache.checkReserve(rows[p.Id], mode); err != nil {
			return fmt.Errorf("provider %s: %w", p.Id, err)
		}
		if p.ReserveSetAside && unresolved == "" {
			unresolved = p.Id
		}
	}
	if initialize {
		return cc.CommitAll()
	}
	if unresolved != "" {
		return fmt.Errorf("provider %s reserve set aside", unresolved)
	}
	return nil
}

// MigrateProviderReserves repairs derived state even when pricing or backing
// cannot be verified. A separate cache branch per provider keeps the upgrade
// moving without lending an unresolved provider any new principal.
func (k Keeper) MigrateProviderReserves(ctx sdk.Context) {
	logger := k.Logger().With("phase", "provider_reserves")
	rows := agreementsByProvider(k.GetAllAgreement(ctx))
	for _, p := range k.GetAllProvider(ctx) {
		branch, write := ctx.CacheContext()
		cc := k.NewCurrentContext(branch.WithValue(deferPermissionCleanupKey{}, true))
		cache := cc.GetProvider(p.Id)
		cache.Provider, cache.ProviderLoaded = p, true
		if p.RateCapacity == 0 {
			cache.Provider.RateCapacity = 1
			cache.Changed = true
		}
		err := cache.reconcileAgreementLoad(rows[p.Id], true)
		if err == nil {
			err = (types.GenesisState{ProviderList: []types.Provider{p}}).ValidateProviderPricing()
		}
		if err == nil {
			err = cache.checkReserve(rows[p.Id], migrateReserve)
		}
		if err != nil {
			logger.Error("provider reserve set aside", "providerId", p.Id, "error", err)
			cache.setAsideReserve()
			// A missed expiry will never be visited again. Settle it under
			// the hold before a height-preserving export can strand the row.
			// Agreements due today belong to the normal EndBlocker.
			for _, a := range rows[p.Id] {
				if a.EndBlock >= uint64(ctx.BlockHeight()) {
					continue
				}
				agreement := cc.GetAgreement(a.Id)
				if !agreement.LoadAgreement() {
					continue
				}
				if err := agreement.Expire(); err != nil {
					logger.Error("overdue agreement could not be settled", "agreementId", a.Id, "error", err)
				}
			}
		}
		if err := cc.CommitAll(); err != nil {
			logger.Error("provider reserve left uninitialized", "providerId", p.Id, "error", err)
			continue
		}
		write()
	}
}

// Keep all available collateral under consumer protection. Agreement rows
// retain the nominal obligations, including any historical funding gap.
func (cache *ProviderCache) setAsideReserve() {
	cc, p := cache.CC, cache.GetProvider()
	_, pending, err := p.Accounting()
	if err != nil {
		// Preserve unreadable ledger fields for repair. Never turn a corrupt
		// pending claim into permission to pay out the pool.
		cc.k.Logger().Error("invalid provider ledger", "providerId", p.Id, "error", err)
	} else {
		reserve := math.ZeroInt()
		if sdk.ValidateDenom(p.Rate.Denom) == nil {
			held := cc.k.bankKeeper.SpendableCoin(cc.ctx, cache.GetCollateralPoolLocation(), p.Rate.Denom).Amount
			if held.GT(pending) {
				reserve = held.Sub(pending)
			}
		}
		cache.setReserve(math.LegacyNewDecFromInt(reserve))
	}
	cache.Provider.ReserveSetAside = true
	cache.Changed = true
}
