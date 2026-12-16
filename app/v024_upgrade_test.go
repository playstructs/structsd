package app_test

import (
	circuittypes "cosmossdk.io/x/circuit/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	"github.com/stretchr/testify/require"
	"testing"
	"time"

	v23 "structs/app/upgrades/v0_23_0"
	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/types"
)

func TestV24RegisteredUpgradePreservesCurrentState(t *testing.T) {
	bApp, ctx := setupJailGateApp(t)
	header := ctx.HeaderInfo()
	header.Height = ctx.BlockHeight()
	ctx = ctx.WithHeaderInfo(header)
	keeper := bApp.UpgradeKeeper
	require.Equal(t, "v0.24.0", v24.UpgradeName)
	require.True(t, keeper.HasHandler(v24.UpgradeName))
	require.Empty(t, v24.NewUpgrade().StoreUpgrades)

	// Include the manually wired IBC modules omitted by the genesis helper.
	require.NoError(t, keeper.SetModuleVersionMap(ctx, bApp.ModuleManager.GetVersionMap()))
	bApp.StructsKeeper.SetPlanet(ctx, types.Planet{Id: "2-991", Name: "Legacy", MaxOre: 123})
	previous := upgradetypes.Plan{Name: v23.UpgradeName, Height: ctx.BlockHeight()}
	require.NoError(t, keeper.ScheduleUpgrade(ctx, previous))
	require.NoError(t, keeper.ApplyUpgrade(ctx, previous))
	planet, found := bApp.StructsKeeper.GetPlanet(ctx, "2-991")
	require.True(t, found)
	require.True(t, types.IsPlanetSector(planet.Sector))

	// A synthetic unassigned planet makes a replay of the otherwise idempotent
	// v0.23.0 backfill visible in the state comparison.
	bApp.StructsKeeper.SetPlanet(ctx, types.Planet{Id: "2-992"})
	beforeVM, err := keeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	before, err := bApp.ModuleManager.ExportGenesisForModules(ctx, bApp.AppCodec(), []string{types.ModuleName})
	require.NoError(t, err)

	plan := upgradetypes.Plan{Name: v24.UpgradeName, Height: previous.Height + 1}
	require.NoError(t, keeper.ScheduleUpgrade(ctx, plan))
	header.Height = plan.Height
	ctx = ctx.WithBlockHeight(plan.Height).WithHeaderInfo(header)
	require.NoError(t, keeper.ApplyUpgrade(ctx, plan))

	afterVM, err := keeper.GetModuleVersionMap(ctx)
	require.NoError(t, err)
	require.Equal(t, beforeVM, afterVM)
	after, err := bApp.ModuleManager.ExportGenesisForModules(ctx, bApp.AppCodec(), []string{types.ModuleName})
	require.NoError(t, err)
	require.JSONEq(t, string(before[types.ModuleName]), string(after[types.ModuleName]))
	for _, applied := range []upgradetypes.Plan{previous, plan} {
		height, err := keeper.GetDoneHeight(ctx, applied.Name)
		require.NoError(t, err)
		require.Equal(t, applied.Height, height)
	}
	_, err = keeper.GetUpgradePlan(ctx)
	require.ErrorIs(t, err, upgradetypes.ErrNoUpgradePlanFound)
}

