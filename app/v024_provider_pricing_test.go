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
	second := legacy
	second.Id, second.Index, second.RateCapacity = "10-777", 777, 100
	_, err := k.SetProvider(ctx, second)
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
