package app_test

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/types"
)

func grossAlpha(a *app.App, ctx sdk.Context) uint64 {
	var gs types.GenesisState
	a.StructsKeeper.ExportIbcAlphaWindows(ctx, &gs)
	var total uint64
	for _, row := range gs.IbcAlphaWindows {
		for _, amount := range row.Amounts {
			total += amount
		}
	}
	return total
}

func TestIBCAlphaClosedByDefault(t *testing.T) {
	coord := ibcTestCoordinator(t)
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	a := local.App.(ibcTestApp)
	from, to := local.SenderAccount.GetAddress(), remote.SenderAccount.GetAddress()
	coin := sdk.NewInt64Coin("ualpha", 7)
	fundRedelegationAccount(t, a.App, local.GetContext(), from, sdk.NewCoins(coin))
	local.NextBlock()
	ch := path.EndpointA.ChannelID
	before := a.BankKeeper.GetBalance(local.GetContext(), from, coin.Denom)
	_, err := local.SendMsgs(tr.NewMsgTransfer(tr.PortID, ch, coin, from.String(), to.String(), remote.GetTimeoutHeight(), 0, ""))
	require.ErrorContains(t, err, "unapproved native Alpha IBC route")
	ctx := local.GetContext()
	require.Equal(t, before, a.BankKeeper.GetBalance(ctx, from, coin.Denom))
	require.True(t, a.TransferKeeper.GetTotalEscrowForDenom(ctx, coin.Denom).IsZero())
	require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(ctx, tr.PortID, ch, 1))
	require.Zero(t, grossAlpha(a.App, ctx))
}

func TestIBCAlphaRouteAndBudget(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	localTransferChannel(a, ctx)
	addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	p := appendAppPlayer(t, a.StructsKeeper, ctx, addr)
	vault, err := types.VaultAddress(p.Id)
	require.NoError(t, err)
	for _, who := range []sdk.AccAddress{addr, vault} {
		fundRedelegationAccount(t, a, ctx, who, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 100)))
	}
	coin := sdk.NewInt64Coin("ualpha", 7)
	const ch = "channel-0"
	direct := &tr.MsgTransfer{SourcePort: tr.PortID, SourceChannel: ch, Sender: addr.String(), Receiver: "remote", Token: coin, TimeoutTimestamp: 1 << 63}
	viaVault := &types.MsgVaultIBCTransfer{Creator: addr.String(), OwnerId: p.Id, SourceChannel: ch, Receiver: "remote", Amount: coin, TimeoutTimestamp: 1 << 63}
	grantee := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	require.NoError(t, a.AuthzKeeper.SaveGrant(ctx, grantee, addr, authz.NewGenericAuthorization(sdk.MsgTypeURL(direct)), nil))
	exec := authz.NewMsgExec(grantee, []sdk.Msg{direct})
	attempt := func(c sdk.Context, msg sdk.Msg) error {
		branch, commit := c.CacheContext()
		_, err := a.MsgServiceRouter().Handler(msg)(branch, msg)
		if err == nil {
			commit()
		}
		return err
	}
	for name, mutate := range map[string]func(*app.TestAlphaApproval){
		"connection":           func(r *app.TestAlphaApproval) { r.Connection = "connection-1" },
		"client":               func(r *app.TestAlphaApproval) { r.Client = "07-tendermint-1" },
		"chain":                func(r *app.TestAlphaApproval) { r.Peer = "other-2" },
		"counterparty channel": func(r *app.TestAlphaApproval) { r.PeerChannel = "channel-9" },
		"zero escrow":          func(r *app.TestAlphaApproval) { r.EscrowLimit = 0 },
		"zero rolling":         func(r *app.TestAlphaApproval) { r.RollingLimit = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			route := fixtureAlphaRoute()
			mutate(&route)
			a.SetTestAlphaRoute(ctx.ChainID(), ch, route)
			for _, msg := range []sdk.Msg{direct, viaVault, &exec} {
				require.ErrorContains(t, attempt(ctx, msg), "unapproved native Alpha")
			}
		})
	}
	route := fixtureAlphaRoute()
	route.EscrowLimit, route.RollingLimit = 14, 21
	a.SetTestAlphaRoute(ctx.ChainID(), ch, route)
	require.ErrorContains(t, attempt(ctx.WithChainID("other-1"), direct), "unapproved")
	expired := *direct
	expired.TimeoutTimestamp = 1
	require.Error(t, attempt(ctx, &expired))
	require.Zero(t, grossAlpha(a, ctx))
	require.NoError(t, attempt(ctx, direct))
	require.NoError(t, attempt(ctx, viaVault))
	require.ErrorContains(t, attempt(ctx, &exec), "escrow limit")
	require.Equal(t, uint64(14), grossAlpha(a, ctx))
	route.EscrowLimit = 100
	a.SetTestAlphaRoute(ctx.ChainID(), ch, route)
	require.NoError(t, attempt(ctx, &exec))
	for _, msg := range []sdk.Msg{direct, viaVault, &exec} {
		require.ErrorContains(t, attempt(ctx, msg), "rolling export limit")
	}
	require.Equal(t, uint64(21), grossAlpha(a, ctx))
	require.Equal(t, sdk.NewInt64Coin("ualpha", 21), a.TransferKeeper.GetTotalEscrowForDenom(ctx, "ualpha"))
}
