package app_test

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/cosmos/cosmos-sdk/x/authz"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	client "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	connection "github.com/cosmos/ibc-go/v10/modules/core/03-connection/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	tm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func fixtureAlphaRoute() app.TestAlphaApproval {
	return app.TestAlphaApproval{
		Connection: "connection-0", Client: "07-tendermint-0", Peer: "test-peer-2",
		PeerChannel: "channel-7", EscrowLimit: 100, RollingLimit: 200,
	}
}

func localTransferChannel(a *app.App, ctx sdk.Context) {
	route := fixtureAlphaRoute()
	a.SetTestAlphaRoute(ctx.ChainID(), "channel-0", route)
	height := client.NewHeight(2, 9)
	a.IBCKeeper.ClientKeeper.SetClientState(ctx, route.Client, &tm.ClientState{
		ChainId: route.Peer, LatestHeight: height, TrustingPeriod: 14 * 24 * time.Hour,
	})
	a.IBCKeeper.ClientKeeper.SetClientConsensusState(ctx, route.Client, height, &tm.ConsensusState{Timestamp: ctx.BlockTime()})
	a.IBCKeeper.ConnectionKeeper.SetConnection(ctx, route.Connection, connection.ConnectionEnd{State: connection.OPEN, ClientId: route.Client})
	ch := a.IBCKeeper.ChannelKeeper
	ch.SetChannel(ctx, tr.PortID, "channel-0", channel.Channel{
		State: channel.OPEN, Ordering: channel.UNORDERED,
		Counterparty:   channel.Counterparty{PortId: tr.PortID, ChannelId: "channel-7"},
		ConnectionHops: []string{route.Connection}, Version: tr.V1,
	})
	ch.SetNextSequenceSend(ctx, tr.PortID, "channel-0", 1)
}

func TestIBCTransferPolicy(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	localTransferChannel(a, ctx)
	k := a.StructsKeeper
	addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, k, ctx, addr)
	vaults, err := k.NewCurrentContext(ctx).EnsureVaults(player.Id)
	require.NoError(t, err)
	vault := vaults[0]
	for _, denom := range []string{"uguild.0-1", "uore", "ustruct", "uother", "ibc/" + strings.Repeat("A", 64)} {
		t.Run(denom, func(t *testing.T) {
			coin := sdk.NewInt64Coin(denom, 7)
			fundRedelegationAccount(t, a, ctx, addr, sdk.NewCoins(coin))
			// The domestic path is independent of export policy.
			require.NoError(t, a.BankKeeper.SendCoins(ctx, addr, vault, sdk.NewCoins(coin)))
			fundRedelegationAccount(t, a, ctx, addr, sdk.NewCoins(coin))
			direct := &tr.MsgTransfer{SourcePort: tr.PortID, SourceChannel: "channel-0", Sender: addr.String(), Receiver: "remote", Token: coin, TimeoutTimestamp: 1 << 63}
			viaVault := &types.MsgVaultIBCTransfer{Creator: addr.String(), OwnerId: player.Id, SourceChannel: "channel-0", Receiver: "remote", Amount: coin, TimeoutTimestamp: 1 << 63}
			expected := "only ualpha"
			if strings.HasPrefix(denom, "ibc/") {
				expected = "denomination not found"
			}
			for _, msg := range []sdk.Msg{direct, viaVault} {
				branch, _ := ctx.CacheContext()
				_, err := a.MsgServiceRouter().Handler(msg)(branch, msg)
				require.ErrorContains(t, err, expected)
				require.Equal(t, coin, a.BankKeeper.GetBalance(branch, vault, denom))
				require.Equal(t, coin, a.BankKeeper.GetBalance(branch, addr, denom))
				require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(branch, tr.PortID, "channel-0", 1))
			}
			grantee := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
			require.NoError(t, a.AuthzKeeper.SaveGrant(ctx, grantee, addr, authz.NewGenericAuthorization(sdk.MsgTypeURL(direct)), nil))
			_, err := a.AuthzKeeper.DispatchActions(ctx, grantee, []sdk.Msg{direct})
			require.ErrorContains(t, err, expected)
		})
	}
}

