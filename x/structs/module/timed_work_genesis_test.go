package structs_test

import (
	"bytes"
	"testing"
	"time"

	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	"github.com/stretchr/testify/require"

	keepertest "structs/testutil/keeper"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

func legacyPendingBuild(t *testing.T) *types.GenesisState {
	t.Helper()
	g, _, owner := genesisWithStruct(t, uint64(types.StructStateMaterialized))
	fleet := types.CreateEmptyFleet()
	fleet.Id, fleet.Owner, fleet.CommandStruct = "9-1", owner, g.StructList[0].Id
	g.FleetList = []types.Fleet{fleet}
	g.PlayerList[0].FleetId = fleet.Id
	g.StructList[0].LocationType, g.StructList[0].LocationId = types.ObjectType_fleet, fleet.Id
	return g
}

func TestGenesisRejectsInvalidPendingBuildBeforeImport(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*types.GenesisState)
	}{
		{"struct alias", func(g *types.GenesisState) {
			g.StructList[0].Id = "5-01"
			g.StructAttributeList[0].AttributeId = "1-5-01"
		}},
		{"duplicate", func(g *types.GenesisState) { g.StructList = append(g.StructList, g.StructList[0]) }},
		{"owner alias", func(g *types.GenesisState) { g.StructList[0].Owner = "1-01" }},
		{"missing player", func(g *types.GenesisState) { g.PlayerList = nil }},
		{"zero type", func(g *types.GenesisState) { g.StructList[0].Type = 0 }},
		{"unknown type", func(g *types.GenesisState) { g.StructList[0].Type = 999 }},
		{"missing fleet", func(g *types.GenesisState) { g.FleetList = nil }},
		{"wrong fleet owner", func(g *types.GenesisState) { g.FleetList[0].Owner = "1-2" }},
		{"wrong location kind", func(g *types.GenesisState) { g.StructList[0].Type = 14 }},
		{"missing planet", func(g *types.GenesisState) {
			s := &g.StructList[0]
			s.Type, s.LocationType, s.LocationId = 14, types.ObjectType_planet, "2-1"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := legacyPendingBuild(t)
			tc.edit(g)
			require.ErrorContains(t, g.Validate(), "pending build")
			k, ctx := keepertest.StructsKeeper(t)
			require.Panics(t, func() { structs.InitGenesis(ctx, k, *g) })
			require.Empty(t, k.GetAllStruct(ctx))
			require.Empty(t, k.GetAllPlayer(ctx))
		})
	}
}

func TestLegacyPendingBuildRestartsAtFirstBeginBlock(t *testing.T) {
	g := legacyPendingBuild(t)
	// A stale start without an opening is legal in v0.23 exports.
	g.StructAttributeList = append(g.StructAttributeList, &types.StructAttributeRecord{AttributeId: "2-5-1", Value: 999})
	require.Nil(t, g.StructList[0].BuildOpening)
	require.NoError(t, g.Validate())
	k, ctx := keepertest.StructsKeeper(t)
	ctx = ctx.WithBlockHeight(0).WithChainID("legacy-build").WithBlockTime(time.Unix(1700000000, 0))
	structs.InitGenesis(ctx, k, *g)
	module := structs.NewAppModule(nil, k, authkeeper.AccountKeeper{}, nil)
	ctx = ctx.WithBlockHeight(1).WithHeaderHash(bytes.Repeat([]byte{1}, 32))
	require.NoError(t, module.BeginBlock(ctx))
	req := &types.QueryBuildWorkRequest{StructId: "5-1"}
	job, err := k.BuildWork(ctx, req)
	require.NoError(t, err)
	require.Equal(t, uint64(1), job.StartHeight)
	require.Len(t, job.Challenge, 32)
	require.Equal(t, "waiting", job.Status)
	ctx = ctx.WithBlockHeight(2).WithHeaderHash(bytes.Repeat([]byte{2}, 32))
	require.NoError(t, module.BeginBlock(ctx))
	next, err := k.BuildWork(ctx, req)
	require.NoError(t, err)
	require.Equal(t, job.Challenge, next.Challenge)
}
