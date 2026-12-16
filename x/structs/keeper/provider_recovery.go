package keeper

import (
	"context"

	"cosmossdk.io/store/prefix"
	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/runtime"

	"structs/x/structs/types"
)

func (k Keeper) recoveryStore(ctx context.Context) prefix.Store {
	return prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.ProviderRecoveryKey))
}

func (k Keeper) SetProviderRecovery(ctx context.Context, r types.ProviderRecovery) {
	k.recoveryStore(ctx).Set([]byte(r.ProviderId), k.cdc.MustMarshal(&r))
}

func (k Keeper) GetProviderRecovery(ctx context.Context, id string) (r types.ProviderRecovery, found bool) {
	if !ObjectIdHasType(id, types.ObjectType_provider) {
		return r, false
	}
	data := k.recoveryStore(ctx).Get([]byte(id))
	if data == nil {
		return r, false
	}
	k.cdc.MustUnmarshal(data, &r)
	return r, r.ProviderId == id
}

// GetAllProviderRecoveries is only for genesis export.
func (k Keeper) GetAllProviderRecoveries(ctx context.Context) (records []types.ProviderRecovery) {
	it := storetypes.KVStorePrefixIterator(k.recoveryStore(ctx), nil)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		var r types.ProviderRecovery
		k.cdc.MustUnmarshal(it.Value(), &r)
		records = append(records, r)
	}
	return records
}

// Only called after every agreement has settled. Validate both payouts before
// sending either. Paying directly avoids letting stray assets enter another pool.
func (cc *CurrentContext) drainProviderPools(r types.ProviderRecovery, operation string) (bool, error) {
	collateral := GetProviderCollateralPoolLocation(r.ProviderId)
	earnings := GetProviderEarningsPoolLocation(r.ProviderId)
	c, err := cc.k.planSweep(cc.ctx, collateral, r.RateDenom, nil)
	if err != nil {
		return false, err
	}
	e, err := cc.k.planSweep(cc.ctx, earnings, r.RateDenom, nil)
	if err != nil {
		return false, err
	}
	if c.coins.IsZero() && e.coins.IsZero() && !c.incomplete && !e.incomplete {
		return false, nil
	}
	if err := cc.k.bankKeeper.IsSendEnabledCoins(cc.ctx, c.coins.Add(e.coins...)...); err != nil {
		return false, err
	}
	vaults, err := cc.EnsureVaults(r.OwnerId)
	if err != nil {
		return false, err
	}
	if err := cc.k.paySweep(cc.ctx, c, collateral, vaults[0], operation, r.ProviderId); err != nil {
		return false, err
	}
	if err := cc.k.paySweep(cc.ctx, e, earnings, vaults[0], operation, r.ProviderId); err != nil {
		return false, err
	}
	return c.incomplete || e.incomplete, nil
}
