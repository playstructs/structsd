package keeper

import (
	"context"
	"strconv"
	"structs/x/structs/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (k msgServer) StructBuildComplete(goCtx context.Context, msg *types.MsgStructBuildComplete) (*types.MsgStructStatusResponse, error) {
    emptyResponse := &types.MsgStructStatusResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

	if !types.IsCanonicalObjectID(msg.StructId, types.ObjectType_struct) {
		return emptyResponse, types.NewObjectNotFoundError("struct", msg.StructId)
	}
	// Bound the request before state reads. Short proofs still get the
	// specific readiness error when the job is closed.
	if len(msg.Proof) > 64 || len(msg.Nonce) > 20 {
		return emptyResponse, types.NewWorkFailureError("build", msg.StructId, "oversized proof or nonce").WithReason("proof_rejected")
	}

    callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
       return emptyResponse, err
    }

	// Add an Active Address record to the
	// indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

	// load struct
	structure := cc.GetStruct(msg.StructId)
	if err := structure.CheckStruct(); err != nil {
		return emptyResponse, err
	}
	if _, ok := cc.GetStructType(structure.GetTypeId()); !ok {
		return emptyResponse, types.NewObjectNotFoundError("struct_type", strconv.FormatUint(structure.GetTypeId(), 10))
	}
	producer := types.ProductionKind(structure.GetStructType()) != 0

	// Check to see if the caller has permissions to proceed
    permissionError := structure.GetOwner().CanBuildHashedBy(callingPlayer)
    if (permissionError != nil) {
       return emptyResponse, permissionError
    }


	// A cancelled build stays unbuilt and slot-resident until the sweep, so
	// without this it would satisfy the check below and could be completed —
	// setting Built and re-adding the owner's load against a struct already
	// queued for deletion.
	if structure.IsDestroyed() {
		return emptyResponse, types.NewStructStateError(msg.StructId, "destroyed", "building", "build_complete")
	}

	if structure.IsBuilt() {
		return emptyResponse, types.NewStructStateError(msg.StructId, "built", "building", "build_complete")
	}

	if structure.GetOwner().IsOffline() {
		return emptyResponse, types.NewPlayerPowerError(structure.GetOwnerId(), "offline")
	}

    job := structure.buildWork()
    if err := checkWork(job, msg.Proof, msg.Nonce); err != nil {
        return emptyResponse, err
    }

    // Remove the BuildDraw load
	structure.GetOwner().StructsLoadDecrement(structure.GetStructType().BuildDraw)

	if !producer && !structure.GetOwner().CanSupportLoadAddition(structure.GetStructType().PassiveDraw) {
		return emptyResponse, types.NewPlayerPowerError(structure.GetOwnerId(), "capacity_exceeded").WithCapacity(structure.GetStructType().PassiveDraw, structure.GetOwner().GetAvailableCapacity())
	}

	/* A finished build starts at the type's full health.
	 *
	 * Health is stamped once, at InitiateStruct, from whatever MaxHealth the
	 * type carried then, and nothing writes it again except damage. A build in
	 * flight cannot be damaged - CanAttack refuses an unbuilt target outright -
	 * so for every ordinary build this is the value already there and this line
	 * changes nothing.
	 *
	 * It matters when the type's MaxHealth changed while the build was in
	 * flight. v0.18.0 raised planetary maxima from 3 to 6/8/10 and rebased only
	 * structs that were already built, so anything mid-build at that height
	 * completed at 3 against a maximum of 6 and stayed there for good. Stamping
	 * at completion instead of trusting the materialisation-time value closes
	 * that for any future change to a type, with no migration: an affected
	 * struct has to complete before it can be attacked, and completing is what
	 * corrects it.
	 */
	cc.SetStructAttribute(structure.HealthAttributeId, structure.GetStructType().MaxHealth)

	structure.closeBuild("completed")
	structure.StatusAddBuilt()
	if !producer {
		structure.GoOnline()
	}

	emitHashSuccess(ctx, msg.Creator, "build", msg.StructId, "", job.Work)

	if cc.productionErr != nil {
		return emptyResponse, cc.productionErr
	}
	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	return &types.MsgStructStatusResponse{Struct: structure.GetStruct()}, nil
}
