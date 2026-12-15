package v0_24_0

import (
	"context"

	storetypes "cosmossdk.io/store/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"structs/app/upgrades"
)

// CreateUpgradeHandler runs the SDK module migrations. The v0.23.0 baseline
// already includes the economy conversion and planet sector backfill.
func CreateUpgradeHandler(
	mm *module.Manager,
	configurator module.Configurator,
	keepers *upgrades.Keepers,
) upgradetypes.UpgradeHandler {
	return func(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
		cached, commit := sdk.UnwrapSDKContext(ctx).CacheContext()
		vm, err := mm.RunMigrations(cached, configurator, fromVM)
		if err != nil {
			return nil, err
		}
		if err := keepers.StructsKeeper.MigrateProduction(cached); err != nil {
			return nil, err
		}
		commit()
		return vm, nil
	}
}

func NewUpgrade() upgrades.Upgrade {
	return upgrades.Upgrade{
		UpgradeName:          UpgradeName,
		CreateUpgradeHandler: CreateUpgradeHandler,
		StoreUpgrades:        storetypes.StoreUpgrades{},
	}
}
