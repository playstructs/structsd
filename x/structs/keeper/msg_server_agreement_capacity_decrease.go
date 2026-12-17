package keeper

import (
	"context"
	sdk "github.com/cosmos/cosmos-sdk/types"
	//sdkerrors "cosmossdk.io/errors"
	"structs/x/structs/types"
)

func (k msgServer) AgreementCapacityDecrease(goCtx context.Context, msg *types.MsgAgreementCapacityDecrease) (*types.MsgAgreementResponse, error) {
    emptyResponse := &types.MsgAgreementResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)
    activePlayer, lookupErr := cc.GetSigningPlayer(msg.Creator)
    if lookupErr != nil {
        return emptyResponse, lookupErr
    }

    agreement, agreementErr := cc.GetExistingAgreement(msg.AgreementId)
    if agreementErr != nil {
        return emptyResponse, agreementErr
    }

    permissionError := agreement.CanUpdate(activePlayer)
    if (permissionError != nil) {
        return emptyResponse, permissionError
    }

    if err := agreement.CapacityDecrease(msg.CapacityDecrease); err != nil {
        return emptyResponse, err
    }

	cc.CommitAll()
	return &types.MsgAgreementResponse{}, nil
}
