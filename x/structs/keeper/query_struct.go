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

func (k Keeper) StructAll(goCtx context.Context, req *types.QueryAllStructRequest) (*types.QueryAllStructResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	var structures []types.Struct
	ctx := sdk.UnwrapSDKContext(goCtx)

	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	structureStore := prefix.NewStore(store, types.KeyPrefix(types.StructKey))

	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(structureStore, pagination, func(key []byte, value []byte) error {
		var structure types.Struct
		if err := k.cdc.Unmarshal(value, &structure); err != nil {
			return err
		}

        /*
        if (structure.PowerSystem == 1) {
            structure.PowerSystemFuel = k.GetGridAttribute(ctx, GetGridAttributeIDByObjectId(types.GridAttributeType_fuel, structure.Id))
            structure.PowerSystemCapacity = k.GetGridAttribute(ctx, GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, structure.Id))
            structure.PowerSystemLoad = k.GetGridAttribute(ctx, GetGridAttributeIDByObjectId(types.GridAttributeType_load, structure.Id))

        }
        */

		structures = append(structures, structure)
		return nil
	})

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &types.QueryAllStructResponse{Struct: structures, Pagination: pageRes}, nil
}

func (k Keeper) Struct(goCtx context.Context, req *types.QueryGetStructRequest) (*types.QueryGetStructResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	structure, found := k.GetStruct(ctx, req.Id)
	if !found {
		return nil, types.ErrObjectNotFound
	}

    gridAttributes := k.GetGridAttributesByObject(ctx, req.Id)
    structAttributes := k.GetStructAttributesByObject(ctx, req.Id)
    cc := k.NewCurrentContext(ctx)
    unit := cc.GetStruct(req.Id)
    unit.Structure, unit.StructureLoaded = structure, true
    structAttributes.Status = cc.projectStatus(req.Id, structAttributes.Status)
    structAttributes.IsOnline = structAttributes.Status & uint64(types.StructStateOnline) != 0
    structDefenders :=  k.GetAllStructDefender(ctx, req.Id)

	return &types.QueryGetStructResponse{Struct: structure, GridAttributes: &gridAttributes, StructAttributes: &structAttributes, StructDefenders: structDefenders }, nil
}

func (k Keeper) StructAttribute(goCtx context.Context, req *types.QueryGetStructAttributeRequest) (*types.QueryGetStructAttributeResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	attr, ok := types.StructAttributeType_enum[req.AttributeType]
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "unknown attribute")
	}
	key := GetStructAttributeIDByObjectId(attr, req.StructId)
	structureAttribute := k.NewCurrentContext(ctx).projectStructKey(key, k.GetStructAttribute(ctx, key))

	return &types.QueryGetStructAttributeResponse{Attribute: structureAttribute}, nil
}

func (k Keeper) StructAttributeAll(goCtx context.Context, req *types.QueryAllStructAttributeRequest) (*types.QueryAllStructAttributeResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

     var structAttributes []*types.StructAttributeRecord

 	ctx := sdk.UnwrapSDKContext(goCtx)

 	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
 	gridStore := prefix.NewStore(store, types.KeyPrefix(types.StructAttributeKey))

	cc := k.NewCurrentContext(ctx)
	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(gridStore, pagination, func(key []byte, value []byte) error {

		structAttributes = append(structAttributes, &types.StructAttributeRecord{AttributeId: string(key), Value: cc.projectStructKey(string(key), binary.BigEndian.Uint64(value))})

         return nil
 	})

	return &types.QueryAllStructAttributeResponse{StructAttributeRecords: structAttributes, Pagination: pageRes}, err
}