package structs_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	keepertest "structs/testutil/keeper"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

func TestProductionGenesisPreservesActiveJobAndClearsVisitors(t *testing.T) {
	g := types.DefaultGenesis()
	g.PlayerList = []types.Player{{Id: "1-1", Index: 1, PlanetId: "2-1"}}
	g.PlanetList = []types.Planet{{Id: "2-1", Owner: "1-1", Land: []string{"5-1"}, LandSlots: 1, Status: types.PlanetStatus_active, LocationListStart: "9-2", LocationListLast: "9-2", LocationListCount: 1}}
	g.StructList = []types.Struct{{Id: "5-1", Index: 1, Owner: "1-1", Type: 15, LocationId: "2-1", LocationType: types.ObjectType_planet, OperatingAmbit: types.Ambit_land}}
	flags := uint64(types.StructStateMaterialized | types.StructStateBuilt | types.StructStateOnline)
	g.StructAttributeList = []*types.StructAttributeRecord{{AttributeId: "1-5-1", Value: flags}}
	g.PlanetAttributeList = []*types.PlanetAttributeRecord{{AttributeId: "13-2-1", Value: 50}, {AttributeId: "15-2-1", Value: 1}}
	g.GridList = []*types.GridRecord{{AttributeId: "4-1-1", Value: types.PlayerPassiveDraw + 500000}, {AttributeId: "0-2-1", Value: 9}}
	g.ProductionVersion = 1
	g.ProductionClock = &types.ProductionClock{Day: 20000, ChainId: "test", Version: 1}
	j := &types.ProductionJob{Work: types.ProductionWork, Day: 20000, StartHeight: 50, StartSeconds: 20000 * 86400, Draw: 500000, Step: 6, Version: 1, Header: make([]byte, 32)}
	s := &types.ProductionSlot{StructId: "5-1", PlanetId: "2-1", Attempt: 6, HasSolved: true, SolvedDay: 19999, Progress: 5, Job: j}
	seed, err := types.ProductionChallenge("test", "1-1", types.RefineKind, s)
	require.NoError(t, err)
	j.Challenge = seed
	g.ProductionOwners = []*types.ProductionOwner{{PlayerId: "1-1", Mine: &types.ProductionSlot{HasSolved: true, SolvedDay: 20000, Attempt: 1}, Refine: s}}
	partial := *g
	partial.ProductionOwners = nil
	require.ErrorContains(t, partial.Validate(), "flag mismatch")
	for i := 0; i < 2; i++ {
		k, ctx := keepertest.StructsKeeper(t)
		ctx = ctx.WithBlockHeight(51).WithChainID("test").WithBlockTime(time.Unix(20000*86400+1, 0))
		require.NoError(t, g.Validate())
		structs.InitGenesis(ctx, k, *g)
		r, err := k.ProductionByPlayer(ctx, &types.QueryProductionByPlayerRequest{PlayerId: "1-1"})
		require.NoError(t, err)
		require.True(t, r.Mine.SolvedToday)
		require.True(t, r.Refine.Online)
		require.False(t, r.Refine.UnderRaid)
		require.Equal(t, "no_ore", r.Refine.SubmissionBlocker)
		require.Equal(t, j, r.Refine.Job)
		require.Equal(t, uint64(types.PlayerPassiveDraw+500000), k.GetGridAttribute(ctx, "4-1-1"))
		require.Equal(t, uint64(9), k.GetGridAttribute(ctx, "0-2-1"))
		next := structs.ExportGenesis(ctx, k)
		require.Equal(t, g.ProductionOwners, next.ProductionOwners)
		g = next
	}
}

func TestProductionRulesRoundTrip(t *testing.T) {
	g := types.DefaultGenesis()
	rules := &types.ProductionRules{WindowSeconds: 120, Work: 4096, MineSteps: 2, RefineSteps: 3}
	g.Params.Production = rules
	for i := 0; i < 2; i++ {
		k, ctx := keepertest.StructsKeeper(t)
		ctx = ctx.WithBlockHeight(5).WithChainID("fast").WithBlockTime(time.Unix(12345, 0))
		require.NoError(t, g.Validate())
		structs.InitGenesis(ctx, k, *g)
		q, err := k.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
		require.NoError(t, err)
		require.Equal(t, rules, q.Window.Rules)
		require.Equal(t, uint64(102), q.Window.Day)
		require.Equal(t, uint64(12360), q.Window.Deadline)
		require.Equal(t, uint64(4096), q.Window.Work)
		require.Equal(t, uint32(12), q.Window.RequiredBits)
		g = structs.ExportGenesis(ctx, k)
		require.Equal(t, rules, g.Params.Production)
		require.Equal(t, &types.ProductionClock{Version: q.Window.Version, ChainId: "fast", Day: q.Window.Day, Rules: rules}, g.ProductionClock)
		require.NoError(t, g.Validate())
		mismatch := *g
		mismatch.Params.Production = types.DefaultProductionRules()
		require.ErrorContains(t, mismatch.Validate(), "production configuration")
	}
}
