package keeper

import (
	"context"
	"math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"

	"structs/x/structs/types"
)

func (d *FleetDepotCache) view() (*types.FleetDepotView, error) {
	cc := d.cc
	supply, err := d.supply()
	if err != nil {
		return nil, err
	}
	draw, err := d.draw()
	if err != nil {
		return nil, err
	}
	address, err := cc.depotAddress(d.ID())
	if err != nil {
		return nil, err
	}
	balance := cc.k.bankKeeper.SpendableCoin(cc.ctx, address, d.guild.GetBankDenom()).Amount
	available := uint64(math.MaxUint64)
	if balance.IsUint64() {
		available = balance.Uint64()
	}
	v := &types.FleetDepotView{
		Depot: &d.depot, GuildId: d.guild.ID(), Denom: d.guild.GetBankDenom(),
		VaultAddress: d.address.String(), Supply: supply, Draw: draw, Shortage: deficit(draw, supply),
		Balance: available, Height: uint64(sdk.UnwrapSDKContext(cc.ctx).BlockHeight()),
	}
	if d.depot.SubstationId != "" {
		v.Closing = cc.GetSubstation(d.depot.SubstationId).IsDeletionPending()
	}
	for _, r := range d.depot.Listings {
		f := types.FleetDepotFill{TypeId: r.TypeId}
		if supply >= draw && supply > 0 {
			if r.Ask > 0 {
				f.AskQuantity = min(r.Stock, math.MaxUint64/r.Ask)
			}
			if r.Bid > 0 && r.Maximum > r.Stock {
				unit, err := d.unit(r.TypeId)
				if err != nil {
					return nil, err
				}
				f.BidQuantity = min(r.Maximum-r.Stock, (supply-draw)/unit, available/r.Bid)
			}
		}
		v.Fills = append(v.Fills, f)
	}
	return v, nil
}

func (k Keeper) FleetDepot(ctx context.Context, r *types.QueryFleetDepotRequest) (*types.QueryFleetDepotResponse, error) {
	if r == nil {
		return nil, depotError("nil_request")
	}
	d, err := k.NewCurrentContext(ctx).GetExistingFleetDepot(r.DepotId)
	if err != nil {
		return nil, err
	}
	v, err := d.view()
	if err != nil {
		return nil, err
	}
	return &types.QueryFleetDepotResponse{View: v}, nil
}

func (k Keeper) depotPage(ctx context.Context, station string, page *query.PageRequest) (*types.QueryFleetDepotAllResponse, error) {
	cc := k.NewCurrentContext(ctx)
	req := types.QueryFleetDepotAllRequest{Pagination: page}
	var out []types.FleetDepotView
	if page != nil && page.Limit > 100 {
		copy := *page
		copy.Limit = 100
		req.Pagination = &copy
	}
	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	next, err := query.Paginate(k.depotStore(ctx, station), pagination, func(key, value []byte) error {
		var d *FleetDepotCache
		var err error
		if station == "" {
			var row types.FleetDepot
			if k.cdc.Unmarshal(value, &row) != nil || row.Id != string(key) {
				return depotError("invalid_depot")
			}
			d, err = cc.bindDepot(row)
		} else {
			d, err = cc.GetExistingFleetDepot(string(key))
		}
		if err != nil {
			return err
		}
		if station != "" && d.depot.SubstationId != station {
			return depotError("invalid_index")
		}
		v, err := d.view()
		if err != nil {
			return err
		}
		out = append(out, *v)
		return nil
	})
	return &types.QueryFleetDepotAllResponse{Depots: out, Pagination: next, Height: uint64(sdk.UnwrapSDKContext(ctx).BlockHeight())}, err
}

func (k Keeper) FleetDepotAll(ctx context.Context, r *types.QueryFleetDepotAllRequest) (*types.QueryFleetDepotAllResponse, error) {
	if r == nil {
		return nil, depotError("nil_request")
	}
	return k.depotPage(ctx, "", r.Pagination)
}

func (k Keeper) FleetDepotsBySubstation(ctx context.Context, r *types.QueryFleetDepotsBySubstationRequest) (*types.QueryFleetDepotsBySubstationResponse, error) {
	if r == nil || !types.IsCanonicalObjectID(r.SubstationId, types.ObjectType_substation) {
		return nil, depotError("invalid_station")
	}
	list, err := k.depotPage(ctx, r.SubstationId, r.Pagination)
	if err != nil {
		return nil, err
	}
	return &types.QueryFleetDepotsBySubstationResponse{Depots: list.Depots, Pagination: list.Pagination, Height: list.Height}, nil
}

