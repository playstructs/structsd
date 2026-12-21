package keeper_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

func TestDefenderRangeDoesNotProvisionMissingFleet(t *testing.T) {
	k, _, ctx := setupMsgServer(t)
	ship := testAppendStruct(k, ctx, types.Struct{LocationId: "9-42", LocationType: types.ObjectType_fleet, Owner: "1-42"})
	ground := testAppendStruct(k, ctx, types.Struct{LocationId: "2-1", LocationType: types.ObjectType_planet})
	before := k.GetStructCount(ctx)

	cc := k.NewCurrentContext(ctx)
	require.False(t, cc.GetStruct(ship.Id).IsProtecting(cc.GetStruct(ground.Id)))
	require.False(t, cc.GetStruct(ground.Id).IsProtecting(cc.GetStruct(ship.Id)))
	require.NoError(t, cc.CommitAll())
	require.Equal(t, before, k.GetStructCount(ctx), "a range check must never issue a starter ship")
	_, found := k.GetFleet(ctx, ship.LocationId)
	require.False(t, found)
}

func TestCombatDefenderIDsOnCrowdedBoard(t *testing.T) {
	for _, onFleet := range []bool{false, true} {
		t.Run(fmt.Sprintf("fleet=%t", onFleet), func(t *testing.T) {
			k, _, ctx := setupMsgServer(t)
			k.SetPlayer(ctx, types.Player{Id: "1-41", Index: 41, FleetId: "9-41"})
			p := types.Planet{Id: "2-1", Owner: "1-41", Land: []string{"5-9", ""}, Water: []string{"5-22"},
				LocationListStart: "9-42", LocationListLast: "9-42", LocationListCount: 1}
			k.SetPlanet(ctx, p)
			home := types.Fleet{Id: "9-41", Owner: p.Owner, LocationId: p.Id, CommandStruct: "5-6", Air: []string{"5-32"}}
			away := types.Fleet{Id: "9-42", Owner: "1-42", LocationId: p.Id, CommandStruct: "5-7", Space: []string{"5-23", "5-41"}}
			k.SetFleet(ctx, home)
			k.SetFleet(ctx, away)
			target := types.Struct{LocationType: types.ObjectType_planet, LocationId: p.Id}
			want := []string{"5-22", "5-23", "5-32", "5-6", "5-7", "5-9"}
			if onFleet {
				target.LocationType, target.LocationId = types.ObjectType_fleet, away.Id
				want = []string{"5-22", "5-23", "5-7", "5-9"}
			}
			target = testAppendStruct(k, ctx, target)
			for _, id := range []string{"5-7", "5-6", "5-9", "5-22", "5-23", "5-32"} {
				k.SetStructDefender(ctx, target.Id, target.Index, id)
			}
			for i := 0; i < types.FleetDepotDefenseLimit; i++ {
				k.SetStructDefender(ctx, target.Id, target.Index, fmt.Sprintf("5-%d", 1000+i))
			}
			ids, ok := k.NewCurrentContext(ctx).GetStruct(target.Id).CombatDefenderIDs()
			require.True(t, ok)
			require.Equal(t, want, ids, "include only registered occupants, in key order")

			// A cyclic queue must never yield a partial set of defenders.
			// A target on a fleet does not depend on the visitor queue.
			away.LocationListBackward = away.Id
			k.SetFleet(ctx, away)
			ids, ok = k.NewCurrentContext(ctx).GetStruct(target.Id).CombatDefenderIDs()
			require.Equal(t, onFleet, ok)
			if onFleet {
				require.Equal(t, want, ids)
			} else {
				require.Empty(t, ids)
			}
		})
	}
}
