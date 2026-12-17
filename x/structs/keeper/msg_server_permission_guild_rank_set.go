package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

func (k msgServer) PermissionGuildRankSet(goCtx context.Context, msg *types.MsgPermissionGuildRankSet) (*types.MsgPermissionResponse, error) {
	emptyResponse := &types.MsgPermissionResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

	k.AddressEmitActivity(ctx, msg.Creator)

	if msg.ObjectId == "" {
		return emptyResponse, types.NewParameterValidationError("object_id", 0, "required")
	}
	if msg.GuildId == "" {
		return emptyResponse, types.NewParameterValidationError("guild_id", 0, "required")
	}
	if msg.Permission == 0 {
		return emptyResponse, types.NewParameterValidationError("permission", 0, "below_minimum").WithRange(1, 0)
	}

	if msg.Rank == 0 {
		return emptyResponse, types.NewParameterValidationError("rank", 0, "below_minimum").WithRange(1, 0)
	}

	player, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return emptyResponse, err
	}

	permissionedObject := cc.GetPermissionedObject(msg.ObjectId)
	if permissionedObject == nil {
		return emptyResponse, types.NewPermissionError("player", player.GetPlayerId(), "object", msg.ObjectId, msg.Permission, "permission_guild_rank_set")
	}

	if d, ok := permissionedObject.(*FleetDepotCache); ok && (msg.GuildId != d.GetOwnerId() || (types.Permission(msg.Permission) != types.PermTokenTransfer && types.Permission(msg.Permission) != types.PermSubstationConnection)) { return emptyResponse, depotError("invalid_rank_grant") }
	guild := cc.GetGuild(msg.GuildId)
	if guild.CheckGuild() != nil {
		return emptyResponse, types.NewObjectNotFoundError("guild", msg.GuildId)
	}

    if err := cc.PermissionAdministrationCheck(permissionedObject, player); err != nil {
        return emptyResponse, err
    }

	permissionErr := cc.PermissionCheck(permissionedObject, player, types.Permission(msg.Permission))
	if permissionErr != nil {
		return emptyResponse, permissionErr
	}

	cc.SetPermissionsGuildRank(permissionedObject, guild, types.Permission(msg.Permission), msg.Rank)
	cc.CommitAll()
	return &types.MsgPermissionResponse{}, nil
}
