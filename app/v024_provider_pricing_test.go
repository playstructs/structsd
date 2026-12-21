package app_test

import (
	"testing"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestV24ProviderPricingPreservesFundedAgreements(t *testing.T) {
	b, ctx, id, ids, _ := setupFundedAgreements(t, 2)
	k := b.StructsKeeper
	legacy, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	require.Zero(t, legacy.RateCapacity, "fixture must use the legacy wire format")
	legacy.CollateralReserve = ""
	_, err := k.SetProvider(ctx, legacy)
	require.NoError(t, err)
	second := legacy
	second.Id, second.Index, second.RateCapacity = "10-777", 777, 100
	_, err = k.SetProvider(ctx, second)
	require.NoError(t, err)
	require.NoError(t, b.UpgradeKeeper.SetModuleVersionMap(ctx, b.ModuleManager.GetVersionMap()))
	plan := upgradetypes.Plan{Name: v24.UpgradeName, Height: ctx.BlockHeight() + 1}
	require.NoError(t, b.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	header := ctx.HeaderInfo()
	header.Height = plan.Height
	ctx = ctx.WithBlockHeight(plan.Height).WithHeaderInfo(header).WithEventManager(sdk.NewEventManager())
	agreements := k.GetAllAgreement(ctx)
	require.Len(t, ids, 2)
	before := k.NewCurrentContext(ctx).GetProvider(id)
	load, checkpoint := before.GetAgreementLoad(), before.GetCheckpointBlock()
	pool := keeper.GetProviderCollateralPoolLocation(id)
	collateral := b.BankKeeper.GetBalance(ctx, pool, "ualpha")
	require.Equal(t, "42ualpha", collateral.String())
	owed := k.ProviderCollateralObligation(ctx, legacy)
	require.NoError(t, b.UpgradeKeeper.ApplyUpgrade(ctx, plan))

	legacy.RateCapacity = 1
	legacy.CollateralReserve = "42.000000000000000000"
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	require.Equal(t, legacy, p)
	retained, ok := k.GetProvider(ctx, second.Id)
	require.True(t, ok)
	require.Equal(t, second, retained)
	require.Equal(t, agreements, k.GetAllAgreement(ctx))
	after := k.NewCurrentContext(ctx).GetProvider(id)
	require.Equal(t, load, after.GetAgreementLoad())
	require.Equal(t, checkpoint, after.GetCheckpointBlock())
	require.Equal(t, collateral, b.BankKeeper.GetBalance(ctx, pool, "ualpha"))
	require.Equal(t, owed, k.ProviderCollateralObligation(ctx, p))
	events := 0
	for _, event := range ctx.EventManager().ABCIEvents() {
		if event.Type == "structs.structs.EventProvider" {
			decoded, err := sdk.ParseTypedEvent(event)
			require.NoError(t, err)
			require.Equal(t, &legacy, decoded.(*types.EventProvider).Provider)
			events++
		}
	}
	require.Equal(t, 1, events)
}

// An upgrade handler's error halts the chain, so a legacy provider the ledger
// cannot reconstruct is reported and set aside instead of refusing the upgrade.
// Derived state is rebuilt from the primary rows. An underfunded pool retains
// its original contracts and holds all remaining funds for those consumers.
func TestV24RepairsOrSetsAsideLegacyProvider(t *testing.T) {
	for _, fault := range []string{"deficit", "future", "missing index", "missing agreement", "high load", "low load", "ledger", "missing owner"} {
		t.Run(fault, func(t *testing.T) {
			b, ctx, id, ids, _ := setupFundedAgreements(t, 2)
			k := b.StructsKeeper
			p, found := k.GetProvider(ctx, id)
			require.True(t, found)
			p.CollateralReserve = ""
			switch fault {
			case "deficit":
				// Both immediate refunds still fit at the next block, but the
				// unbilled checkpoint reserve is one coin short.
				require.NoError(t, b.BankKeeper.SendCoinsFromAccountToModule(ctx, keeper.GetProviderCollateralPoolLocation(id), types.ModuleName, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))))
			case "future":
				k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_checkpointBlock, id), 99)
			case "missing index":
				require.NoError(t, k.RemoveAgreementProviderIndex(ctx, id, ids[0]))
			case "missing agreement":
				require.NoError(t, k.SetAgreementProviderIndex(ctx, id, "11-999"))
			case "high load":
				k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, id), 3)
			case "low load":
				k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, id), 1)
			case "ledger":
				p.CollateralReserve = "41.000000000000000000"
			case "missing owner":
				p.Owner = "1-999999"
			}
			_, err := k.SetProvider(ctx, p)
			require.NoError(t, err)
			current := ctx.WithBlockHeight(ctx.BlockHeight() + 1)
			pool := keeper.GetProviderCollateralPoolLocation(id)
			held := b.BankKeeper.GetBalance(current, pool, "ualpha")
			agreements := k.GetAllAgreement(current)
			keepers := delegationUpgradeKeepers(b)
			keepers.CircuitKeeper = &b.CircuitBreakerKeeper
			handler := v24.CreateUpgradeHandler(b.ModuleManager, b.Configurator(), keepers)
			_, err = handler(current, upgradetypes.Plan{Name: v24.UpgradeName}, b.ModuleManager.GetVersionMap())
			require.NoError(t, err)

			after, found := k.GetProvider(current, id)
			require.True(t, found)
			want := "42.000000000000000000"
			if fault == "deficit" {
				want = "41.000000000000000000"
				require.Equal(t, "41ualpha", held.String(), "the shortfall is reported, never repaired")
			} else {
				require.Equal(t, "42ualpha", held.String())
			}
			require.Equal(t, want, after.CollateralReserve)
			require.Equal(t, uint64(1), after.RateCapacity)
			require.Equal(t, held, b.BankKeeper.GetBalance(current, pool, "ualpha"))
			require.Equal(t, agreements, k.GetAllAgreement(current))
			repaired := fault == "missing index" || fault == "missing agreement" || fault == "high load" || fault == "low load"
			require.Equal(t, !repaired, after.ReserveSetAside)
			require.Equal(t, uint64(2), k.NewCurrentContext(current).GetProvider(id).GetAgreementLoad())
			require.ElementsMatch(t, ids, k.GetAllAgreementIdByProviderIndex(current, id))
			message, broken := keeper.ProviderCollateralSolvencyInvariant(k)(current)
			require.Equal(t, !repaired, broken, message)
			if fault == "deficit" {
				require.Contains(t, message, "deficit 1")
			}
			require.NoError(t, k.AuditProviderReserves(current, true), "restart preserves the exception")
		})
	}
}
