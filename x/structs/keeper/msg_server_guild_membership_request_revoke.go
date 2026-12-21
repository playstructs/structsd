package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	//sdkerrors "cosmossdk.io/errors"
	"structs/x/structs/types"
)

func (k msgServer) GuildMembershipRequestRevoke(goCtx context.Context, msg *types.MsgGuildMembershipRequestRevoke) (*types.MsgGuildMembershipResponse, error) {
    emptyResponse := &types.MsgGuildMembershipResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)


    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

    callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
        return emptyResponse, err
    }

    if (msg.PlayerId == "") {
        msg.PlayerId = callingPlayer.GetPlayerId()
    }

	if msg.GuildId == "" {
		msg.GuildId = callingPlayer.GetGuildId()
	}

    guildMembershipApplication, guildMembershipApplicationError := cc.GetPendingGuildMembershipApplicationCache(callingPlayer, types.GuildJoinType_request, msg.GuildId, msg.PlayerId)
    if guildMembershipApplicationError != nil {
        return emptyResponse, guildMembershipApplicationError
    }

    guildMembershipApplicationError = guildMembershipApplication.VerifyRequestAsPlayer()
    if guildMembershipApplicationError != nil {
        return emptyResponse, guildMembershipApplicationError
    }

    guildMembershipApplicationError = guildMembershipApplication.RevokeRequest()
    if guildMembershipApplicationError != nil {
        return emptyResponse, guildMembershipApplicationError
    }

	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	return &types.MsgGuildMembershipResponse{GuildMembershipApplication: &guildMembershipApplication.GuildMembershipApplication}, nil
}
