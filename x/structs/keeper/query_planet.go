package keeper

import (
	"context"
    "encoding/binary"
	"github.com/cosmos/cosmos-sdk/runtime"
	"cosmossdk.io/store/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"
	//sdkerrors "cosmossdk.io/errors"
	"github.com/cosmos/cosmos-sdk/types/query"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"structs/x/structs/types"
)

func (k Keeper) PlanetAll(goCtx context.Context, req *types.QueryAllPlanetRequest) (*types.QueryAllPlanetResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	var planets []types.Planet
	ctx := sdk.UnwrapSDKContext(goCtx)

	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	planetStore := prefix.NewStore(store, types.KeyPrefix(types.PlanetKey))

	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(planetStore, pagination, func(key []byte, value []byte) error {
		var planet types.Planet
		if err := k.cdc.Unmarshal(value, &planet); err != nil {
			return err
		}

		planets = append(planets, planet)
		return nil
	})

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &types.QueryAllPlanetResponse{Planet: planets, Pagination: pageRes}, nil
}

func (k Keeper) Planet(goCtx context.Context, req *types.QueryGetPlanetRequest) (*types.QueryGetPlanetResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	planet, found := k.GetPlanet(ctx, req.Id)
	if !found {
		return nil, types.ErrObjectNotFound
	}

    gridAttributes := k.GetGridAttributesByObject(ctx, req.Id)
    planetAttributes := k.GetPlanetAttributesByObject(ctx, req.Id)
    cc := k.NewCurrentContext(ctx)
    pc := cc.GetPlanet(req.Id)
    pc.Planet, pc.PlanetLoaded = planet, true
    planetAttributes.BlockStartOreMine = cc.projectPlanetKey(pc.BlockStartOreMineAttributeId, planetAttributes.BlockStartOreMine)
    planetAttributes.BlockStartOreRefine = cc.projectPlanetKey(pc.BlockStartOreRefineAttributeId, planetAttributes.BlockStartOreRefine)
    planetAttributes.OreMiningActiveQuantity = cc.projectPlanetKey(pc.OreMiningActiveQuantityAttributeId, planetAttributes.OreMiningActiveQuantity)
    planetAttributes.OreRefiningActiveQuantity = cc.projectPlanetKey(pc.OreRefiningActiveQuantityAttributeId, planetAttributes.OreRefiningActiveQuantity)

	return &types.QueryGetPlanetResponse{Planet: planet, GridAttributes: &gridAttributes, PlanetAttributes: &planetAttributes}, nil
}


func (k Keeper) PlanetAllByPlayer(goCtx context.Context, req *types.QueryAllPlanetByPlayerRequest) (*types.QueryAllPlanetResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	var planets []types.Planet
	ctx := sdk.UnwrapSDKContext(goCtx)

	ownerStore := planetOwnerStore(k, ctx, req.PlayerId)
	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(ownerStore, pagination, func(key []byte, _ []byte) error {
		planet, found := k.GetPlanet(ctx, string(key))
		if !found || planet.Owner != req.PlayerId {
			return status.Error(codes.Internal, "planet owner index is inconsistent")
		}
		planets = append(planets, planet)
		return nil
	})

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &types.QueryAllPlanetResponse{Planet: planets, Pagination: pageRes}, nil
}


func (k Keeper) PlanetAttribute(goCtx context.Context, req *types.QueryGetPlanetAttributeRequest) (*types.QueryGetPlanetAttributeResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	attr, ok := types.PlanetAttributeType_enum[req.AttributeType]
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unknown attribute")
	}
	key := GetPlanetAttributeIDByObjectId(attr, req.PlanetId)
	planetAttribute := k.NewCurrentContext(ctx).projectPlanetKey(key, k.GetPlanetAttribute(ctx, key))

	return &types.QueryGetPlanetAttributeResponse{Attribute: planetAttribute}, nil
}

func (k Keeper) PlanetAttributeAll(goCtx context.Context, req *types.QueryAllPlanetAttributeRequest) (*types.QueryAllPlanetAttributeResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

     var planetAttributes []*types.PlanetAttributeRecord

 	ctx := sdk.UnwrapSDKContext(goCtx)

 	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
 	gridStore := prefix.NewStore(store, types.KeyPrefix(types.PlanetAttributeKey))

	cc := k.NewCurrentContext(ctx)
	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(gridStore, pagination, func(key []byte, value []byte) error {

		planetAttributes = append(planetAttributes, &types.PlanetAttributeRecord{AttributeId: string(key), Value: cc.projectPlanetKey(string(key), binary.BigEndian.Uint64(value))})

         return nil
 	})

	return &types.QueryAllPlanetAttributeResponse{PlanetAttributeRecords: planetAttributes, Pagination: pageRes}, err
}