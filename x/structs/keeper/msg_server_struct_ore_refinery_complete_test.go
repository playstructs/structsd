package keeper_test

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
	"testing"
)

func TestMsgStructOreRefineryComplete(t *testing.T) {
	d := newDaily(t)
	vault, err := types.VaultAddress("1-1")
	require.NoError(t, err)
	d.k.SetGridAttribute(d.ctx, "0-1-1", 0)
	require.Error(t, d.activate("5-2"))
	d.k.SetGridAttribute(d.ctx, "0-1-1", 1)
	for i, n := range []uint64{8213968, 1588375391, 942057401, 2072502141, 84534985, 1017411830} {
		d.at(int64(i), 102+10*int64(i))
		require.NoError(t, d.activate("5-2"))
		d.ctx = d.ctx.WithBlockHeight(d.ctx.BlockHeight() + 1)
		before := d.view("5-2")
		d.k.SetGridAttribute(d.ctx, "0-1-1", 0)
		_, err = d.solve("5-2", n)
		require.Error(t, err)
		require.Equal(t, before.Job, d.view("5-2").Job)
		d.k.SetGridAttribute(d.ctx, "0-1-1", 1)
		d.ctx = d.ctx.WithBlockHeight(d.ctx.BlockHeight() + 1)
		result, err := d.solve("5-2", n)
		require.NoError(t, err)
		require.Equal(t, uint32(i+1), result.CreditedStep)
		require.Equal(t, i == 5, result.Payout)
		require.False(t, d.view("5-2").Online)
		require.Error(t, d.activate("5-2"))
		owner, found := d.k.GetVaultOwner(d.ctx, vault)
		require.Equal(t, i == 5, found)
		if i < 5 {
			require.Equal(t, uint64(1), d.k.GetGridAttribute(d.ctx, "0-1-1"))
			continue
		}
		require.Equal(t, "1-1", owner)
		require.Zero(t, d.k.GetGridAttribute(d.ctx, "0-1-1"))
		require.Equal(t, int64(1000000), d.k.BankKeeper().SpendableCoin(d.ctx, vault, "ualpha").Amount.Int64())
		signer, err := sdk.AccAddressFromBech32(d.signer)
		require.NoError(t, err)
		require.True(t, d.k.BankKeeper().SpendableCoin(d.ctx, signer, "ualpha").IsZero())
	}
	count := 0
	for _, event := range d.ctx.EventManager().ABCIEvents() {
		if event.Type == "structs.structs.EventAlphaRefine" {
			e, err := sdk.ParseTypedEvent(event)
			require.NoError(t, err)
			detail := e.(*types.EventAlphaRefine).EventAlphaRefineDetail
			require.Equal(t, vault.String(), detail.VaultAddress)
			require.Equal(t, d.signer, detail.PrimaryAddress)
			count++
		}
	}
	require.Equal(t, 1, count)
}
