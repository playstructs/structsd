package keeper

import (
	"context"
	"structs/x/structs/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (k msgServer) AllocationDelete(goCtx context.Context, msg *types.MsgAllocationDelete) (*types.MsgAllocationDeleteResponse, error) {
    emptyResponse := &types.MsgAllocationDeleteResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

    activePlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
        return emptyResponse, types.NewPlayerRequiredError(msg.Creator, "allocation_delete")
    }

	allocation, allocationFound := cc.GetAllocation(msg.AllocationId)
	if (!allocationFound) {
		return emptyResponse, types.NewObjectNotFoundError("allocation", msg.AllocationId)
	}

    permissionErr := allocation.CanSourceDetailsBeUpdatedBy(activePlayer)
    if permissionErr != nil {
        permissionErr = allocation.CanBeDeletedBy(activePlayer)
        if permissionErr != nil {
            return emptyResponse, permissionErr
        }
    }

    if allocation.GetAllocation().Type != types.AllocationType_dynamic {
        source := allocation.GetSource()
        // Guild administrators can revoke committed guild power. Provider
        // agreements keep their explicit settlement/closure path.
        if allocation.IsProviderAgreement() || cc.allocationSourceGuild(source) == nil {
            return emptyResponse, types.NewAllocationError(allocation.GetSourceId(), "immutable_type").WithFieldChange("type", allocation.GetAllocation().Type.String(), "dynamic")
        }
        if err := cc.PermissionAdministrationCheck(source, activePlayer); err != nil {
            return emptyResponse, err
        }
    }

    // Destroy settles any agreement backed by this allocation, so a failed
    // payout must abort rather than tear the allocation down unpaid.
    if err := allocation.Destroy(); err != nil {
        return emptyResponse, err
    }

	if err := cc.CommitAll(); err != nil {
		return emptyResponse, err
	}
	return &types.MsgAllocationDeleteResponse{
		AllocationId: msg.AllocationId,
	}, nil

}
