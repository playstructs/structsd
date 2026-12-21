package app_test

import (
	"encoding/json"
	"testing"
	"time"

	"cosmossdk.io/log"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/types"
)

type ibcTestApp struct{ *app.App }

func (a ibcTestApp) GetBaseApp() *baseapp.BaseApp { return a.BaseApp }
func (a ibcTestApp) GetTxConfig() client.TxConfig {
	return authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes)
}

func approveAlphaEndpoint(e *ibctesting.Endpoint) {
	e.Chain.App.(ibcTestApp).SetTestAlphaRoute(e.Chain.ChainID, e.ChannelID, app.TestAlphaApproval{
		Connection: e.ConnectionID, Client: e.ClientID, Peer: e.Counterparty.Chain.ChainID,
		PeerChannel: e.Counterparty.ChannelID, EscrowLimit: 1000, RollingLimit: 2000,
	})
}

func TestIBCTwoChain(t *testing.T) {
	coord := ibctesting.NewCustomAppCoordinator(t, 2, func() (ibctesting.TestingApp, map[string]json.RawMessage) {
		a, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, sim.AppOptionsMap{flags.FlagHome: t.TempDir()})
		require.NoError(t, err)
		return ibcTestApp{a}, a.DefaultGenesis()
	})
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	approveAlphaEndpoint(path.EndpointA)
	approveAlphaEndpoint(path.EndpointB)
	a, b := local.App.(ibcTestApp), remote.App.(ibcTestApp)
	addr := local.SenderAccount.GetAddress()
	destination := remote.SenderAccount.GetAddress()
	left, right := path.EndpointA.ChannelID, path.EndpointB.ChannelID
	ctx := local.GetContext()
	p := appendAppPlayer(t, a.StructsKeeper, ctx, addr)
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner, g.Creator = "0-911", 911, p.Id, p.Creator
	a.StructsKeeper.SetGuild(ctx, g)
	coin := sdk.NewInt64Coin("ualpha", 7)
	send := func(chain *ibctesting.TestChain, msg sdk.Msg) channel.Packet {
		result, err := chain.SendMsgs(msg)
		require.NoError(t, err)
		packet, err := ibctesting.ParsePacketFromEvents(result.Events)
		require.NoError(t, err)
		return packet
	}
	relay := func(packet channel.Packet, success bool) {
		_, ack, err := path.RelayPacketWithResults(packet)
		require.NoError(t, err)
		var response channel.Acknowledgement
		require.NoError(t, channel.SubModuleCdc.UnmarshalJSON(ack, &response))
		require.Equal(t, success, response.Success(), string(ack))
	}
	// Each real chain has its own validator set, IAVL state, signed transactions,
	// commitments and light clients. The in-process relayer supplies proofs.
	for _, owner := range []string{p.Id, g.Id, ""} {
		source := addr
		if owner != "" {
			var err error
			source, err = types.VaultAddress(owner)
			require.NoError(t, err)
		}
		// Give the counterparty the ordinary SDK origin policy on this
		// fixture copy only, so it can issue foreign native coins. All
		// Structs sends use the production policy and signed transactions.
		origin := b.TransferKeeper
		origin.BankKeeper = b.BankKeeper
		for _, denom := range []string{"uosmo", "uatom", "ualpha"} {
			foreign := sdk.NewInt64Coin(denom, 19)
			remoteCtx := remote.GetContext().WithEventManager(sdk.NewEventManager())
			fundRedelegationAccount(t, b.App, remoteCtx, destination, sdk.NewCoins(foreign))
			incoming := tr.NewMsgTransfer(tr.PortID, right, foreign, destination.String(), source.String(), local.GetTimeoutHeight(), 0, "")
			_, err := origin.Transfer(remoteCtx, incoming)
			require.NoError(t, err)
			packet, err := ibctesting.ParsePacketFromEvents(remoteCtx.EventManager().ABCIEvents())
			require.NoError(t, err)
			remote.NextBlock()
			native := a.BankKeeper.GetBalance(local.GetContext(), source, denom)
			relay(packet, true)
			voucher := sdk.NewInt64Coin(tr.NewDenom(denom, tr.NewHop(tr.PortID, left)).IBCDenom(), 19)
			require.Equal(t, voucher, a.BankKeeper.GetBalance(local.GetContext(), source, voucher.Denom))
			require.Equal(t, native, a.BankKeeper.GetBalance(local.GetContext(), source, denom))
			height := remote.GetTimeoutHeight()
			var back sdk.Msg = tr.NewMsgTransfer(tr.PortID, left, voucher, addr.String(), destination.String(), height, 0, "")
			if owner != "" {
				back = &types.MsgVaultIBCTransfer{
					Creator: addr.String(), OwnerId: owner, SourceChannel: left, Amount: voucher,
					Receiver: destination.String(), TimeoutRevision: height.RevisionNumber, TimeoutHeight: height.RevisionHeight,
				}
			}
			// Returning vouchers burns them. An error acknowledgement must
			// re-mint the very same traced coin to the original vault.
			if vaultSend, ok := back.(*types.MsgVaultIBCTransfer); ok && denom == "uosmo" {
				failed := *vaultSend
				failed.Receiver = "invalid-bech32"
				relay(send(local, &failed), false)
				require.Equal(t, voucher, a.BankKeeper.GetBalance(local.GetContext(), source, voucher.Denom))
			}
			remoteBalance := b.BankKeeper.GetBalance(remote.GetContext(), destination, denom)
			relay(send(local, back), true)
			require.True(t, a.BankKeeper.GetBalance(local.GetContext(), source, voucher.Denom).IsZero())
			require.Equal(t, remoteBalance.Add(foreign), b.BankKeeper.GetBalance(remote.GetContext(), destination, denom))
		}
		fundRedelegationAccount(t, a.App, local.GetContext(), source, sdk.NewCoins(coin))
		local.NextBlock()
		outbound := func(receiver string) channel.Packet {
			if owner == "" {
				return send(local, tr.NewMsgTransfer(tr.PortID, left, coin, addr.String(), receiver, remote.GetTimeoutHeight(), 0, "round-trip"))
			}
			return send(local, &types.MsgVaultIBCTransfer{Creator: addr.String(), OwnerId: owner, SourceChannel: left, Receiver: receiver, Amount: coin, TimeoutTimestamp: remote.GetTimeoutTimestamp(), PacketMemo: "round-trip"})
		}
		balance := func() sdk.Coin { return a.BankKeeper.GetBalance(local.GetContext(), source, coin.Denom) }
		start := balance()
		packet := outbound(destination.String())
		require.Equal(t, tr.NewFungibleTokenPacketData(coin.Denom, "7", source.String(), destination.String(), "round-trip").GetBytes(), packet.Data)
		require.True(t, balance().Amount.Equal(start.Sub(coin).Amount))
		relay(packet, true)
		voucher := sdk.NewInt64Coin(tr.NewDenom(coin.Denom, tr.NewHop(tr.PortID, right)).IBCDenom(), 7)
		require.Equal(t, voucher, b.BankKeeper.GetBalance(remote.GetContext(), destination, voucher.Denom))
		back := tr.NewMsgTransfer(tr.PortID, right, voucher, destination.String(), source.String(), local.GetTimeoutHeight(), 0, "")
		relay(send(remote, back), true)
		require.Equal(t, start, balance())
		require.True(t, b.BankKeeper.GetBalance(remote.GetContext(), destination, voucher.Denom).IsZero())

		// A bad destination produces an error acknowledgement after send.
		relay(outbound("invalid-bech32"), false)
		require.Equal(t, start, balance())
		if owner != "" {
			packet = outbound(destination.String())
			if owner == g.Id {
				// Treasury ownership can change while a packet is in flight.
				next := appendAppPlayer(t, a.StructsKeeper, local.GetContext(), local.SenderAccounts[1].SenderAccount.GetAddress())
				g.Owner = next.Id
				a.StructsKeeper.SetGuild(local.GetContext(), g)
				local.NextBlock()
			}
			coord.IncrementTimeBy(2 * time.Hour)
			remote.NextBlock()
			require.NoError(t, path.EndpointA.UpdateClient())
			require.NoError(t, path.EndpointA.TimeoutPacket(packet))
			require.Equal(t, start, balance())
			require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(local.GetContext(), tr.PortID, left, packet.Sequence))
			if owner == g.Id {
				_, err := local.SendMsgs(&types.MsgVaultIBCTransfer{
					Creator: addr.String(), OwnerId: owner, SourceChannel: left, Amount: coin,
					Receiver: destination.String(), TimeoutTimestamp: remote.GetTimeoutTimestamp(),
				})
				require.Error(t, err, "former owner cannot spend a refunded balance")
				require.Equal(t, start, balance())
			}
		}
		t.Logf("round trip and refunds succeeded for source %s (owner %q)", source, owner)
	}
	// Each owner sent twice, both vaults also timed out. Foreign vouchers
	// with a ualpha base denomination must not charge the native budget.
	require.Equal(t, uint64(8*7), grossAlpha(a.App, local.GetContext()))
	require.Equal(t, uint64(3*19), grossAlpha(b.App, remote.GetContext()))
}
