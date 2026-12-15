package keeper_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

/* TestProductionFailureInBlockHookDoesNotHalt pins what CommitAll does when a
 * block hook trips the production side channel.
 *
 * The StructSweepDestroyed backstop takes a destroyed-but-online struct offline
 * in BeginBlock. GoOffline lowers the owner's load, and every load change
 * settles that owner's production first. If the owner's booking is
 * inconsistent the settlement refuses, productionErr is set, and CommitAll used
 * to panic with nothing above it to recover: a chain halt reachable from one
 * player's corrupted row. It must now drop that context's writes and carry on.
 */
func TestProductionFailureInBlockHookDoesNotHalt(t *testing.T) {
	d := newDaily(t)
	require.NoError(t, d.activate("5-1"))

	// A non-producer with a passive draw, so GoOffline goes through
	// StructsLoadDecrement rather than stopProduction.
	var other types.StructType
	for _, st := range types.CreateStructTypeGenesis() {
		if st.Category == types.ObjectType_planet && types.ProductionKind(st) == 0 && st.PassiveDraw > 0 {
			other = st
			break
		}
	}
	require.NotZero(t, other.Id, "no non-producing planetary struct type in genesis")
	d.k.SetStructType(d.ctx, other)
	u := testAppendStruct(d.k, d.ctx, types.Struct{Creator: d.signer, Owner: "1-1", LocationType: types.ObjectType_planet,
		LocationId: "2-1", Type: other.Id, OperatingAmbit: types.Ambit_land, Slot: 9})
	d.k.SetStructAttribute(d.ctx, "1-"+u.Id, uint64(types.StructStateMaterialized|types.StructStateBuilt|types.StructStateOnline|types.StructStateDestroyed))
	load := types.PlayerPassiveDraw + 500000 + other.PassiveDraw
	d.k.SetGridAttribute(d.ctx, "4-1-1", load)

	// A missing online bit makes the draw ambiguous. A bad planet
	// counter alone is recoverable and must not trigger this path.
	flags := d.k.GetStructAttribute(d.ctx, "1-5-1")
	d.k.SetStructAttribute(d.ctx, "1-5-1", flags&^uint64(types.StructStateOnline))

	ctx := d.ctx.WithBlockHeight(d.ctx.BlockHeight() + 1)
	d.k.SetStructDestructionQueueAtHeight(ctx, ctx.BlockHeight(), u.Id)
	require.NotPanics(t, func() { d.k.BeginBlocker(ctx) })

	// The backstop's writes were dropped as a unit rather than half-applied.
	require.Equal(t, load, d.k.GetGridAttribute(ctx, "4-1-1"))

	_, found := d.k.GetStruct(ctx, u.Id)
	require.True(t, found)
	require.NotZero(t, d.k.GetStructAttribute(ctx, "1-"+u.Id)&uint64(types.StructStateOnline))
	queue := d.k.GetStructDestructionQueueExport(ctx)
	require.Len(t, queue, 1)
	require.Equal(t, ctx.BlockHeight()+types.StructSweepDelay, queue[0].SweepHeight)

	_, err := d.ms.StructDeactivate(d.ctx, &types.MsgStructDeactivate{Creator: d.signer, StructId: "5-1"})
	require.ErrorIs(t, err, types.ErrProductionAccountingInconsistent)

	// Reconciliation before the retry allows exactly one successful debit.
	d.k.SetStructAttribute(ctx, "1-5-1", flags)
	ctx = ctx.WithBlockHeight(queue[0].SweepHeight)
	d.k.BeginBlocker(ctx)
	_, found = d.k.GetStruct(ctx, u.Id)
	require.False(t, found)
	require.Empty(t, d.k.GetStructDestructionQueueExport(ctx))
	require.Equal(t, load-other.PassiveDraw, d.k.GetGridAttribute(ctx, "4-1-1"))
}
