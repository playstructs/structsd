package cli

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

func TestProductionCompute(t *testing.T) {
	for _, kind := range []uint32{types.MineKind, types.RefineKind} {
		w := &types.ProductionWindow{ChainId: "cli", Height: 3, Day: 1, Deadline: 172800, Version: 1, Work: types.ProductionWork, Limit: math.MaxUint64 / types.ProductionWork}
		j := &types.ProductionJob{Day: 1, StartHeight: 2, StartSeconds: 86400, Header: make([]byte, 32), Step: 1, Version: 1, Work: w.Work}
		s := &types.ProductionSlot{StructId: "5-3", PlanetId: "2-2", Attempt: 1, Job: j}
		seed, err := types.ProductionChallenge(w.ChainId, "1-1", kind, s)
		require.NoError(t, err)
		j.Challenge = seed
		v := &types.ProductionView{PlayerId: "1-1", StructId: s.StructId, PlanetId: s.PlanetId, Online: true, Job: j, Kind: kind, Attempt: 1, NextStep: 1, Required: kind * 3}
		r := &types.QueryProductionResponse{Window: w, Production: v}
		validate := func() error { return validateProduction(r, "cli", "5-3", kind) }
		require.NoError(t, validate())
		require.Error(t, validateProduction(r, "different", "5-3", kind))
		require.Error(t, validateProduction(r, "cli", "5-3", 3-kind))
		w.Limit++
		require.Error(t, validate())
		w.Limit--
		j.Challenge[0] ^= 1
		require.Error(t, validate())
		j.Challenge[0] ^= 1
		v.SolvedToday = true
		require.Error(t, validate())
		v.SolvedToday = false
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _, err = grindProduction(ctx, r, nil)
		require.ErrorIs(t, err, context.Canceled)
		// Exercise the CPU loop at small work after checking real target validation.
		w.Limit = math.MaxUint64 / 256
		j.Work = 256
		proof, nonce, err := grindProduction(context.Background(), r, func() error { return nil })
		require.NoError(t, err)
		require.True(t, types.CheckProductionProof(j, proof, nonce))
		cmd := CmdStructMineCompute()
		if kind == types.RefineKind {
			cmd = CmdStructRefineCompute()
		}
		require.NotNil(t, cmd.Flags().Lookup("proof-only"))
		cmd.SetArgs([]string{"5-3", "-D", "4"})
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		require.ErrorContains(t, cmd.Execute(), "-D is unavailable")
	}
}

func TestProductionComputeUsesGenesisRules(t *testing.T) {
	rules := &types.ProductionRules{WindowSeconds: 60, Work: 128, MineSteps: 4, RefineSteps: 7}
	w := &types.ProductionWindow{ChainId: "fast", Height: 3, Day: 1, Deadline: 120, Version: 1, Rules: rules, Work: 128, Limit: math.MaxUint64 / 128}
	j := &types.ProductionJob{Day: 1, StartHeight: 2, StartSeconds: 60, Header: make([]byte, 32), Step: 4, Version: 1, Work: w.Work}
	s := &types.ProductionSlot{StructId: "5-3", PlanetId: "2-2", Attempt: 4, Job: j}
	seed, err := rules.Challenge(w.ChainId, "1-1", types.MineKind, s)
	require.NoError(t, err)
	j.Challenge = seed
	v := &types.ProductionView{PlayerId: "1-1", StructId: s.StructId, PlanetId: s.PlanetId, Online: true, Job: j, Kind: types.MineKind, Attempt: 4, Progress: 3, NextStep: 4, Required: 4}
	r := &types.QueryProductionResponse{Window: w, Production: v}
	validate := func() error { return validateProduction(r, "fast", "5-3", types.MineKind) }
	require.NoError(t, validate())
	proof, nonce, err := grindProduction(context.Background(), r, func() error { return nil })
	require.NoError(t, err)
	require.True(t, types.CheckProductionProof(j, proof, nonce))
	w.Deadline = 172800
	require.Error(t, validate())
	w.Deadline = 120
	rules.MineSteps = 3
	require.Error(t, validate())
	rules.MineSteps = 4
	rules.WindowSeconds = 0
	require.Error(t, validate())
}
