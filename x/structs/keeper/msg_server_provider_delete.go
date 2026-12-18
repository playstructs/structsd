package keeper

import (
	"context"
	sdk "github.com/cosmos/cosmos-sdk/types"
	//sdkerrors "cosmossdk.io/errors"
	"structs/x/structs/types"
)

func (k msgServer) ProviderDelete(goCtx context.Context, msg *types.MsgProviderDelete) (*types.MsgProviderResponse, error) {
    emptyResponse := &types.MsgProviderResponse{}
	ctx, write := sdk.UnwrapSDKContext(goCtx).CacheContext()
	ctx = ctx.WithValue(retiringProviderKey{}, msg.ProviderId)
	cc := k.NewCurrentContext(ctx)

    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)
    activePlayer, lookupErr := cc.GetSigningPlayer(msg.Creator)
    if lookupErr != nil {
        return emptyResponse, lookupErr
    }

    provider, providerErr := cc.GetExistingProvider(msg.ProviderId)
    if providerErr != nil {
        return emptyResponse, providerErr
    }

    permissionError := provider.CanBeDeletedBy(activePlayer)
    if (permissionError != nil) {
        return emptyResponse, permissionError
    }

    paramErr := provider.DeleteBatch(msg.BatchSize)
    if paramErr != nil {
        return emptyResponse, paramErr
    }

	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	write()
	return &types.MsgProviderResponse{}, nil
}
