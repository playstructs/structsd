package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	keepertest "structs/testutil/keeper"
	"structs/x/structs/types"
)

func productionRepairs(t *testing.T, ctx sdk.Context) []*types.EventProductionRepair {
	t.Helper()
	var repairs []*types.EventProductionRepair
	for _, event := range ctx.EventManager().ABCIEvents() {
		if event.Type == "structs.structs.EventProductionRepair" {
			parsed, err := sdk.ParseTypedEvent(event)
			require.NoError(t, err)
			repairs = append(repairs, parsed.(*types.EventProductionRepair))
		}
	}
	return repairs
}

func TestProductionRepairMirrorsOnSettlement(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	job := d.view("5-1").Job
	d.k.ClearPlanetAttribute(d.ctx, "12-2-1")
	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 2)
	// A query sees the canonical job. No writes or events until settlement.
	planet, err := d.k.Planet(d.ctx, &types.QueryGetPlanetRequest{Id: "2-1"})
	require.NoError(t, err)
	require.Equal(t, job.StartHeight, planet.PlanetAttributes.BlockStartOreMine)
	require.Equal(t, uint64(1), planet.PlanetAttributes.OreMiningActiveQuantity)
	require.Zero(t, d.k.GetPlanetAttribute(d.ctx, "12-2-1"))
	require.Equal(t, uint64(2), d.k.GetPlanetAttribute(d.ctx, "14-2-1"))
	require.Empty(t, productionRepairs(t, d.ctx))

	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	require.Equal(t, job, d.view("5-1").Job)
	require.Equal(t, job.StartHeight, d.k.GetPlanetAttribute(d.ctx, "12-2-1"))
	require.Equal(t, uint64(1), d.k.GetPlanetAttribute(d.ctx, "14-2-1"))
	require.Equal(t, []*types.EventProductionRepair{{PlayerId: "1-1", StructId: "5-1", Kind: types.MineKind, Reason: "planet_mirrors"}}, productionRepairs(t, d.ctx))

	d.k.SetPlanetAttribute(d.ctx, "13-2-1", 1)
	_, err = d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-2"})
	require.NoError(t, err)
	require.Nil(t, d.view("5-2").Job)
	require.Zero(t, d.k.GetPlanetAttribute(d.ctx, "13-2-1"))
	require.Len(t, productionRepairs(t, d.ctx), 2)

	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 2)
	d.at(1, 110)
	require.True(t, d.k.NewCurrentContext(d.ctx).GetPlayer("1-1").IsOnline())
	require.NoError(t, d.activate("5-1"))
	require.NotEqual(t, job.Challenge, d.view("5-1").Job.Challenge)
	require.Equal(t, uint64(types.PlayerPassiveDraw+500000), d.k.GetGridAttribute(d.ctx, "4-1-1"))
	require.Len(t, productionRepairs(t, d.ctx), 3)
}

func TestProductionRecoveryValidatesBothDrawsBeforeRepair(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 2)
	d.k.SetGridAttribute(d.ctx, "4-1-1", 1000000) // leaves no passive player draw
	_, err := d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
	require.ErrorIs(t, err, types.ErrProductionAccountingInconsistent)
	require.Equal(t, uint64(2), d.k.GetPlanetAttribute(d.ctx, "14-2-1"))
	require.Equal(t, uint64(1000000), d.k.GetGridAttribute(d.ctx, "4-1-1"))
	require.Empty(t, productionRepairs(t, d.ctx))
	require.NotNil(t, d.view("5-1").Job)
	require.NotNil(t, d.view("5-2").Job)
}

func TestProductionCorruptChallengeCannotEarnCredit(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 102)
	var g types.GenesisState
	d.k.ExportProduction(d.ctx, &g)
	row := g.ProductionOwners[0]
	row.Mine.Job.Challenge[0] ^= 1
	raw, err := row.Marshal()
	require.NoError(t, err)
	keepertest.WriteRawProduction(t, d.ctx, types.ProductionOwnerKeyPrefix+"1-1", raw)
	require.Equal(t, "invalid_challenge", d.view("5-1").SubmissionBlocker)
	_, err = d.solve("5-1", 1)
	require.ErrorIs(t, err, types.ErrProductionRecordInconsistent)
	require.Empty(t, productionRepairs(t, d.ctx))
	// If both sources disagree, even a cancellation must refuse the debit.
	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 2)
	cancel := func() error {
		_, err := d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
		return err
	}
	require.ErrorIs(t, cancel(), types.ErrProductionRecordInconsistent)
	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 1)
	require.NoError(t, cancel())
	require.Nil(t, d.view("5-1").Job)
	require.Zero(t, d.view("5-1").Progress)
	require.Equal(t, uint64(types.PlayerPassiveDraw), d.k.GetGridAttribute(d.ctx, "4-1-1"))
	require.Equal(t, uint64(1), d.k.GetGridAttribute(d.ctx, "0-1-1"))
	require.Equal(t, []*types.EventProductionRepair{{PlayerId: "1-1", StructId: "5-1", Kind: types.MineKind, Reason: "invalid_challenge"}}, productionRepairs(t, d.ctx))
	require.NoError(t, d.activate("5-1"))
	require.Equal(t, uint64(2), d.view("5-1").Attempt)
	window, err := d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
	require.NoError(t, err)
	require.Equal(t, g.ProductionClock, windowClock(window.Window))
}

// windowClock rebuilds the stored clock from what the query reports.
func windowClock(w *types.ProductionWindow) *types.ProductionClock {
	return &types.ProductionClock{Version: w.Version, ChainId: w.ChainId, Day: w.Day, Rules: w.Rules}
}

