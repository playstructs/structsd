package keeper

import (
	"context"
	"structs/x/structs/types"

	sdkerrors "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

/*
   message MsgPlanetRaidComplete {
     option (cosmos.msg.v1.signer) = "creator";

     string creator      = 1;
     string planetId     = 2;
     string playerId     = 3;
     string proof        = 4;
     string nonce        = 5;
   }

   message MsgPlanetRaidCompleteResponse { Planet planet = 1 [(gogoproto.nullable) = false]; }

*/

func (k msgServer) PlanetRaidComplete(goCtx context.Context, msg *types.MsgPlanetRaidComplete) (*types.MsgPlanetRaidCompleteResponse, error) {
    emptyResponse := &types.MsgPlanetRaidCompleteResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

	if !types.IsCanonicalObjectID(msg.FleetId, types.ObjectType_fleet) {
		return emptyResponse, types.NewObjectNotFoundError("fleet", msg.FleetId)
	}
	// Bound the request before state reads. Short proofs still get the
	// specific readiness error when the job is closed.
	if len(msg.Proof) > 64 || len(msg.Nonce) > 20 {
		return emptyResponse, types.NewWorkFailureError("raid", msg.FleetId, "oversized proof or nonce").WithReason("proof_rejected")
	}

	// Add an Active Address record to the
	// indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

    callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
        return emptyResponse, err
    }

	// Load Fleet
	fleet, fleetLoadError := cc.GetFleetById(msg.FleetId)
	if fleetLoadError != nil {
		return emptyResponse, fleetLoadError
	}

	// Check calling address can use Fleet
    permissionError := fleet.GetOwner().CanRaidHashedBy(callingPlayer)
    if (permissionError != nil) {
        return emptyResponse, permissionError
    }

	// check that the fleet is Away
	if !fleet.IsAway() || fleet.GetPlanet() == nil {
		return emptyResponse, types.NewFleetStateError(fleet.GetFleetId(), "on_station", "raid_complete")
	}

	// check that forward pointer for the fleet is ""
	if fleet.GetFleet().LocationListForward != "" {
		return emptyResponse, types.NewFleetStateError(fleet.GetFleetId(), "not_first_in_queue", "raid_complete").WithPosition(0)
	}

	// check that the player is online
	if fleet.GetOwner().IsOffline() {
		return emptyResponse, types.NewPlayerPowerError(fleet.GetOwnerId(), "offline")
	}

	/* A raid takes ore from a planet's owner, so the planet has to be one they
	 * still live on.
	 *
	 * Completing a planet leaves its Owner stamped and its record in the store:
	 * PlanetExplore points the player at a new planet and the old one stays
	 * loadable, still naming them. Nothing about the raid path noticed. The
	 * defences that make a live raid hard all hang off the owner's *current*
	 * planet - RefreshRaidVulnerability is only ever called on
	 * owner.GetPlanet(), so a historical planet's clock is started once by an
	 * arriving raider and then never reset again, decaying to a one-zero puzzle
	 * while the owner comes and goes from a planet they actually occupy. And
	 * IsDefenderCommandStructVulnerable asks whether the owner's fleet is on
	 * station, which for an abandoned planet is a question about somewhere else
	 * entirely.
	 *
	 * Stored ore is a player attribute rather than a planet one, so what the
	 * obsolete planet paid out was the victim's whole live balance.
	 *
	 * An active planet is always the owner's current one - PlanetExplore refuses
	 * to move a player on until AttemptComplete succeeds, and that fails while
	 * the planet still holds ore - so this is the whole of the condition.
	 */
	if !fleet.GetPlanet().IsActive() || fleet.GetPlanet().GetOwner().GetPlanetId() != fleet.GetPlanet().ID() {
		return emptyResponse, types.NewPlanetStateError(fleet.GetPlanet().GetPlanetId(), "not_active", "raid_complete")
	}

	// The raid hashing puzzle can only be won while the defending Command
	// Ship is offline, destroyed, or non-existent (shieldsVulnerable)
	if !fleet.GetPlanet().IsDefenderCommandStructVulnerable() {
		return emptyResponse, types.NewPlanetStateError(fleet.GetPlanet().GetPlanetId(), "shields_active", "raid_complete")
	}

	// Defensive: a zero start block would make currentAge the full chain
	// height, collapsing the puzzle difficulty to trivial
	blockStart := fleet.GetPlanet().GetBlockStartRaid()
	if blockStart == 0 {
		return emptyResponse, types.NewPlanetStateError(fleet.GetPlanet().GetPlanetId(), "raid_clock_unset", "raid_complete")
	}

	// A future anchor is not elapsed work. Unsigned subtraction would wrap
	// to an enormous age and accept a one-zero proof before the raid starts.
	blockHeight := uint64(ctx.BlockHeight())
	if ctx.BlockHeight() < 0 || blockHeight < blockStart {
		return emptyResponse, sdkerrors.Wrapf(types.ErrInvalidParameters, "block height %d precedes start block %d", blockHeight, blockStart)
	}

	raidedPlanet := fleet.GetPlanet().GetPlanetId()
    planet := fleet.GetPlanet().GetPlanet()
    if planet.LocationListStart != msg.FleetId || planet.Id != raidedPlanet || fleet.GetOwnerId() == planet.Owner {
        return emptyResponse, types.NewFleetStateError(msg.FleetId, "not_first_in_queue", "raid_complete")
    }
    job := fleet.GetPlanet().raidWork(msg.FleetId)
    if err := checkWork(job, msg.Proof, msg.Nonce); err != nil {
        return emptyResponse, err
    }

	// Award the Ore from the defender to attacker
	amountStolen := fleet.GetPlanet().GetOwner().GetStoredOre()
	if amountStolen > ^uint64(0)-fleet.GetOwner().GetStoredOre() {
		return emptyResponse, types.ErrInvalidParameters
	}
	fleet.GetOwner().StoredOreIncrement(amountStolen)
	fleet.GetPlanet().GetOwner().StoredOreEmpty()

	_ = ctx.EventManager().EmitTypedEvent(&types.EventOreTheft{&types.EventOreTheftDetail{VictimPlayerId: fleet.GetPlanet().GetOwnerId(), VictimPrimaryAddress: fleet.GetPlanet().GetOwner().GetPrimaryAddress(), ThiefPlayerId: fleet.GetOwnerId(), ThiefPrimaryAddress: fleet.GetOwner().GetPrimaryAddress(), Amount: amountStolen}})

	fleet.GetPlanet().raidCompleted = true
	// Move the Fleet back to Station
	fleet.SetLocationToPlanet(fleet.GetOwner().GetPlanet())

	_ = ctx.EventManager().EmitTypedEvent(&types.EventRaid{&types.EventRaidDetail{FleetId: fleet.GetFleetId(), PlanetId: raidedPlanet, Status: types.RaidStatus_raidSuccessful, SeizedOre: amountStolen}})
	emitHashSuccess(ctx, msg.Creator, "raid", msg.FleetId, raidedPlanet, job.Work)

	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	return &types.MsgPlanetRaidCompleteResponse{Fleet: fleet.GetFleet(), Planet: fleet.GetPlanet().GetPlanet(), OreStolen: amountStolen}, nil
}
