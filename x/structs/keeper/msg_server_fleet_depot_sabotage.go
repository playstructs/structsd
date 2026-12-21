package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) FleetDepotSabotage(goCtx context.Context, msg *types.MsgFleetDepotSabotage) (*types.MsgFleetDepotSabotageResponse, error) {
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
	result := &types.MsgFleetDepotSabotageResponse{}
	if err = cc.PermissionCheck(p, p, types.PermPlay); err != nil {
		return nil, err
	}
	strike, err := d.plan(msg.TypeId, 0, "sabotage")
	if err != nil {
		return nil, err
	}
	strike.apply()
	result.Quantity = strike.quantity
	cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotSabotage{
		EventFleetDepotSabotageDetail: &types.EventFleetDepotSabotageDetail{
			PlayerId: p.ID(), CallerAddress: msg.Creator, TypeId: msg.TypeId, Quantity: strike.quantity,
			Stock: strike.stock, Supply: strike.supply,
			ShortageBefore: deficit(strike.stock.DrawBefore, strike.supply),
			ShortageAfter:  deficit(strike.stock.DrawAfter, strike.supply),
		},
	})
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
