package keeper_test

import (
	"fmt"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keepertest "structs/testutil/keeper"
	"structs/x/structs/keeper"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

// Ships on separate fleets can keep their assignments when they return home.
func defenseFleetFixture(t *testing.T, count int) (keeper.Keeper, sdk.Context) {
	t.Helper()
	k, ctx := keepertest.StructsKeeper(t)
	ctx = ctx.WithBlockHeight(100)
	gen := types.DefaultGenesis()
	for i := 1; i <= count; i++ {
		f := types.CreateEmptyFleet()
		f.Owner, f.Id, f.CommandStruct = fmt.Sprintf("1-%d", i), fmt.Sprintf("9-%d", i), fmt.Sprintf("5-%d", i)
		gen.PlayerList = append(gen.PlayerList, types.Player{Id: f.Owner, Index: uint64(i), FleetId: f.Id})
		gen.FleetList = append(gen.FleetList, f)
		gen.StructList = append(gen.StructList, types.Struct{
			Id: f.CommandStruct, Index: uint64(i), Owner: f.Owner, Type: types.CommandStructTypeId,
			LocationId: f.Id, LocationType: types.ObjectType_fleet,
		})
		gen.StructAttributeList = append(gen.StructAttributeList, &types.StructAttributeRecord{
			AttributeId: keeper.GetStructAttributeIDByObjectId(types.StructAttributeType_status, f.CommandStruct),
			Value:       uint64(types.StructStateMaterialized | types.StructStateBuilt),
		})
	}
	structs.InitGenesis(ctx, k, *gen)
	return k, ctx.WithEventManager(sdk.NewEventManager())
}

func TestLegacyDefenseInvariant(t *testing.T) {
	k, ctx := defenseFleetFixture(t, 3)
	check := keeper.FleetAndDefenseConsistencyInvariant(k)
	k.SetStructDefender(ctx, "5-1", 1, "5-2")
	message, broken := check(ctx)
	require.False(t, broken, message)
	for _, tc := range []struct {
		name string
		edit func(sdk.Context)
		want string
	}{
		{"missing assignment", func(c sdk.Context) { k.RemoveStructDefender(c, "5-1", "5-2") }, "lack a matching assignment"},
		{"missing attribute", func(c sdk.Context) { require.NoError(t, k.ClearStructAttribute(c, "5-5-2")) }, "reverse index"},
		{"wrong attribute", func(c sdk.Context) { require.NoError(t, k.SetStructAttribute(c, "5-5-2", 3)) }, "reverse index"},
		{"missing defender", func(c sdk.Context) { k.SetStructDefender(c, "5-1", 1, "5-99") }, "missing defender"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := ctx.CacheContext()
			tc.edit(c)
			message, broken := check(c)
			require.True(t, broken)
			require.Contains(t, message, tc.want)
		})
	}
}

func TestSweptTargetKeepsPairedDefenses(t *testing.T) {
	k, ctx := defenseFleetFixture(t, 264)
	check := keeper.FleetAndDefenseConsistencyInvariant(k)
	// A long history of visiting fleets defended this target. It must still
	// leave its slot on time without walking any of its incoming defenses.
	for i := 5; i <= 264; i++ {
		k.SetStructDefender(ctx, "5-3", 3, fmt.Sprintf("5-%d", i))
	}
	k.SetStructDefender(ctx, "5-1", 1, "5-4")
	k.SetStructDestructionQueueAtHeight(ctx, 100, "5-3")
	k.StructSweepDestroyed(ctx)
	f, found := k.GetFleet(ctx, "9-3")
	require.True(t, found)
	require.Empty(t, f.CommandStruct)
	_, found = k.GetStruct(ctx, "5-3")
	require.False(t, found)
	left := k.GetAllStructDefender(ctx, "5-3")
	require.Len(t, left, 260)
	message, broken := check(ctx)
	require.False(t, broken, message)

	// Import has always rebuilt the defense index from surviving targets.
	state := structs.ExportGenesis(ctx, k)
	for _, height := range []int64{101, 1} {
		fresh, c := keepertest.StructsKeeper(t)
		c = c.WithBlockHeight(height)
		structs.InitGenesis(c, fresh, *state)
		require.Empty(t, fresh.GetAllStructDefender(c, "5-3"))
		require.Zero(t, fresh.GetStructAttribute(c, "5-"+left[0]))
		require.Equal(t, []string{"5-4"}, fresh.GetAllStructDefender(c, "5-1"))
		message, broken := keeper.FleetAndDefenseConsistencyInvariant(fresh)(c)
		require.False(t, broken, message)
	}

	// The next assignment replaces the old pair without a separate clear.
	k.SetStructDefender(ctx, "5-2", 2, left[0])
	require.Len(t, k.GetAllStructDefender(ctx, "5-3"), len(left)-1)
	require.Equal(t, []string{left[0]}, k.GetAllStructDefender(ctx, "5-2"))
	require.Equal(t, uint64(2), k.GetStructAttribute(ctx, "5-"+left[0]))
	message, broken = check(ctx)
	require.False(t, broken, message)
}
