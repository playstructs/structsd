package v0_24_0

import (
	"context"
	"fmt"

	storetypes "cosmossdk.io/store/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"structs/app/ibcpolicy"
	"structs/app/upgrades"
	"structs/x/structs/types"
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
		if err := ibcpolicy.MigrateCircuit(cached, keepers.CircuitKeeper); err != nil {
			return nil, err
		}
		// Legacy rates were per mW. Materialize the unit for queries,
		// exports and event consumers without touching active agreements,
		// checkpoint clocks, grid loads or pool balances.
		for _, provider := range keepers.StructsKeeper.GetAllProvider(cached) {
			if provider.RateCapacity == 0 {
				provider.RateCapacity = 1
				if _, err := keepers.StructsKeeper.SetProvider(cached, provider); err != nil {
					return nil, err
				}
			}
		}
		// The catalog is persisted. Price in-flight Command builds with
		// the same range as fresh genesis before emitting replacement jobs.
		command, ok := keepers.StructsKeeper.GetStructType(cached, types.CommandStructTypeId)
		if !ok || command.Id != types.CommandStructTypeId || command.Type != types.CommandStruct {
			return nil, fmt.Errorf("missing or invalid Command Ship type")
		}
		if command.BuildDifficulty != types.CommandBuildRange {
			command.BuildDifficulty = types.CommandBuildRange
			keepers.StructsKeeper.SetStructType(cached, command)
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
