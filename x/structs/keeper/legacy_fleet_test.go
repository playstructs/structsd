package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestLegacyFleetQueueRepair(t *testing.T) {
	k, _, c := setupMsgServer(t)
	ctx := sdk.UnwrapSDKContext(c)
	k.SetPlayer(ctx, types.Player{Id: "1-1", Index: 1, PlanetId: "2-1", FleetId: "9-1"})
	k.SetPlayer(ctx, types.Player{Id: "1-2", Index: 2, PlanetId: "2-2", FleetId: "9-2"})
	k.SetFleet(ctx, types.Fleet{Id: "9-1", Owner: "1-1", LocationId: "2-1", LocationType: types.ObjectType_planet})
	k.SetFleet(ctx, types.Fleet{Id: "9-2", Owner: "1-2", LocationId: "2-2", LocationType: types.ObjectType_planet})
	k.SetPlanet(ctx, types.Planet{Id: "2-2", Owner: "1-2"})
	home := types.Planet{Id: "2-1", Owner: "1-1", Status: types.PlanetStatus_active,
		LocationListLast: "9-2", LocationListExtra: 3, Sector: 127}
	old := types.Planet{Id: "2-3", Owner: "1-1", Status: types.PlanetStatus_complete, LocationListLast: "9-2"}
	k.SetPlanet(ctx, home)
	k.SetPlanet(ctx, old)
	before := k.GetAllFleet(ctx)
	check := keeper.FleetAndDefenseConsistencyInvariant(k)
	msg, broken := check(ctx)
	require.True(t, broken)
	require.Contains(t, msg, "visitor queue")

	ctx = ctx.WithEventManager(sdk.NewEventManager())
	k.MigrateLegacyFleetState(ctx)
	require.Len(t, ctx.EventManager().Events(), 2)
	for _, want := range []types.Planet{home, old} {
		want.LocationListLast = ""
		got, ok := k.GetPlanet(ctx, want.Id)
		require.True(t, ok)
		require.Equal(t, want, got)
	}
	require.Equal(t, before, k.GetAllFleet(ctx))
	msg, broken = check(ctx)
	require.False(t, broken, msg)
	k.MigrateLegacyFleetState(ctx)
	require.Len(t, ctx.EventManager().Events(), 2)
}

func TestLegacyFleetQueuePreservesVisitorsAndFlagsAmbiguity(t *testing.T) {
	for _, tc := range []string{"valid", "unlinked", "orphan tail", "cycle", "backlink", "tail", "count", "wrong planet", "home queued"} {
		t.Run(tc, func(t *testing.T) {
			k, _, c := setupMsgServer(t)
			ctx := sdk.UnwrapSDKContext(c)
			k.SetPlayer(ctx, types.Player{Id: "1-1", Index: 1, PlanetId: "2-1", FleetId: "9-1"})
			k.SetPlayer(ctx, types.Player{Id: "1-2", Index: 2, PlanetId: "2-2", FleetId: "9-2"})
			a := types.Fleet{Id: "9-1", Owner: "1-1", LocationId: "2-3", LocationType: types.ObjectType_planet,
				Status: types.FleetStatus_away, LocationListBackward: "9-2"}
			b := types.Fleet{Id: "9-2", Owner: "1-2", LocationId: "2-3", LocationType: types.ObjectType_planet,
				Status: types.FleetStatus_away, LocationListForward: "9-1"}
			p := types.Planet{Id: "2-3", Owner: "1-3", LocationListStart: a.Id, LocationListLast: b.Id,
				LocationListCount: 2, LocationListExtra: 3}
			switch tc {
			case "unlinked":
				p.LocationListStart, p.LocationListLast, p.LocationListCount = "", "", 0
			case "orphan tail":
				// The queue appears empty, but both fleets are still here.
				p.LocationListStart, p.LocationListCount = "", 0
			case "cycle":
				b.LocationListBackward = a.Id
			case "backlink":
				b.LocationListForward = ""
			case "tail":
				p.LocationListLast = a.Id
			case "count":
				p.LocationListCount = 1
			case "wrong planet":
				b.LocationId = "2-4"
			case "home queued":
				a.LocationId, a.Status = "2-1", types.FleetStatus_onStation
			}
			k.SetPlanet(ctx, p)
			k.SetFleet(ctx, a)
			k.SetFleet(ctx, b)
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			k.MigrateLegacyFleetState(ctx)
			msg, broken := keeper.FleetAndDefenseConsistencyInvariant(k)(ctx)
			require.Equal(t, tc != "valid", broken, msg)
			require.Empty(t, ctx.EventManager().Events())
			require.Equal(t, []types.Fleet{a, b}, k.GetAllFleet(ctx))
			require.Equal(t, []types.Planet{p}, k.GetAllPlanet(ctx))
		})
	}
}

func TestLegacyFleetSlotsRespectPrimaryShip(t *testing.T) {
	for _, tc := range []string{"duplicate", "missing ship", "wrong owner", "wrong fleet", "wrong location type",
		"wrong index", "missing canonical slot", "out of bounds", "command", "missing reverse"} {
		t.Run(tc, func(t *testing.T) {
			k, _, c := setupMsgServer(t)
			ctx := sdk.UnwrapSDKContext(c)
			// A fleet can exist before its owner finds a home planet.
			f := types.CreateEmptyFleet()
			f.Id, f.Owner = "9-2", "1-2"
			k.SetPlayer(ctx, types.Player{Id: f.Owner, Index: 2, FleetId: f.Id})
			ship := types.Struct{Id: "5-4", Index: 4, Owner: f.Owner, Type: 2, LocationId: f.Id,
				LocationType: types.ObjectType_fleet, OperatingAmbit: types.Ambit_space, Slot: 1}
			f.Space[1], f.Air[1], f.Land[1], f.Water[1] = ship.Id, ship.Id, ship.Id, ship.Id
			switch tc {
			case "wrong owner":
				ship.Owner = "1-3"
			case "wrong fleet":
				ship.LocationId = "9-3"
			case "wrong location type":
				ship.LocationType = types.ObjectType_planet
			case "wrong index":
				ship.Index++
			case "missing canonical slot":
				f.Space[1] = ""
			case "out of bounds":
				ship.Slot = ^uint64(0)
			case "command":
				ship.Type, f.CommandStruct = types.CommandStructTypeId, ship.Id
			case "missing reverse":
				f.Space[1], f.Air[1], f.Land[1], f.Water[1] = "", "", "", ""
			}
			k.SetFleet(ctx, f)
			if tc != "missing ship" {
				k.SetStruct(ctx, ship)
				// Destroyed hulls keep their real position until the sweep.
				key := keeper.GetStructAttributeIDByObjectId(types.StructAttributeType_status, ship.Id)
				require.NoError(t, k.SetStructAttribute(ctx, key, uint64(types.StructStateDestroyed)))
			}
			before := k.GetAllStruct(ctx)
			check := keeper.FleetAndDefenseConsistencyInvariant(k)
			_, broken := check(ctx)
			require.True(t, broken)
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			k.MigrateLegacyFleetState(ctx)
			k.MigrateLegacyFleetState(ctx)
			if tc == "duplicate" {
				f.Air[1], f.Land[1], f.Water[1] = "", "", ""
				require.Len(t, ctx.EventManager().Events(), 1)
			} else {
				require.Empty(t, ctx.EventManager().Events())
			}
			msg, broken := check(ctx)
			require.Equal(t, tc != "duplicate", broken, msg)
			require.Equal(t, before, k.GetAllStruct(ctx))
			require.Equal(t, []types.Fleet{f}, k.GetAllFleet(ctx))
		})
	}
}