func TestV24LegacyProductionConversion(t *testing.T) {
	b, ctx := setupJailGateApp(t)
	ctx = ctx.WithBlockHeight(100).WithBlockTime(time.Unix(20000*86400, 0)).WithHeaderHash(make([]byte, 32))
	k := b.StructsKeeper
	store := ctx.KVStore(b.GetKey(types.StoreKey))
	// The current app starts from today's genesis. Explicitly recreate the
	// marker-free store a v0.23.0 binary would hand the upgrade handler.
	store.Delete([]byte("Production/clock"))
	store.Delete([]byte(types.ProductionVersionKey))
	command, found := k.GetStructType(ctx, types.CommandStructTypeId)
	require.True(t, found)
	command.BuildDifficulty = 200
	command.DefaultCosmeticName = "Preserved"
	k.SetStructType(ctx, command)
	_, err := k.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
	require.Error(t, err)
	p := types.Player{Id: "1-900", Index: 900, PlanetId: "2-900"}
	k.SetPlayer(ctx, p)
	k.SetPlanet(ctx, types.Planet{Id: p.PlanetId, Owner: p.Id, LocationListStart: "9-901", LocationListLast: "9-902", LocationListCount: 2, Land: []string{"5-910", "5-911", "5-912"}})
	for i, id := range []string{"5-910", "5-911", "5-912"} {
		unit := types.Struct{Id: id, Index: uint64(910 + i), Owner: p.Id, LocationId: p.PlanetId, LocationType: types.ObjectType_planet, Type: uint64(14 + i%2), Slot: uint64(i), OperatingAmbit: types.Ambit_land}
		k.SetStruct(ctx, unit)
		flags := types.StructStateMaterialized
		if i < 2 {
			flags |= types.StructStateBuilt | types.StructStateOnline
		}
		k.SetStructAttribute(ctx, "1-"+id, uint64(flags))
	}
	k.SetStructAttribute(ctx, "2-5-912", 11)
	k.SetStructAttribute(ctx, "3-5-910", 12)
	k.SetGridAttribute(ctx, "4-1-900", types.PlayerPassiveDraw+1500000)
	k.SetGridAttribute(ctx, "0-1-900", 7)
	for _, key := range []string{"12-2-900", "13-2-900", "14-2-900", "15-2-900", "12-2-999"} {
		k.SetPlanetAttribute(ctx, key, 1)
	}
	k.SetPlanetAttribute(ctx, "13-2-999", 0)
	k.SetPlanetAttribute(ctx, "11-2-900", 8)
	k.SetPlanetAttribute(ctx, "10-2-900", 9)
	require.NoError(t, b.UpgradeKeeper.SetModuleVersionMap(ctx, b.ModuleManager.GetVersionMap()))
	plan := upgradetypes.Plan{Name: v24.UpgradeName, Height: ctx.BlockHeight() + 1}
	require.NoError(t, b.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	header := ctx.HeaderInfo()
	header.Height, header.Time = plan.Height, ctx.BlockTime()
	ctx = ctx.WithBlockHeight(plan.Height).WithHeaderInfo(header)
	operator, _, _ := newTransferPlayer(t, b, ctx)
	circuit := b.CircuitBreakerKeeper
	grant := circuittypes.Permissions{Level: circuittypes.Permissions_LEVEL_SUPER_ADMIN}
	require.NoError(t, circuit.Permissions.Set(ctx, operator, grant))
	send, ack := sdk.MsgTypeURL(&tr.MsgTransfer{}), sdk.MsgTypeURL(&channel.MsgAcknowledgement{})
	require.NoError(t, circuit.DisableList.Set(ctx, send))
	require.NoError(t, circuit.DisableList.Set(ctx, ack))
	// Never assign a partial load when a source record cannot be classified.
	for _, tc := range []struct {
		owner  string
		kind   uint64
		reason string
	}{
		{p.Id, 998, "missing type"}, {"1-999999", 14, "missing owner"},
	} {
		k.SetStruct(ctx, types.Struct{Id: "5-913", Index: 913, Owner: tc.owner, Type: tc.kind})
		k.SetStructAttribute(ctx, "1-5-913", uint64(types.StructStateBuilt|types.StructStateOnline))
		require.ErrorContains(t, b.UpgradeKeeper.ApplyUpgrade(ctx, plan), tc.reason)
		require.Equal(t, uint64(types.PlayerPassiveDraw+1500000), k.GetGridAttribute(ctx, "4-1-900"))
		require.NotZero(t, k.GetStructAttribute(ctx, "1-5-910")&uint64(types.StructStateOnline))
		require.False(t, store.Has([]byte(types.ProductionClockKey)))
		unchangedGrant, err := circuit.Permissions.Get(ctx, operator)
		require.NoError(t, err)
		require.Equal(t, grant, unchangedGrant)
		paused, err := circuit.DisableList.Has(ctx, ack)
		require.NoError(t, err)
		require.True(t, paused)
		unchanged, ok := k.GetStructType(ctx, types.CommandStructTypeId)
		require.True(t, ok)
		require.Equal(t, command, unchanged)
	}
	// A mixed type placed after both producers aborts once
	// their online flags have already been cleared in the upgrade cache, so
	// this also shows the conversion rolls back as a unit, version marker
	// included.
	mixed, found := k.GetStructType(ctx, 14)
	require.True(t, found)
	mixed.Id, mixed.PlanetaryRefinery = 999, types.TechPlanetaryRefineries_oreRefinery
	k.SetStructType(ctx, mixed)
	k.SetStruct(ctx, types.Struct{Id: "5-913", Index: 913, Owner: p.Id, LocationId: p.PlanetId, LocationType: types.ObjectType_planet, Type: 999, OperatingAmbit: types.Ambit_land})
	k.SetStructAttribute(ctx, "1-5-913", uint64(types.StructStateMaterialized))
	require.ErrorContains(t, b.UpgradeKeeper.ApplyUpgrade(ctx, plan), "mixed production type")
	require.NotZero(t, k.GetStructAttribute(ctx, "1-5-910")&uint64(types.StructStateOnline))
	require.False(t, store.Has([]byte("Production/clock")))
	require.Equal(t, uint64(1), k.GetPlanetAttribute(ctx, "12-2-900"))
	k.RemoveStruct(ctx, "5-913")
	k.ClearStructAttribute(ctx, "1-5-913")
	// Load drift that predates production is not fatal. The booked total says
	// PlayerPassiveDraw+1, the structs say PlayerPassiveDraw+1,500,000, and the
	// conversion assigns the structs' figure less the producers' 1,000,000.
	k.SetGridAttribute(ctx, "4-1-900", types.PlayerPassiveDraw+1)
	require.NoError(t, b.UpgradeKeeper.ApplyUpgrade(ctx, plan))
	granted, err := circuit.Permissions.Has(ctx, operator)
	require.NoError(t, err)
	require.False(t, granted)
	for url, want := range map[string]bool{send: true, ack: false, sdk.MsgTypeURL(&channel.MsgRecvPacket{}): false} {
		paused, err := circuit.DisableList.Has(ctx, url)
		require.NoError(t, err)
		require.Equal(t, want, paused)
	}
	reset := &circuittypes.MsgResetCircuitBreaker{Authority: operator.String(), MsgTypeUrls: []string{send}}
	_, err = b.MsgServiceRouter().Handler(reset)(ctx, reset)
	require.ErrorContains(t, err, "does not have permission")
	reset.Authority = b.GovKeeper.GetAuthority()
	_, err = b.GovKeeper.Router().Handler(reset)(ctx, reset)
	require.NoError(t, err)
	updated, ok := k.GetStructType(ctx, types.CommandStructTypeId)
	require.True(t, ok)
	command.BuildDifficulty = 160
	require.Equal(t, command, updated)
	for _, id := range []string{"5-910", "5-911"} {
		require.Equal(t, uint64(types.StructStateMaterialized|types.StructStateBuilt), k.GetStructAttribute(ctx, "1-"+id))
	}
	require.Equal(t, uint64(11), k.GetStructAttribute(ctx, "2-5-912"))
	build, err := k.BuildWork(ctx, &types.QueryBuildWorkRequest{StructId: "5-912"})
	require.NoError(t, err)
	require.Len(t, build.Challenge, 32)
	require.Equal(t, uint64(11), build.StartHeight)
	require.Zero(t, k.GetStructAttribute(ctx, "3-5-910"))
	require.Equal(t, uint64(types.PlayerPassiveDraw+500000), k.GetGridAttribute(ctx, "4-1-900"))
	require.Equal(t, uint64(7), k.GetGridAttribute(ctx, "0-1-900"))
	require.Equal(t, uint64(8), k.GetPlanetAttribute(ctx, "11-2-900"))
	for _, row := range k.GetAllPlanetAttributeExport(ctx) {
		for _, field := range []string{"12-", "13-", "14-", "15-"} {
			require.NotContains(t, row.AttributeId, field)
		}
	}
	result, err := k.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
	require.NoError(t, err)
	require.Equal(t, uint64(20000), result.Window.Day)
	planet, ok := k.GetPlanet(ctx, p.PlanetId)
	require.True(t, ok)
	require.Equal(t, "9-901", planet.LocationListStart)
	require.Equal(t, "9-902", planet.LocationListLast)
	require.Equal(t, uint64(2), planet.LocationListCount)
	require.Equal(t, &types.WorkOpening{StartHeight: 9, Header: ctx.HeaderHash()}, planet.RaidOpening)
	otherHash := make([]byte, 32)
	otherHash[0] = 1
	require.NoError(t, k.MigrateProduction(ctx.WithHeaderHash(otherHash)))
	same, _ := k.GetPlanet(ctx, p.PlanetId)
	require.Equal(t, planet, same)
}

// v0.23.0 state holds unfinished builds with no start height: 66 of them in the
// September 28 testnet export. No opening can be bound to one, so the migration
// restarts it instead of aborting the upgrade.
func TestV24UpgradeRestartsWorkWithoutUsableStart(t *testing.T) {
	b, ctx := setupJailGateApp(t)
	ctx = ctx.WithBlockHeight(100).WithBlockTime(time.Unix(20000*86400, 0)).WithHeaderHash(make([]byte, 32))
	k := b.StructsKeeper
	store := ctx.KVStore(b.GetKey(types.StoreKey))
	store.Delete([]byte("Production/clock"))
	store.Delete([]byte(types.ProductionVersionKey))
	p := types.Player{Id: "1-900", Index: 900, PlanetId: "2-900"}
	k.SetPlayer(ctx, p)
	k.SetPlanet(ctx, types.Planet{Id: p.PlanetId, Owner: p.Id, LocationListStart: "9-901", LocationListLast: "9-901", LocationListCount: 1, Land: []string{"5-910", "5-911", "5-912"}})
	k.SetPlanetAttribute(ctx, "0-"+p.PlanetId, types.PlanetaryShieldBase)
	k.SetPlanetAttribute(ctx, "10-"+p.PlanetId, 500)
	k.SetPlanet(ctx, types.Planet{Id: "2-901", Owner: p.Id, LocationListStart: "9-902", LocationListLast: "9-902", LocationListCount: 1})

	// Missing, usable and future starts, with the start each should end up with.
	builds := []struct {
		id          string
		start, want uint64
	}{{"5-910", 0, 101}, {"5-911", 11, 11}, {"5-912", 500, 101}}
	for i, tc := range builds {
		k.SetStruct(ctx, types.Struct{Id: tc.id, Index: uint64(910 + i), Owner: p.Id, LocationId: p.PlanetId, LocationType: types.ObjectType_planet, Type: 14, Slot: uint64(i), OperatingAmbit: types.Ambit_land})
		k.SetStructAttribute(ctx, "1-"+tc.id, uint64(types.StructStateMaterialized))
		if tc.start != 0 {
			k.SetStructAttribute(ctx, "2-"+tc.id, tc.start)
		}
	}

	require.NoError(t, b.UpgradeKeeper.SetModuleVersionMap(ctx, b.ModuleManager.GetVersionMap()))
	plan := upgradetypes.Plan{Name: v24.UpgradeName, Height: 101}
	require.NoError(t, b.UpgradeKeeper.ScheduleUpgrade(ctx, plan))
	header := ctx.HeaderInfo()
	header.Height, header.Time = plan.Height, ctx.BlockTime()
	ctx = ctx.WithBlockHeight(plan.Height).WithHeaderInfo(header)
	require.NoError(t, b.UpgradeKeeper.ApplyUpgrade(ctx, plan))

	for _, tc := range builds {
		// The stored start and the opening must agree, or no proof can pass.
		require.Equal(t, tc.want, k.GetStructAttribute(ctx, "2-"+tc.id), tc.id)
		s, found := k.GetStruct(ctx, tc.id)
		require.True(t, found)
		require.Equal(t, &types.WorkOpening{StartHeight: tc.want, Header: ctx.HeaderHash()}, s.BuildOpening, tc.id)
		work, err := k.BuildWork(ctx, &types.QueryBuildWorkRequest{StructId: tc.id})
		require.NoError(t, err)
		status := "waiting"
		if tc.want == tc.start {
			status = "eligible" // 90 blocks old, so its accrued age survived
		}
		require.Equal(t, status, work.Status, tc.id)
		require.Len(t, work.Challenge, 32)
	}

	// A future raid start restarts too. A raid with no start stays closed.
	planet, _ := k.GetPlanet(ctx, p.PlanetId)
	require.Equal(t, &types.WorkOpening{StartHeight: 101, Header: ctx.HeaderHash()}, planet.RaidOpening)
	require.Equal(t, uint64(101), k.GetPlanetAttribute(ctx, "10-"+p.PlanetId))
	closed, _ := k.GetPlanet(ctx, "2-901")
	require.Nil(t, closed.RaidOpening)
	require.Zero(t, k.GetPlanetAttribute(ctx, "10-2-901"))
}