func (k Keeper) FleetDepotSellWork(ctx context.Context, r *types.QueryFleetDepotSellWorkRequest) (*types.QueryFleetDepotSellWorkResponse, error) {
	if r == nil {
		return nil, depotError("nil_request")
	}
	cc := k.NewCurrentContext(ctx)
	h, err := cc.saleHull(r.StructId)
	if err != nil {
		return nil, err
	}
	height := uint64(sdk.UnwrapSDKContext(ctx).BlockHeight())
	ref := r.ReferenceHeight
	if ref == 0 {
		ref = height
	}
	w, err := h.commercialWork(ref, height+1)
	if err != nil {
		return nil, err
	}
	p, err := cc.GetExistingPlayer(w.PlayerId)
	if err != nil {
		return nil, err
	}
	if _, err = h.saleReady(p); err != nil {
		w.BlockedReason = err.Error()
	}
	return w, nil
}

func (k Keeper) FleetDepotQuote(ctx context.Context, r *types.QueryFleetDepotQuoteRequest) (*types.QueryFleetDepotQuoteResponse, error) {
	if r == nil {
		return nil, depotError("nil_request")
	}
	cc := k.NewCurrentContext(ctx)
	d, err := cc.GetExistingFleetDepot(r.DepotId)
	if err != nil {
		return nil, err
	}
	row, err := d.listing(r.TypeId)
	if err != nil {
		return nil, err
	}
	v := &types.QueryFleetDepotQuoteResponse{Denom: d.guild.GetBankDenom(), Height: uint64(sdk.UnwrapSDKContext(ctx).BlockHeight()), UnitPrice: row.Ask}
	blocked := func(err error) (*types.QueryFleetDepotQuoteResponse, error) {
		v.BlockedReason = err.Error()
		return v, nil
	}
	action := "buy"
	qty := r.Quantity
	if qty == 0 {
		qty = 1
	}
	if r.StructId != "" {
		action = "sell"
		v.UnitPrice = row.Bid
	}
	plan, err := d.plan(r.TypeId, qty, action)
	if err != nil {
		return blocked(err)
	}
	v.Supply = plan.supply
	v.DrawAfter = plan.stock.DrawAfter
	v.Total = plan.total
	payer := r.PlayerId
	if r.RecipientDepotId != "" {
		if action != "buy" || r.RecipientDepotId == d.ID() || r.Slot != 0 || r.OperatingAmbit != types.Ambit_none {
			return nil, depotError("invalid_import")
		}
		dest, err := cc.GetExistingFleetDepot(r.RecipientDepotId)
		if err != nil {
			return nil, err
		}
		intake, err := dest.plan(r.TypeId, qty, "import")
		if err != nil {
			return blocked(err)
		}
		v.RequiredPower = intake.stock.DrawAfter - intake.stock.DrawBefore
		payer = dest.ID()
	} else {
		if qty != 1 {
			return nil, depotError("invalid_quantity")
		}
		p, err := cc.GetExistingPlayer(r.PlayerId)
		if err != nil {
			return nil, err
		}
		if action == "buy" {
			s, err := cc.delivery(p, r.TypeId, r.OperatingAmbit, r.Slot)
			if err != nil {
				return blocked(err)
			}
			st, _ := cc.GetStructType(s.Type)
			v.RequiredPower = st.StructType.PassiveDraw
		} else {
			h, err := cc.saleHull(r.StructId)
			if err != nil {
				return blocked(err)
			}
			if h.Structure.Type != r.TypeId {
				return nil, depotError("wrong_type")
			}
			if _, err = h.saleReady(p); err != nil {
				return blocked(err)
			}
			v.RequiredPower = plan.stock.DrawAfter - plan.stock.DrawBefore
			payer = d.ID()
		}
	}
	addr, err := cc.depotAddress(payer)
	if err != nil {
		return nil, err
	}
	amount := k.bankKeeper.SpendableCoin(ctx, addr, v.Denom).Amount
	if amount.IsUint64() && amount.Uint64() < v.Total {
		return blocked(depotError("insufficient_funds"))
	}
	return v, nil
}
