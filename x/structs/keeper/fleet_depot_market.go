package keeper

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"math"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func referenceKey(height uint64) []byte {
	return binary.BigEndian.AppendUint64([]byte(types.FleetDepotReferencePrefix), height%types.FleetDepotWindow)
}

// Written after transaction execution, so H+3600 can still use H.
func (k Keeper) recordDepotReference(ctx context.Context) error {
	c := sdk.UnwrapSDKContext(ctx)
	h := uint64(c.BlockHeight())
	if c.BlockHeight() <= 0 || len(c.HeaderHash()) != 32 {
		return nil
	}
	data := binary.BigEndian.AppendUint64(nil, h)
	data = binary.BigEndian.AppendUint64(data, k.GetStructCount(ctx))
	return k.storeService.OpenKVStore(ctx).Set(referenceKey(h), append(data, c.HeaderHash()...))
}

func (h *StructCache) commercialWork(ref, execution uint64) (*types.QueryFleetDepotSellWorkResponse, error) {
	cc := h.CC
	c := sdk.UnwrapSDKContext(cc.ctx)
	if ref == 0 || execution <= ref || execution-ref > types.FleetDepotWindow {
		return nil, depotError("reference_window")
	}
	b, err := cc.k.storeService.OpenKVStore(cc.ctx).Get(referenceKey(ref))
	if err != nil {
		return nil, err
	}
	if len(b) != 48 || binary.BigEndian.Uint64(b) != ref || binary.BigEndian.Uint64(b[8:]) <= h.Structure.Index {
		return nil, depotError("missing_reference")
	}
	challenge, err := types.DepotChallenge(c.ChainID(), h.Structure.Owner, h.ID(), h.Structure.Type, ref, b[16:])
	if err != nil {
		return nil, err
	}
	work := types.DepotWork(h.Structure.Type)
	return &types.QueryFleetDepotSellWorkResponse{
		Version: types.FleetDepotProofVersion, StructId: h.ID(), PlayerId: h.Structure.Owner,
		TypeId: h.Structure.Type, ReferenceHeight: ref, ExpiresAt: ref + types.FleetDepotWindow,
		Work: work, Limit: math.MaxUint64 / work, Header: hex.EncodeToString(b[16:]),
		Challenge: hex.EncodeToString(challenge), Height: uint64(c.BlockHeight()),
	}, nil
}

func (h *StructCache) verifySale(m *types.MsgFleetDepotSell) error {
	ctx := sdk.UnwrapSDKContext(h.CC.ctx)
	height := uint64(ctx.BlockHeight())
	if ctx.ExecMode() == sdk.ExecModeSimulate || ctx.IsCheckTx() {
		height++
	}
	w, err := h.commercialWork(m.ReferenceHeight, height)
	if err != nil {
		return err
	}
	challenge, _ := hex.DecodeString(w.Challenge)
	if !types.CheckWorkProof(challenge, w.Work, m.Proof, m.Nonce) {
		return depotError("bad_proof")
	}
	return nil
}

type depotChange struct {
	depot                   *FleetDepotCache
	row                     *types.FleetDepotListing
	stock                   *types.FleetDepotStock
	supply, total, quantity uint64
}

func (p *depotChange) apply() { p.row.Stock = p.stock.StockAfter; p.depot.dirty = true }

// Quote exactly one bounded row. No mutation until both sides and the payment pass.
func (d *FleetDepotCache) plan(kind, qty uint64, action string) (*depotChange, error) {
	r, err := d.listing(kind)
	if err != nil {
		return nil, err
	}
	unit, err := d.unit(kind)
	if err != nil {
		return nil, err
	}
	draw, err := d.draw()
	if err != nil {
		return nil, err
	}
	supply, err := d.supply()
	if err != nil {
		return nil, err
	}
	stock := &types.FleetDepotStock{DepotId: d.ID(), GuildId: d.guild.ID(), Denom: d.guild.GetBankDenom(), StockBefore: r.Stock, DrawBefore: draw}
	if action == "sabotage" {
		if draw <= supply || r.Stock == 0 {
			return nil, depotError("no_exposure")
		}
		qty = min(r.Stock, 1+(draw-supply-1)/unit)
	} else if qty == 0 || supply < draw || d.depot.SubstationId == "" {
		return nil, depotError("invalid_quantity_or_power")
	}
	var price uint64
	switch action {
	case "buy", "sabotage":
		if qty > r.Stock {
			return nil, depotError("insufficient_stock")
		}
		stock.DrawAfter = draw - qty*unit
		stock.StockAfter = r.Stock - qty
		if action == "buy" {
			price = r.Ask
		}
	case "sell", "import":
		if r.Stock >= r.Maximum || qty > r.Maximum-r.Stock || qty > (supply-draw)/unit {
			return nil, depotError("intake_limit")
		}
		stock.DrawAfter = draw + qty*unit
		stock.StockAfter = r.Stock + qty
		if action == "sell" {
			price = r.Bid
		}
	default:
		return nil, depotError("invalid_action")
	}
	if (action == "sell" || action == "buy") && (price == 0 || price > math.MaxUint64/qty) {
		return nil, depotError("closed_or_overflow")
	}
	return &depotChange{d, r, stock, supply, price * qty, qty}, nil
}

func (p *depotChange) pay(from, to string) (*types.FleetDepotPayment, error) {
	coins := sdk.NewCoins(sdk.NewCoin(p.stock.Denom, sdkmath.NewIntFromUint64(p.total)))
	src, dst, err := p.depot.cc.payDepot(from, to, coins)
	if err != nil {
		return nil, err
	}
	return &types.FleetDepotPayment{
		PayerId: from, PayeeId: to, PayerAddress: src.String(), PayeeAddress: dst.String(),
		Denom: p.stock.Denom, UnitPrice: p.total / p.quantity, Total: p.total,
	}, nil
}
