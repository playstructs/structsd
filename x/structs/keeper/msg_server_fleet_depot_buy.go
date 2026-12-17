package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) FleetDepotBuy(goCtx context.Context, msg *types.MsgFleetDepotBuy) (*types.MsgFleetDepotBuyResponse, error) {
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
	result := &types.MsgFleetDepotBuyResponse{}
	if msg.Denom != d.guild.GetBankDenom() || msg.MaximumTotal == 0 {
		return nil, depotError("invalid_currency_or_limit")
	}
	offer, err := d.plan(msg.TypeId, msg.Quantity, "buy")
	if err != nil {
		return nil, err
	}
	if offer.total > msg.MaximumTotal {
		return nil, depotError("price_limit")
	}
	result.Total = offer.total
	switch msg.DeliveryMode {
	case "fleet":
		if msg.RecipientDepotId != "" || msg.Quantity != 1 {
			return nil, depotError("invalid_retail")
		}
		if err = cc.PermissionCheck(p, p, types.PermPlay|types.PermTokenTransfer); err != nil {
			return nil, err
		}
		s, e := cc.delivery(p, msg.TypeId, msg.OperatingAmbit, msg.Slot)
		if e != nil {
			return nil, e
		}
		payment, e := offer.pay(p.ID(), d.ID())
		if e != nil {
			return nil, e
		}
		if e = cc.shipIn(p, s); e != nil {
			return nil, e
		}
		result.StructId = s.Id
		cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotShipIn{
			EventFleetDepotShipInDetail: &types.EventFleetDepotShipInDetail{
				PlayerId: p.ID(), CallerAddress: msg.Creator, DepotId: d.ID(), GuildId: d.guild.ID(),
				StructId: s.Id, TypeId: s.Type, FleetId: s.LocationId, PlanetId: p.GetPlanetId(),
				OperatingAmbit: s.OperatingAmbit, Slot: s.Slot, Quantity: 1, Stock: offer.stock,
				Payment:       payment,
				InitialStatus: cc.GetStructAttribute(GetStructAttributeIDByObjectId(types.StructAttributeType_status, s.Id)),
			},
		})
	case "depot":
		if msg.RecipientDepotId == d.ID() || msg.OperatingAmbit != types.Ambit_none || msg.Slot != 0 {
			return nil, depotError("invalid_import")
		}
		receiver, e := cc.GetExistingFleetDepot(msg.RecipientDepotId)
		if e != nil {
			return nil, e
		}
		if err = cc.PermissionCheck(receiver, p, types.PermTokenTransfer); err != nil {
			return nil, err
		}
		intake, e := receiver.plan(msg.TypeId, msg.Quantity, "import")
		if e != nil {
			return nil, e
		}
		payment, e := offer.pay(receiver.ID(), d.ID())
		if e != nil {
			return nil, e
		}
		intake.apply()
		cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotImport{
			EventFleetDepotImportDetail: &types.EventFleetDepotImportDetail{
				PlayerId: p.ID(), CallerAddress: msg.Creator, TypeId: msg.TypeId, Quantity: msg.Quantity,
				Source: offer.stock, Receiver: intake.stock, Payment: payment,
			},
		})
	default:
		return nil, depotError("unknown_delivery_mode")
	}
	offer.apply()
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
