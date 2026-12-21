package keeper_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	keepertest "structs/testutil/keeper"
	"structs/x/structs/types"
)

func TestAlphaWindow(t *testing.T) {
	k, ctx := keepertest.StructsKeeper(t)
	start := time.Date(2026, 12, 16, 23, 59, 59, 0, time.UTC)
	ctx = ctx.WithBlockTime(start)
	charge := func(at time.Time, id string, amount, limit uint64) error {
		commit, err := k.PrepareAlphaExport(ctx.WithBlockTime(at), id, amount, limit)
		if err == nil {
			commit()
		}
		return err
	}
	require.NoError(t, charge(start, "channel-1", 3, 10))
	require.NoError(t, charge(start, "channel-1", 7, 10))
	require.Error(t, charge(start, "channel-1", 1, 10))
	require.Error(t, charge(start.Add(time.Second), "channel-1", 1, 10), "midnight is not a reset")
	require.Error(t, charge(start.Add(24*time.Hour-time.Second), "channel-1", 1, 10))
	require.Error(t, charge(start.Add(-time.Hour), "channel-1", 1, 10))
	require.NoError(t, charge(start, "channel-2", math.MaxUint64, math.MaxUint64))
	require.Error(t, charge(start, "channel-2", 1, math.MaxUint64))
	require.Error(t, charge(start, "channel-2", 1, 1), "a reduced limit must not underflow")
	require.NoError(t, charge(start.Add(24*time.Hour+time.Second), "channel-1", 10, 10))
	require.NoError(t, charge(start.Add(200*time.Hour), "channel-1", 10, 10))
	require.Error(t, charge(start, "channel-3", 0, 1))
	require.Error(t, charge(start, "channel-3", 1, 0))
	require.Error(t, charge(start, "bad", 1, 10))
}

func TestAlphaWindowGenesis(t *testing.T) {
	k, ctx := keepertest.StructsKeeper(t)
	ctx = ctx.WithBlockTime(time.Unix(100*3600, 0))
	for i, amount := range []uint64{6, 4} {
		commit, err := k.PrepareAlphaExport(ctx.WithBlockTime(ctx.BlockTime().Add(time.Duration(i-1)*time.Hour)), "channel-7", amount, 10)
		require.NoError(t, err)
		commit()
	}
	var gs types.GenesisState
	k.ExportIbcAlphaWindows(ctx, &gs)
	require.Len(t, gs.IbcAlphaWindows, 1)
	w := gs.IbcAlphaWindows[0]
	require.Equal(t, []uint64{4, 6}, w.Amounts[:2])
	require.NoError(t, gs.ValidateIbcAlphaWindows())
	k2, c2 := keepertest.StructsKeeper(t)
	c2 = c2.WithBlockTime(ctx.BlockTime())
	require.NoError(t, k2.InitIbcAlphaWindows(c2, gs))
	_, err := k2.PrepareAlphaExport(c2, "channel-7", 1, 10)
	require.Error(t, err)
	// Only the older bucket has expired.
	c2 = c2.WithBlockTime(c2.BlockTime().Add(24 * time.Hour))
	_, err = k2.PrepareAlphaExport(c2, "channel-7", 7, 10)
	require.Error(t, err)
	_, err = k2.PrepareAlphaExport(c2, "channel-7", 6, 10)
	require.NoError(t, err)
	var again types.GenesisState
	k2.ExportIbcAlphaWindows(c2, &again)
	require.Equal(t, gs.IbcAlphaWindows, again.IbcAlphaWindows, "uncommitted reservation")
	require.Error(t, k2.InitIbcAlphaWindows(c2.WithBlockTime(ctx.BlockTime().Add(-time.Hour)), gs))
	gs.IbcAlphaWindows = append(gs.IbcAlphaWindows, w)
	require.Error(t, gs.ValidateIbcAlphaWindows())
	for _, mutate := range []func(*types.IbcAlphaWindow){
		func(x *types.IbcAlphaWindow) { x.ChannelId = "channel-07" },
		func(x *types.IbcAlphaWindow) { x.Amounts = x.Amounts[:24] },
		func(x *types.IbcAlphaWindow) { x.Amounts[1] = math.MaxUint64 },
		func(x *types.IbcAlphaWindow) { x.LatestHour = -1 },
		func(x *types.IbcAlphaWindow) { x.Amounts[0] = 0 },
	} {
		bad := w
		bad.Amounts = append([]uint64(nil), w.Amounts...)
		mutate(&bad)
		require.Error(t, bad.Validate())
	}
}
