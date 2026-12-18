package keeper

import (
	"context"
	"strconv"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
	//"fmt"
)

func (k msgServer) StructActivate(goCtx context.Context, msg *types.MsgStructActivate) (*types.MsgStructStatusResponse, error) {
    emptyResponse := &types.MsgStructStatusResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
    cc := k.NewCurrentContext(ctx)

    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

    callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
       return emptyResponse, err
    }

    // load struct
    if !types.IsCanonicalObjectID(msg.StructId, types.ObjectType_struct) {
        return emptyResponse, types.NewObjectNotFoundError("struct", msg.StructId)
    }
    structure := cc.GetStruct(msg.StructId)
    if err := structure.CheckStruct(); err != nil {
        return emptyResponse, err
    }
    if _, ok := cc.GetStructType(structure.GetTypeId()); !ok {
        return emptyResponse, types.NewObjectNotFoundError("struct_type", strconv.FormatUint(structure.GetTypeId(), 10))
    }

    // Check to see if the caller has permissions to proceed
    permissionError := structure.CanBePlayedBy(callingPlayer)
    if (permissionError != nil) {
        return emptyResponse, permissionError
    }

    // Check Activation Readiness
        // Check Struct is Built
        // Check Struct is Offline
        // Check Player is Online
        // Check Player capacity
    readinessError := structure.ActivationReadinessCheck()
    if (readinessError != nil) {
        return emptyResponse, readinessError
    }

    if structure.GetOwner().GetCharge() < structure.GetStructType().ActivateCharge {
        return emptyResponse, types.NewInsufficientChargeError(structure.GetOwnerId(), structure.GetStructType().ActivateCharge, structure.GetOwner().GetCharge(), "activate").WithStructType(structure.GetTypeId()).WithStructId(msg.StructId)
    }

    // An extractor or refinery comes online only as a production job, which
    // books its draw for the current window and issues a fresh challenge.
    // GoOnline deliberately refuses producers, so this is the one way in.
    if kind := types.ProductionKind(structure.GetStructType()); kind != 0 {
        if err := structure.startProduction(kind); err != nil {
            return emptyResponse, err
        }
    } else {
        structure.GoOnline()
    }

    // MsgStructActivate is registered in app/ante/maps.go::ChargeMessages, which
    // means the ante chain reserves the player's per-block charge slot for this
    // transaction. The handler must therefore Discharge() to actually consume
    // it; otherwise the player's `lastAction` is never updated and the ante's
    // charge floor check (StructsDecorator) silently disagrees with the ante's
    // per-tx dedup (ThrottleDecorator) about whether the slot was used.
    structure.GetOwner().Discharge()

    if cc.productionErr != nil {
        return emptyResponse, cc.productionErr
    }
	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	return &types.MsgStructStatusResponse{Struct: structure.GetStruct()}, nil
}
