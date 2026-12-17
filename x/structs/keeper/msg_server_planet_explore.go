package keeper

import (
	"context"
	"structs/x/structs/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (k msgServer) PlanetExplore(goCtx context.Context, msg *types.MsgPlanetExplore) (*types.MsgPlanetExploreResponse, error) {
	emptyResponse := &types.MsgPlanetExploreResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

	// Add an Active Address record to the
	// indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

	callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return emptyResponse, err
	}

	// Load the Player record
	player, playerLookupErr := cc.GetExistingPlayer(msg.PlayerId)
	if playerLookupErr != nil {
		return emptyResponse, playerLookupErr
	}

	// Check address play permissions
	permissionError := player.CanBePlayedBy(callingPlayer)
	if permissionError != nil {
		return emptyResponse, permissionError
	}

	// Is the Player online?
	readinessError := player.ReadinessCheck()
	if readinessError != nil {
		return emptyResponse, readinessError
	}

	// Validate the optional planet name up front so a bad name doesn't burn
	// the prior-planet completion attempt below.
	if msg.Name != "" {
		if err := types.ValidatePlanetName(msg.Name); err != nil {
			return emptyResponse, err
		}
	}

	// check if there is a planet currently
	// check that the planet can be completed
	// complete the previous planet
	if player.HasPlanet() {
		// Is the Fleet on station?
		if player.GetFleet().IsAway() {
			return emptyResponse, types.NewFleetStateError(player.GetFleetId(), "away", "explore")
		}

		planetCompletionError := player.GetPlanet().AttemptComplete()
		if planetCompletionError != nil {
			return emptyResponse, planetCompletionError
		}
	}

	planetExploreError := player.AttemptPlanetExplore()
	if planetExploreError != nil {
		return emptyResponse, planetExploreError
	}

	player.GetFleet().MigrateToNewPlanet(player.GetPlanet())

	// Apply the optional planet name to the newly explored planet. The name
	// follows the same rules as MsgPlanetUpdateName and emits the same UGC
	// moderation event when an actor names a planet on behalf of another
	// player via PermPlay delegation.
	if msg.Name != "" {
		newPlanet := player.GetPlanet()
		oldName := newPlanet.GetName()
		newPlanet.SetName(msg.Name)
		emitUGCModerationEventIfActorIsNotOwner(ctx, newPlanet, callingPlayer, types.UGCFieldName, oldName, msg.Name)
	}

	if cc.productionErr != nil {
		return emptyResponse, cc.productionErr
	}
	if err := cc.CommitAll(); err != nil {
		return nil, err
	}
	return &types.MsgPlanetExploreResponse{Planet: player.GetPlanet().GetPlanet()}, nil
}