func TestIBCVaultValidation(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	localTransferChannel(a, ctx)
	k := a.StructsKeeper
	actor := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	p := appendAppPlayer(t, k, ctx, actor)
	peer := appendAppPlayer(t, k, ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner, g.Creator = "0-911", 911, peer.Id, peer.Creator
	k.SetGuild(ctx, g)
	coin := sdk.NewInt64Coin("ualpha", 7)
	for _, owner := range []string{p.Id, g.Id, peer.Id} {
		vault, err := types.VaultAddress(owner)
		require.NoError(t, err)
		fundRedelegationAccount(t, a, ctx, vault, sdk.NewCoins(coin))
	}
	base := types.MsgVaultIBCTransfer{Creator: p.Creator, OwnerId: p.Id, Amount: coin, SourceChannel: "channel-0", Receiver: "remote", TimeoutTimestamp: 1 << 63}
	require.False(t, ante.IsAnyFreeTransaction([]sdk.Msg{&base}))
	require.False(t, ante.IsAnyFreeTransaction([]sdk.Msg{&types.MsgFleetMove{}, &base}))
	require.Equal(t, types.PermTokenTransfer, ante.PermissionMap[sdk.MsgTypeURL(&base)])
	for _, tc := range []struct {
		name   string
		change func(*types.MsgVaultIBCTransfer)
	}{
		{"no amount", func(m *types.MsgVaultIBCTransfer) { m.Amount = sdk.Coin{} }},
		{"zero", func(m *types.MsgVaultIBCTransfer) { m.Amount = sdk.NewInt64Coin("ualpha", 0) }},
		{"unbounded", func(m *types.MsgVaultIBCTransfer) { m.Amount = sdk.NewCoin("ualpha", tr.UnboundedSpendLimit()) }},
		{"insufficient", func(m *types.MsgVaultIBCTransfer) { m.Amount = sdk.NewInt64Coin("ualpha", 8) }},
		{"no timeout", func(m *types.MsgVaultIBCTransfer) { m.TimeoutTimestamp = 0 }},
		{"revision only", func(m *types.MsgVaultIBCTransfer) { m.TimeoutRevision = 1 }},
		{"expired", func(m *types.MsgVaultIBCTransfer) { m.TimeoutTimestamp = 1 }},
		{"empty receiver", func(m *types.MsgVaultIBCTransfer) { m.Receiver = "" }},
		{"receiver length", func(m *types.MsgVaultIBCTransfer) { m.Receiver = strings.Repeat("a", tr.MaximumReceiverLength+1) }},
		{"memo length", func(m *types.MsgVaultIBCTransfer) { m.PacketMemo = strings.Repeat("a", tr.MaximumMemoLength+1) }},
		{"wrong protocol", func(m *types.MsgVaultIBCTransfer) { m.SourceChannel = "07-tendermint-0" }},
		{"unknown channel", func(m *types.MsgVaultIBCTransfer) { m.SourceChannel = "channel-777" }},
		{"foreign guild", func(m *types.MsgVaultIBCTransfer) { m.OwnerId = g.Id }},
		{"foreign player", func(m *types.MsgVaultIBCTransfer) { m.OwnerId = peer.Id }},
		{"unknown owner", func(m *types.MsgVaultIBCTransfer) { m.OwnerId = "1-99999" }},
		{"weak key", nil}, {"bank frozen", nil}, {"transfers disabled", nil}, {"circuit", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := base
			branch, _ := ctx.CacheContext()
			if tc.change != nil {
				tc.change(&msg)
			}
			switch tc.name {
			case "weak key":
				k.SetPermissionsByBytes(branch, keeper.GetAddressPermissionIDBytes(actor.String()), types.PermPlay)
			case "bank frozen":
				a.BankKeeper.SetSendEnabled(branch, coin.Denom, false)
			case "transfers disabled":
				a.TransferKeeper.SetParams(branch, tr.NewParams(false, true))
			case "circuit":
				require.NoError(t, a.CircuitBreakerKeeper.DisableList.Set(branch, sdk.MsgTypeURL(&tr.MsgTransfer{})))
			}
			_, err := a.MsgServiceRouter().Handler(&msg)(branch, &msg)
			require.Error(t, err)
		})
	}
}

