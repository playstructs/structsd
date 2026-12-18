package app_test

import (
	"testing"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/stretchr/testify/require"

	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Exercise both repairs through the cached handler and the same eligibility
// checks used by the market and construction.
func TestV24RepairFleetState(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 2)
	ctx = ctx.WithBlockHeight(500).WithBlockTime(time.Unix(20000*86400, 0).UTC()).WithHeaderHash(make([]byte, 32))
	k := b.StructsKeeper
	require.NoError(t, k.AdvanceProduction(ctx))
	_, owner := powerBudgetPlayer(t, b, ctx, 1)
	_, visitor := powerBudgetPlayer(t, b, ctx, 1)
	cc := k.NewCurrentContext(ctx)
	p := cc.GetPlayer(owner.ID())
	tank, found := cc.GetStructType(9)
	require.True(t, found)
	hull, err := cc.InitiateStruct(p.GetPrimaryAddress(), p, tank, types.Ambit_land, 0)
	require.NoError(t, err)
	p.StructsLoadDecrement(tank.StructType.BuildDraw)
	hull.StatusAddBuilt()
	hull.GoOnline()
	require.NoError(t, cc.CommitAll())
	_, err = k.EndBlocker(ctx)
	require.NoError(t, err)

	planet, found := k.GetPlanet(ctx, owner.GetPlanetId())
	require.True(t, found)
	fleet, found := k.GetFleet(ctx, owner.GetFleetId())
	require.True(t, found)
	planet.LocationListLast = visitor.GetFleetId()
	k.SetPlanet(ctx, planet)
	fleet.Space[0], fleet.Air[0], fleet.Water[0] = hull.ID(), hull.ID(), hull.ID()
	k.SetFleet(ctx, fleet)
	// An assignment to a swept target is inert. The upgrade must preserve
	// both sides of it even when this defender's slots need correction.
	k.SetStructDefender(ctx, "5-999999", 999999, hull.ID())
	check := keeper.FleetAndDefenseConsistencyInvariant(k)
	_, broken := check(ctx)
	require.True(t, broken)
	sell := func() string {
		work, err := k.FleetDepotSellWork(ctx, &types.QueryFleetDepotSellWorkRequest{StructId: hull.ID()})
		require.NoError(t, err)
		return work.BlockedReason
	}
	build := func() error {
		cc := k.NewCurrentContext(ctx)
		f, err := cc.GetExistingFleet(fleet.Id)
		require.NoError(t, err)
		air, ok := cc.GetStructType(5)
		require.True(t, ok)
		s := types.CreateBaseStruct(5, p.GetPrimaryAddress(), p.ID(), types.ObjectType_fleet, types.Ambit_air)
		return f.BuildInitiateReadiness(&s, air, types.Ambit_air, 0)
	}
	require.Contains(t, sell(), "planet_unavailable")
	require.ErrorContains(t, build(), "already has a struct")

	keepers := delegationUpgradeKeepers(b)
	keepers.CircuitKeeper = &b.CircuitBreakerKeeper
	handler := v24.CreateUpgradeHandler(b.ModuleManager, b.Configurator(), keepers)
	plan := upgradetypes.Plan{Name: v24.UpgradeName}
	vm := b.ModuleManager.GetVersionMap()
	// Production conversion runs after the repairs. A failure there must
	// also roll back the earlier writes and their events.
	before := len(ctx.EventManager().Events())
	_, err = handler(ctx.WithChainID(""), plan, vm)
	require.ErrorContains(t, err, "invalid upgrade header")
	require.Len(t, ctx.EventManager().Events(), before)
	require.Contains(t, sell(), "planet_unavailable")
	require.ErrorContains(t, build(), "already has a struct")
	_, found = k.GetStructDefender(ctx, "5-999999", hull.ID())
	require.True(t, found)

	_, err = handler(ctx, plan, vm)
	require.NoError(t, err)
	message, broken := check(ctx)
	require.False(t, broken, message)
	require.Empty(t, sell())
	require.NoError(t, build())
	_, found = k.GetStructDefender(ctx, "5-999999", hull.ID())
	require.True(t, found)
	require.Equal(t, uint64(999999), k.GetStructAttribute(ctx, hull.ProtectedStructIndexAttributeId))
	got, found := k.GetFleet(ctx, fleet.Id)
	require.True(t, found)
	fleet.Space[0], fleet.Air[0], fleet.Water[0] = "", "", ""
	require.Equal(t, fleet, got)
}
