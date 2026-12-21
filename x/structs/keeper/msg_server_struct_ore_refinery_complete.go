package keeper

import (
	"context"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

func (k msgServer) StructOreRefineryComplete(goCtx context.Context, msg *types.MsgStructOreRefineryComplete) (*types.MsgStructOreRefineryStatusResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)
	empty := &types.MsgStructOreRefineryStatusResponse{}
	if !types.IsCanonicalObjectID(msg.StructId, types.ObjectType_struct) {
		return empty, types.NewObjectNotFoundError("struct", msg.StructId)
	}
	// A digest is 64 hex characters and a uint64 nonce at most 20 digits;
	// refuse anything else before loading state.
	if len(msg.Proof) != 64 || len(msg.Nonce) == 0 || len(msg.Nonce) > 20 {
		return empty, types.NewWorkFailureError("refine", msg.StructId, "malformed proof or nonce")
	}
	k.AddressEmitActivity(ctx, msg.Creator)
	signer, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return empty, err
	}
	structure := cc.GetStruct(msg.StructId)
	if err = structure.CheckStruct(); err != nil {
		return empty, err
	}
	if err = structure.GetOwner().CanRefineHashedBy(signer); err != nil {
		return empty, err
	}
	if err = structure.ReadinessCheck(); err != nil {
		return empty, err
	}
	result, err := structure.completeProduction(types.RefineKind, msg.Creator, msg.Proof, msg.Nonce)
	if err != nil {
		return empty, err
	}
	if err := cc.CommitAll(); err != nil {
		return empty, err
	}
	return &types.MsgStructOreRefineryStatusResponse{Struct: structure.GetStruct(), Production: result}, nil
}
