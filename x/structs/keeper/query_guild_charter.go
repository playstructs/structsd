package keeper

import (
	"context"

	"structs/x/structs/types"
)

// GuildCharter retains the legacy query for compatibility. GuildCreate now
// charges the signing player's vault and rejects charter proofs.
func (k Keeper) GuildCharter(goCtx context.Context, req *types.QueryGuildCharter) (*types.QueryGuildCharterResponse, error) {
	return &types.QueryGuildCharterResponse{
		Anchor:          k.CharterAnchor(goCtx),
		Age:             k.CharterAge(goCtx),
		Difficulty:      uint32(k.CharterDifficulty(goCtx)),
		DifficultyRange: k.GetParams(goCtx).CharterDifficultyRange(),
	}, nil
}
