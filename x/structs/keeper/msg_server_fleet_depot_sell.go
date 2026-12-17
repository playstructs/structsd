package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) FleetDepotSell(goCtx context.Context, msg *types.MsgFleetDepotSell) (*types.MsgFleetDepotSellResponse, error) {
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
	result := &types.MsgFleetDepotSellResponse{}
	h, err := cc.saleHull(msg.StructId)
	if err != nil {
		return nil, err
	}
	if err = h.CanSellBy(p); err != nil {
		return nil, err
	}
	if err = h.saleReady(p); err != nil {
		return nil, err
	}
	s := h.Structure
	bid, err := d.plan(s.Type, 1, "sell")
	if err != nil {
		return nil, err
	}
	if msg.Denom != bid.stock.Denom || msg.MinimumTotal == 0 || msg.MinimumTotal > bid.total {
		return nil, depotError("price_or_currency")
	}
	if err = h.verifySale(msg); err != nil {
		return nil, err
	}
	defenders, err := cc.defenseKeys(s.Id)
	if err != nil {
		return nil, err
	}
	before := uint64(h.GetStatus())
	payment, err := bid.pay(d.ID(), p.ID())
	if err != nil {
		return nil, err
	}
	if err = h.shipOut(p, defenders); err != nil {
		return nil, err
	}
	bid.apply()
	result.Total = bid.total
	cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotShipOut{
		EventFleetDepotShipOutDetail: &types.EventFleetDepotShipOutDetail{
			PlayerId: p.ID(), CallerAddress: msg.Creator, DepotId: d.ID(), GuildId: d.guild.ID(),
			StructId: s.Id, TypeId: s.Type, FleetId: s.LocationId, PlanetId: p.GetPlanetId(),
			OperatingAmbit: s.OperatingAmbit, Slot: s.Slot, Quantity: 1, Stock: bid.stock,
			Payment: payment, StatusBefore: before,
			TerminalStatus: cc.structAttributes[h.StatusAttributeId].terminal,
		},
	})
	cc.actionEvents = append(cc.actionEvents, hashSuccessEvent(msg.Creator, "fleet-depot-sell", s.Id, p.GetPlanetId(), types.DepotWork(s.Type)))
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
