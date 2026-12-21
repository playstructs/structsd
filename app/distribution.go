package app

import (
	"bytes"
	"context"
	"reflect"

	"cosmossdk.io/core/store"
	"cosmossdk.io/depinject"
	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"

	"structs/x/structs/keeper"
)

// The SDK checks BlockedAddr when selecting a withdrawal destination. That
// interface has no context to look up a depot. Bind only x/distribution's
// store, where both the preference and the live vault index are available.
func (app *App) distributionConfig() depinject.Config {
	return depinject.Configs(
		depinject.Supply(&app.StructsKeeper),
		depinject.ProvideInModule(distrtypes.ModuleName, ProvideDistributionStore),
		// KVStoreService and KVStore are both aliases of unnamed interfaces.
		// Use their actual type name for depinject's module-scoped binding.
		depinject.BindInterfaceInModule(distrtypes.ModuleName,
			reflect.TypeFor[store.KVStoreService]().String(), "structs/app/app.DistributionStore"),
	)
}

type DistributionStore struct {
	store.KVStoreService
	structs *keeper.Keeper
}

func ProvideDistributionStore(key *storetypes.KVStoreKey, structs *keeper.Keeper) DistributionStore {
	// Structs itself depends on distribution. Use the keeper only when the
	// store is opened after injection, as with the IBC keeper getter.
	return DistributionStore{runtime.NewKVStoreService(key), structs}
}

func (s DistributionStore) OpenKVStore(ctx context.Context) store.KVStore {
	return withdrawalStore{KVStore: s.KVStoreService.OpenKVStore(ctx), structs: s.structs, ctx: ctx}
}

type withdrawalStore struct {
	store.KVStore
	structs *keeper.Keeper
	ctx     context.Context
}

func (s withdrawalStore) depotPreference(key, value []byte) (bool, error) {
	if len(value) == 0 || !bytes.HasPrefix(key, distrtypes.DelegatorWithdrawAddrPrefix) {
		return false, nil
	}
	id, err := s.structs.FleetDepotVaultID(s.ctx, value)
	return id != "", err
}

func (s withdrawalStore) Set(key, value []byte) error {
	depot, err := s.depotPreference(key, value)
	if err != nil {
		return err
	}
	if depot {
		return sdkerrors.ErrUnauthorized.Wrap("fleet depot cannot receive staking rewards")
	}
	return s.KVStore.Set(key, value)
}

// A valid preference can predate the guild. Treat it as unset once it points
// to a depot, so GetDelegatorWithdrawAddr selects the owner and the SDK still
// applies its ordinary blocked-address policy. Leave iteration and export
// unchanged. No scan or rewrite is needed when the guild is founded.
func (s withdrawalStore) Get(key []byte) ([]byte, error) {
	value, err := s.KVStore.Get(key)
	if err != nil {
		return nil, err
	}
	depot, err := s.depotPreference(key, value)
	if err != nil || depot {
		return nil, err
	}
	return value, nil
}