func TestProductionUnavailableClock(t *testing.T) {
	for _, mode := range []string{"zero work", "bad bytes", "missing"} {
		t.Run(mode, func(t *testing.T) {
			d := newDaily(t)
			require.NoError(t, d.activate("5-1"))
			r, err := d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
			require.NoError(t, err)
			clock := windowClock(r.Window)
			original, err := clock.Marshal()
			require.NoError(t, err)
			var raw []byte
			switch mode {
			case "zero work":
				clock.Rules.Work = 0
				raw, err = clock.Marshal()
				require.NoError(t, err)
			case "bad bytes":
				raw = []byte{255}
			}
			keepertest.WriteRawProduction(t, d.ctx, types.ProductionClockKey, raw)
			require.ErrorIs(t, d.k.AdvanceProduction(d.ctx), types.ErrProductionClockUnavailable)
			_, err = d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
			require.ErrorIs(t, err, types.ErrProductionClockUnavailable)
			require.ErrorIs(t, d.activate("5-2"), types.ErrProductionClockUnavailable)
			_, err = d.k.ProductionWindow(d.ctx, &types.QueryProductionWindowRequest{})
			require.Error(t, err)
			d.k.SetStructAttribute(d.ctx, "1-5-1", uint64(types.StructStateMaterialized|types.StructStateBuilt|types.StructStateOnline|types.StructStateDestroyed))
			ctx := d.ctx.WithBlockHeight(101)
			d.k.SetStructDestructionQueueAtHeight(ctx, 101, "5-1")
			require.NotPanics(t, func() { d.k.BeginBlocker(ctx) })
			_, found := d.k.GetStruct(ctx, "5-1")
			require.True(t, found)
			require.Equal(t, uint64(types.PlayerPassiveDraw+500000), d.k.GetGridAttribute(ctx, "4-1-1"))
			queue := d.k.GetStructDestructionQueueExport(ctx)
			require.Len(t, queue, 1)
			ctx = ctx.WithBlockHeight(queue[0].SweepHeight)
			if mode == "missing" {
				d.k.BeginBlocker(ctx)
				require.Equal(t, queue, d.k.GetStructDestructionQueueExport(ctx))
				_, found = d.k.GetStruct(ctx, "5-1")
				require.True(t, found)
				return
			}
			keepertest.WriteRawProduction(t, ctx, types.ProductionClockKey, original)
			d.k.BeginBlocker(ctx)
			require.Empty(t, d.k.GetStructDestructionQueueExport(ctx))
			_, found = d.k.GetStruct(ctx, "5-1")
			require.False(t, found)
			require.Equal(t, uint64(types.PlayerPassiveDraw), d.k.GetGridAttribute(ctx, "4-1-1"))
			owner, err := d.k.ProductionByPlayer(ctx, &types.QueryProductionByPlayerRequest{PlayerId: "1-1"})
			require.NoError(t, err)
			require.Empty(t, owner.Mine.StructId)
		})
	}
}

func TestProductionMalformedOwner(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	for _, row := range [][]byte{{255}, {10, 3, '1', '-', '1'}} {
		keepertest.WriteRawProduction(t, d.ctx, types.ProductionOwnerKeyPrefix+"1-1", row)
		_, err := d.k.ProductionByPlayer(d.ctx, &types.QueryProductionByPlayerRequest{PlayerId: "1-1"})
		require.Error(t, err)
		_, err = d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
		require.ErrorIs(t, err, types.ErrProductionRecordInconsistent)
		require.ErrorIs(t, d.activate("5-2"), types.ErrProductionRecordInconsistent)
		require.Equal(t, uint64(types.PlayerPassiveDraw+500000), d.k.GetGridAttribute(d.ctx, "4-1-1"))
	}

}

func TestProductionRecoveryPreservesLocksAndStreaks(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	d.at(0, 102)
	require.NoError(t, d.activate("5-2"))
	d.at(0, 103)
	_, err := d.solve("5-1", 234153180)
	require.NoError(t, err)
	d.k.SetPlanetAttribute(d.ctx, "15-2-1", 42)
	_, err = d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-2"})
	require.NoError(t, err)
	d.at(0, 105) // restore activation charge within this same window
	require.ErrorContains(t, d.activate("5-1"), "solved_today")
	require.Equal(t, uint32(1), d.view("5-1").Progress)

	d.at(1, 120)
	require.NoError(t, d.activate("5-1"))
	var g types.GenesisState
	d.k.ExportProduction(d.ctx, &g)
	row := g.ProductionOwners[0]
	row.Mine.Job.Challenge = nil
	raw, err := row.Marshal()
	require.NoError(t, err)
	keepertest.WriteRawProduction(t, d.ctx, types.ProductionOwnerKeyPrefix+"1-1", raw)
	d.at(1, 122)
	require.NoError(t, d.activate("5-2")) // settles the damaged second step
	require.Nil(t, d.view("5-1").Job)
	require.Equal(t, uint32(1), d.view("5-1").Progress)
	d.at(1, 124)
	require.NoError(t, d.activate("5-1"))
	require.Equal(t, uint32(2), d.view("5-1").Job.Step)
	require.Equal(t, uint64(3), d.view("5-1").Attempt)
	require.Len(t, productionRepairs(t, d.ctx), 2)
}

func TestProductionRepairRejectsForeignPlanet(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))
	planet, ok := d.k.GetPlanet(d.ctx, "2-1")
	require.True(t, ok)
	planet.Owner = "1-999"
	d.k.SetPlanet(d.ctx, planet)
	d.k.SetPlanetAttribute(d.ctx, "14-2-1", 3)
	_, err := d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
	require.ErrorIs(t, err, types.ErrProductionRecordInconsistent)
	require.Equal(t, uint64(3), d.k.GetPlanetAttribute(d.ctx, "14-2-1"))
	require.Empty(t, productionRepairs(t, d.ctx))
}
