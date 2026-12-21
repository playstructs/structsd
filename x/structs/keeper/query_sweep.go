package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"structs/x/structs/types"
)

// SweepPreview reads bank balances only. It neither checkpoints providers nor
// executes staking hooks, either of which could change the final payout.
func (k Keeper) SweepPreview(ctx context.Context, req *types.QuerySweepPreviewRequest) (*types.QuerySweepPreviewResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}
	addr, err := sdk.AccAddressFromBech32(req.Address)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	res := &types.QuerySweepPreviewResponse{}
	var rate string
	if id, _, found := k.GetProviderPoolAddress(ctx, addr.String()); found {
		if len(req.PriorityDenoms) != 0 {
			return nil, status.Error(codes.InvalidArgument, "provider sweeps do not accept priorities")
		}
		res.ProviderId = id
		if p, ok := k.GetProvider(ctx, id); ok {
			res.OwnerId, rate = p.Owner, p.Rate.Denom
		} else if r, ok := k.GetProviderRecovery(ctx, id); ok {
			res.OwnerId, rate = r.OwnerId, r.RateDenom
		} else {
			return nil, status.Error(codes.Internal, "provider pool has no owner")
		}
	} else if index := k.GetPlayerIndexFromAddress(ctx, addr.String()); index != 0 {
		res.OwnerId = GetObjectID(types.ObjectType_player, index)
	}
	plan, err := k.planSweep(ctx, addr, rate, req.PriorityDenoms)
	if err != nil {
		return nil, err
	}
	res.Coins, res.Incomplete = plan.coins, plan.incomplete
	return res, nil
}

func (k Keeper) ProviderRecovery(ctx context.Context, req *types.QueryProviderRecoveryRequest) (*types.QueryProviderRecoveryResponse, error) {
	if req == nil || req.ProviderId == "" {
		return nil, status.Error(codes.InvalidArgument, "missing provider id")
	}
	r, ok := k.GetProviderRecovery(ctx, req.ProviderId)
	if !ok {
		return nil, status.Error(codes.NotFound, "no pending provider payout")
	}
	return &types.QueryProviderRecoveryResponse{
		Recovery:          r,
		CollateralAddress: GetProviderCollateralPoolLocation(r.ProviderId).String(),
		EarningsAddress:   GetProviderEarningsPoolLocation(r.ProviderId).String(),
	}, nil
}