func TestIBCSignedVaultRollback(t *testing.T) {
	for _, mode := range []string{"timeout", "batch", "authz", "permission", "withdraw", "owner mismatch", "address export", "vault export"} {
		t.Run(mode, func(t *testing.T) {
			a, ctx := setupReactorAppGenesis(t, 1, true)
			localTransferChannel(a, ctx)
			k := a.StructsKeeper
			key := secp256k1.GenPrivKey()
			addr := sdk.AccAddress(key.PubKey().Address())
			p := appendAppPlayer(t, k, ctx, addr)
			vault, err := types.VaultAddress(p.Id)
			require.NoError(t, err)
			coin := sdk.NewInt64Coin("ualpha", 7)
			if mode == "address export" || mode == "vault export" {
				coin.Denom = "uother"
			}
			fundRedelegationAccount(t, a, ctx, vault, sdk.NewCoins(coin))
			_, found := k.GetVaultOwner(ctx, vault)
			require.False(t, found)
			transfer := &types.MsgVaultIBCTransfer{Creator: p.Creator, OwnerId: p.Id, Amount: coin, SourceChannel: "channel-0", Receiver: "remote", TimeoutTimestamp: 1 << 63}
			msgs := []sdk.Msg{transfer}
			switch mode {
			case "address export":
				fundRedelegationAccount(t, a, ctx, addr, sdk.NewCoins(coin))
				msgs = []sdk.Msg{&tr.MsgTransfer{Sender: p.Creator, Token: coin, SourcePort: tr.PortID, SourceChannel: "channel-0", Receiver: "remote", TimeoutTimestamp: 1 << 63}}
			case "timeout":
				transfer.TimeoutTimestamp = 1
			case "batch":
				failed := *transfer
				failed.TimeoutTimestamp = 0
				msgs = append(msgs, &failed)
			case "authz":
				exec := authz.NewMsgExec(addr, msgs)
				msgs = []sdk.Msg{&exec}
			case "permission":
				k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(addr.String()), types.PermPlay)
			case "withdraw", "owner mismatch":
				send := &types.MsgPlayerSend{Creator: p.Creator, FromAddress: vault.String(), FromOwnerId: p.Id, ToAddress: p.Creator, Amount: sdk.NewCoins(coin)}
				if mode == "owner mismatch" {
					other := appendAppPlayer(t, k, ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
					wrong, err := types.VaultAddress(other.Id)
					require.NoError(t, err)
					fundRedelegationAccount(t, a, ctx, wrong, sdk.NewCoins(coin))
					send.FromAddress = wrong.String()
				}
				msgs = []sdk.Msg{send}
			}
			signer := a.AccountKeeper.GetAccount(ctx, addr)
			config := authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes)
			tx, err := sim.GenSignedMockTx(rand.New(rand.NewSource(1)), config, msgs, nil, ante.DefaultFreeGasCap, jailGateChainID, []uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := config.TxEncoder()(tx)
			require.NoError(t, err)
			block, err := a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Txs: [][]byte{wire}})
			require.NoError(t, err)
			res := block.TxResults[0]
			ctx = a.NewContext(false)
			owner, indexed := k.GetVaultOwner(ctx, vault)
			if mode == "withdraw" {
				require.Zero(t, res.Code, res.Log)
				require.Equal(t, p.Id, owner)
				require.Equal(t, coin, a.BankKeeper.GetBalance(ctx, addr, coin.Denom))
				require.True(t, a.BankKeeper.GetBalance(ctx, vault, coin.Denom).IsZero())
			} else {
				require.NotZero(t, res.Code, res.Log)
				if mode == "address export" || mode == "vault export" {
					require.Contains(t, res.Log, "only ualpha")
				}
				if mode == "authz" {
					require.Equal(t, ante.ErrNestedStructsMessage.ABCICode(), res.Code, res.Log)
				}
				if mode == "batch" {
					require.Contains(t, res.Log, "message index: 1")
				}
				require.False(t, indexed)
				require.Equal(t, coin, a.BankKeeper.GetBalance(ctx, vault, coin.Denom))
			}
			require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(ctx, tr.PortID, "channel-0", 1))
			require.Zero(t, grossAlpha(a, ctx))
			require.True(t, a.TransferKeeper.GetTotalEscrowForDenom(ctx, coin.Denom).IsZero())
		})
	}
}
