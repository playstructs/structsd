package keeper_test

import (
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
	"testing"
)

// Precomputed against the actual release work for the fixed daily-test headers.
func TestMsgStructOreMinerComplete(t *testing.T) {
	d := newDaily(t)
	for i, n := range []uint64{234153180, 304543082, 181763492} {
		d.at(int64(i), 100+10*int64(i))
		require.NoError(t, d.activate("5-1"))
		d.ctx = d.ctx.WithBlockHeight(d.ctx.BlockHeight() + 1)
		_, err := d.solve("5-1", 0)
		require.Error(t, err)
		result, err := d.solve("5-1", n)
		require.NoError(t, err)
		require.Equal(t, uint32(i+1), result.CreditedStep)
		require.Equal(t, i == 2, result.Payout)
		require.False(t, d.view("5-1").Online)
		require.True(t, d.view("5-1").SolvedToday)
		require.Error(t, d.activate("5-1"))
		expected := uint64(1)
		if i == 2 {
			expected++
		}
		require.Equal(t, expected, d.k.GetGridAttribute(d.ctx, "0-1-1"))
		require.Equal(t, uint64(types.PlanetStartingOre+1)-expected, d.k.GetGridAttribute(d.ctx, "0-2-1"))
	}
	cc := d.k.NewCurrentContext(d.ctx)
	cc.GetStruct("5-1").DestroyAndCommit()
	cc.CommitAll()
	r, err := d.k.ProductionByPlayer(d.ctx, &types.QueryProductionByPlayerRequest{PlayerId: "1-1"})
	require.NoError(t, err)
	require.Empty(t, r.Mine.StructId)
	require.True(t, r.Mine.SolvedToday)
	require.False(t, r.Refine.SolvedToday)
}
