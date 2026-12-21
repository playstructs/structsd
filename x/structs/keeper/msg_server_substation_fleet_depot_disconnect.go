package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) SubstationFleetDepotDisconnect(goCtx context.Context, msg *types.MsgSubstationFleetDepotDisconnect) (*types.MsgSubstationFleetDepotDisconnectResponse, error) {
	ctx, write := sdk.UnwrapSDKContext(goCtx).CacheContext()
	cc := k.NewCurrentContext(ctx)
	p, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return nil, err
	}
	d, err := cc.GetExistingFleetDepot(msg.DepotId)
	if err != nil {
		return nil, err
	}
	result := &types.MsgSubstationFleetDepotDisconnectResponse{}
	if msg.SubstationId == "" || msg.SubstationId != d.depot.SubstationId {
		return nil, depotError("station_changed")
	}
	reason := "disconnect"
	if err = cc.PermissionCheck(d, p, types.PermSubstationConnection); err != nil {
		station, e := cc.GetExistingSubstation(msg.SubstationId)
		if e != nil {
			return nil, e
		}
		if err = cc.PermissionAdministrationCheck(station, p); err != nil {
			return nil, err
		}
		reason = "eject"
	}
	if err = d.connect("", reason, p.ID()); err != nil {
		return nil, err
	}
	if cc.productionErr != nil {
		return nil, cc.productionErr
	}
	k.AddressEmitActivity(ctx, msg.Creator)
	if err := cc.CommitAll(); err != nil {
		return nil, err
	}

	write()
	return result, nil
}
