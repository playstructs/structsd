package keeper

import (
	"context"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

func (k msgServer) AgreementDurationIncrease(goCtx context.Context, msg *types.MsgAgreementDurationIncrease) (*types.MsgAgreementResponse, error) {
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

    // Extending the duration is paid for out of the agreement owner's vault
    // below, so it is a token spend and needs the bit that authorizes one.
    // CanUpdate decides who may modify this agreement, nothing about whose money
    // may move.
    owner, ownerErr := cc.GetExistingAssetOwner(agreement.GetOwnerId())
    if ownerErr != nil {
        return emptyResponse, ownerErr
    }
    permissionError = cc.PermissionCheck(owner, activePlayer, types.PermTokenTransfer)
    if (permissionError != nil) {
        return emptyResponse, permissionError
    }

    // increase duration by adding more collateral
    paramError := agreement.DurationIncrease(msg.DurationIncrease)
    if paramError != nil {
        return emptyResponse, paramError
    }

    sources, errParam := cc.EnsureVaults(owner.ID())
    if errParam != nil {
        return emptyResponse, errParam
    }

    collateralAmountCoin, priceErr := agreement.GetProvider().GetProvider().Quote(agreement.GetCapacity(), msg.DurationIncrease)
    if priceErr != nil {
        return emptyResponse, priceErr
    }
    collateralAmountCoins := sdk.NewCoins(collateralAmountCoin)


    if !k.bankKeeper.HasBalance(ctx, sources[0], collateralAmountCoin) {
        return emptyResponse, types.NewPlayerAffordabilityError(activePlayer.GetPlayerId(), "agreement_duration_increase", collateralAmountCoin.String())
    }

    if err := agreement.GetProvider().reserveDeposit(collateralAmountCoin.Amount); err != nil {
        return emptyResponse, err
    }

    // move the funds from user to provider collateral pool
    errSend := k.bankKeeper.SendCoins(ctx, sources[0], agreement.GetProvider().GetCollateralPoolLocation(), collateralAmountCoins)
    if errSend != nil {
        return emptyResponse, errSend
    }

	cc.CommitAll()
	return &types.MsgAgreementResponse{}, nil
}
