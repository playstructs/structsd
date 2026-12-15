package keeper_test

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

func TestProductionRulesCannotBeChangedByAuthority(t *testing.T) {
	for _, rules := range []*types.ProductionRules{types.DefaultProductionRules(), {Work: 4096, WindowSeconds: 120, MineSteps: 2, RefineSteps: 3}} {
		k, ms, ctx := setupMsgServer(t)
		params := types.DefaultParams()
		params.Production = rules
		require.NoError(t, k.SetParams(ctx, params))
		update := func(next types.Params) error {
			_, err := ms.UpdateParams(ctx, &types.MsgUpdateParams{Authority: k.GetAuthority(), Params: next})
			return err
		}
		for _, field := range []string{"work", "window", "mine", "refine", "omitted"} {
			next := k.GetParams(ctx)
			switch field {
			case "work":
				next.Production.Work = 1
			case "window":
				next.Production.WindowSeconds = 1
			case "mine":
				next.Production.MineSteps = 1
			case "refine":
				next.Production.RefineSteps = 1
			case "omitted":
				next.Production = nil
			}
			err := update(next)
			if field == "omitted" && rules.Equal(types.DefaultProductionRules()) {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "production rule changes require an upgrade")
			}
			require.Equal(t, params, k.GetParams(ctx))
		}
		// Other governance controls keep working with the same rules.
		params.GuildCharterReactorAge++
		require.NoError(t, update(params))
		require.Equal(t, params, k.GetParams(ctx))
	}
}

func TestProductionShortWindows(t *testing.T) {
	d := newDaily(t)
	params := types.DefaultParams()
	rules := &types.ProductionRules{WindowSeconds: 60, Work: 4096, MineSteps: 2, RefineSteps: 3}
	params.Production = rules
	require.NoError(t, d.k.SetParams(d.ctx, params))
	require.NoError(t, d.k.InitProduction(d.ctx, types.GenesisState{Params: params}))
	start := d.ctx.BlockTime()
	first := uint64(start.Unix() / 60)
	d.k.SetGridAttribute(d.ctx, "0-1-1", 0)
	read := func() *types.QueryProductionWindowResponse {
		q, err := d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
		require.NoError(t, err)
		return q
	}
	require.Equal(t, rules, read().Window.Rules)
	require.Equal(t, first, read().Window.Day)
	require.Equal(t, rules.Work, read().Window.Work)
	for round := 0; round < 4; round++ {
		now := start.Add(time.Duration(round) * time.Minute)
		d.ctx = d.ctx.WithBlockTime(now).WithBlockHeight(int64(100 + 10*round))
		require.NoError(t, d.k.AdvanceProduction(d.ctx))
		q := read()
		require.Equal(t, first+uint64(round), q.Window.Day)
		require.Equal(t, uint64(now.Unix()+60), q.Window.Deadline)
		require.Equal(t, rules.Work, q.Window.Work)
		for _, id := range []string{"5-1", "5-2"} {
			if id == "5-2" && round == 0 {
				require.Error(t, d.activate(id))
				continue
			}
			require.NoError(t, d.activate(id))
			v := d.view(id)
			require.Equal(t, rules.Required(v.Kind), v.Required)
			var buf [40]byte
			copy(buf[:], v.Job.Challenge)
			var nonce uint64
			for ; nonce < 1<<20; nonce++ {
				sum := types.WorkDigest(&buf, nonce)
				if binary.BigEndian.Uint64(sum[:8]) <= math.MaxUint64/v.Job.Work {
					break
				}
			}
			d.ctx = d.ctx.WithBlockHeight(d.ctx.BlockHeight() + 2).WithBlockTime(d.ctx.BlockTime().Add(2 * time.Second))
			result, err := d.solve(id, nonce)
			require.NoError(t, err)
			require.Equal(t, id == "5-1" && round%2 == 1 || id == "5-2" && round == 3, result.Payout)
			require.Error(t, d.activate(id))
		}
		require.Equal(t, rules.Work, read().Window.Work)
	}
	require.Equal(t, uint64(1), d.k.GetGridAttribute(d.ctx, "0-1-1"))
	vault, err := types.VaultAddress("1-1")
	require.NoError(t, err)
	require.Equal(t, int64(1000000), d.k.BankKeeper().SpendableCoin(d.ctx, vault, "ualpha").Amount.Int64())
}

func TestProductionWorkFixedAtRollover(t *testing.T) {
	d := newDaily(t)
	rules := &types.ProductionRules{WindowSeconds: 1, Work: 10000, MineSteps: 1, RefineSteps: 1}
	day := uint64(d.ctx.BlockTime().Unix())
	gs := types.GenesisState{Params: types.Params{Production: rules}, ProductionVersion: 1,
		ProductionClock: &types.ProductionClock{Version: 1, Rules: rules, ChainId: d.ctx.ChainID(), Day: day}}
	require.NoError(t, d.k.InitProduction(d.ctx, gs))
	d.ctx = d.ctx.WithBlockTime(d.ctx.BlockTime().Add(time.Second - time.Nanosecond))
	require.NoError(t, d.k.AdvanceProduction(d.ctx))
	require.NoError(t, d.activate("5-1"))
	require.Equal(t, uint64(10000), d.view("5-1").Job.Work)
	d.ctx = d.ctx.WithBlockTime(d.ctx.BlockTime().Add(time.Nanosecond)).WithBlockHeight(103)
	require.NoError(t, d.k.AdvanceProduction(d.ctx))
	require.Nil(t, d.view("5-1").Job)
	require.NoError(t, d.activate("5-1"))
	require.Equal(t, uint64(10000), d.view("5-1").Job.Work)
	require.Equal(t, uint32(1), d.view("5-1").Required)
}
