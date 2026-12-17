package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k msgServer) FleetDepotUpdateListing(goCtx context.Context, msg *types.MsgFleetDepotUpdateListing) (*types.MsgFleetDepotUpdateListingResponse, error) {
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
	result := &types.MsgFleetDepotUpdateListingResponse{}
	if err = cc.PermissionCheck(d, p, types.PermTokenTransfer); err != nil {
		return nil, err
	}
	row, err := d.listing(msg.TypeId)
	if err != nil {
		return nil, err
	}
	next := types.FleetDepotListing{TypeId: msg.TypeId, Bid: msg.Bid, Ask: msg.Ask, Maximum: msg.Maximum, Stock: row.Stock}
	if row.Bid == next.Bid && row.Ask == next.Ask && row.Maximum == next.Maximum {
		return nil, depotError("unchanged_listing")
	}
	*row = next
	d.dirty = true
	cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotListing{
		EventFleetDepotListingDetail: &types.EventFleetDepotListingDetail{
			DepotId: d.ID(), GuildId: d.guild.ID(), Denom: d.guild.GetBankDenom(),
			CallerAddress: msg.Creator, PlayerId: p.ID(), Listing: &next,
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
