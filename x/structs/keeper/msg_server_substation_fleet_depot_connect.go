package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) SubstationFleetDepotConnect(goCtx context.Context, msg *types.MsgSubstationFleetDepotConnect) (*types.MsgSubstationFleetDepotConnectResponse, error) {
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
	result := &types.MsgSubstationFleetDepotConnectResponse{}
	if err = cc.PermissionCheck(d, p, types.PermSubstationConnection); err != nil {
		return nil, err
	}
	station, err := cc.GetExistingSubstation(msg.SubstationId)
	if err != nil {
		return nil, err
	}
	if err = station.CanManageConnectionsBy(p); err != nil {
		return nil, err
	}
	reason := "connect"
	if d.depot.SubstationId != "" {
		reason = "move"
	}
	if err = d.connect(station.ID(), reason, p.ID()); err != nil {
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
