package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	transfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	client "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"

	"structs/x/structs/types"
)

// IBCTransferFn defers access until the app has installed the IBC keepers.
type IBCTransferFn func(context.Context, *transfer.MsgTransfer) (*transfer.MsgTransferResponse, error)

func (k msgServer) VaultIBCTransfer(goCtx context.Context, msg *types.MsgVaultIBCTransfer) (*types.MsgVaultIBCTransferResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)
	actor, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return nil, err
	}
	vault, err := cc.GetVault(msg.OwnerId)
	if err != nil {
		return nil, err
	}
	if err := vault.CanUseBy(actor, types.PermTokenTransfer); err != nil {
		return nil, err
	}

	if !channel.IsValidChannelID(msg.SourceChannel) {
		return nil, channel.ErrInvalidChannelIdentifier
	}
	if msg.TimeoutHeight == 0 && (msg.TimeoutRevision != 0 || msg.TimeoutTimestamp == 0) {
		return nil, types.NewParameterValidationError("timeout", msg.TimeoutHeight, "invalid_ibc_timeout")
	}
	// The SDK treats MaxUint256 as "all spendable". A vault authorization
	// must specify a fixed amount, even if more funds arrive before inclusion.
	if !msg.Amount.IsValid() || !msg.Amount.IsPositive() || msg.Amount.Amount.Equal(transfer.UnboundedSpendLimit()) {
		return nil, transfer.ErrInvalidAmount
	}
	packet := transfer.NewMsgTransfer(transfer.PortID, msg.SourceChannel, msg.Amount,
		vault.Address().String(), msg.Receiver, client.NewHeight(msg.TimeoutRevision, msg.TimeoutHeight),
		msg.TimeoutTimestamp, msg.PacketMemo)
	if err := packet.ValidateBasic(); err != nil {
		return nil, err
	}
	if k.transferFn == nil {
		return nil, sdkerrors.ErrNotSupported.Wrap("IBC transfer unavailable")
	}
	if _, err := cc.EnsureVaults(vault.ID()); err != nil {
		return nil, err
	}
	// x/transfer emits the packet events and refunds its sender on failure.
	result, err := k.transferFn(ctx, packet)
	if err != nil {
		return nil, err
	}
	k.AddressEmitActivity(ctx, msg.Creator)
	if err := cc.CommitAll(); err != nil {
		return nil, err
	}
	return &types.MsgVaultIBCTransferResponse{Sequence: result.Sequence}, nil
}
