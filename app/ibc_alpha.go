package app

import (
	"encoding/json"
	"strconv"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	transfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	client "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	connection "github.com/cosmos/ibc-go/v10/modules/core/03-connection/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	port "github.com/cosmos/ibc-go/v10/modules/core/05-port/types"
	tm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
)

type alphaPath struct {
	Host, Channel string
}

type alphaApproval struct {
	Connection, Client, Peer, PeerChannel string
	EscrowLimit, RollingLimit             uint64 // micro-Alpha
}

// Only a reviewed release may add a route. No public client, connection or
// channel has been approved for v0.24.0. No operator or genesis overrides.
func reviewedAlphaRoutes() map[alphaPath]alphaApproval {
	return map[alphaPath]alphaApproval{}
}

type alphaGate struct {
	port.ICS4Wrapper
	app    *App
	routes map[alphaPath]alphaApproval
}

func (g *alphaGate) matches(ctx sdk.Context, id string, route alphaApproval) bool {
	k := g.app.IBCKeeper
	ch, ok := k.ChannelKeeper.GetChannel(ctx, transfer.PortID, id)
	if !ok || ch.State != channel.OPEN || ch.Ordering != channel.UNORDERED ||
		ch.Version != transfer.V1 || ch.Counterparty.PortId != transfer.PortID ||
		ch.Counterparty.ChannelId != route.PeerChannel || len(ch.ConnectionHops) != 1 ||
		ch.ConnectionHops[0] != route.Connection {
		return false
	}
	conn, ok := k.ConnectionKeeper.GetConnection(ctx, route.Connection)
	if !ok || conn.State != connection.OPEN || conn.ClientId != route.Client {
		return false
	}
	state, found := k.ClientKeeper.GetClientState(ctx, route.Client)
	peer, ok := state.(*tm.ClientState)
	return found && ok && peer.ChainId == route.Peer && route.Peer != "" && route.Peer != ctx.ChainID()
}

// ICS-20 calls this after staging the bank movement and before writing the
// packet commitment. The enclosing SDK transaction rolls back both on error.
// Only the transfer module's own encoded packet reaches this wrapper.
func (g *alphaGate) SendPacket(ctx sdk.Context, sourcePort, sourceChannel string, height client.Height, timestamp uint64, data []byte) (uint64, error) {
	var packet transfer.FungibleTokenPacketData
	if sourcePort != transfer.PortID || json.Unmarshal(data, &packet) != nil || packet.Denom == "" {
		return 0, sdkerrors.ErrInvalidRequest.Wrap("invalid outgoing ICS-20 packet")
	}
	// A foreign voucher carries its complete trace, even when named ualpha.
	if packet.Denom != "ualpha" {
		return g.ICS4Wrapper.SendPacket(ctx, sourcePort, sourceChannel, height, timestamp, data)
	}
	route, ok := g.routes[alphaPath{ctx.ChainID(), sourceChannel}]
	if !ok || route.RollingLimit == 0 || route.EscrowLimit == 0 || !g.matches(ctx, sourceChannel, route) {
		return 0, sdkerrors.ErrUnauthorized.Wrap("unapproved native Alpha IBC route")
	}
	amount, err := strconv.ParseUint(packet.Amount, 10, 64)
	if err != nil || amount == 0 {
		return 0, sdkerrors.ErrInvalidRequest.Wrap("invalid Alpha packet amount")
	}
	escrow := transfer.GetEscrowAddress(sourcePort, sourceChannel)
	balance := g.app.BankKeeper.GetBalance(ctx, escrow, "ualpha")
	if balance.Amount.GT(sdkmath.NewIntFromUint64(route.EscrowLimit)) {
		return 0, sdkerrors.ErrUnauthorized.Wrap("Alpha channel escrow limit exceeded")
	}
	commit, err := g.app.StructsKeeper.PrepareAlphaExport(ctx, sourceChannel, amount, route.RollingLimit)
	if err != nil {
		return 0, err
	}
	seq, err := g.ICS4Wrapper.SendPacket(ctx, sourcePort, sourceChannel, height, timestamp, data)
	if err != nil {
		return 0, err
	}
	commit()
	return seq, nil
}
