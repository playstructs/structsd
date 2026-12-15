package keeper

import (
	"context"

	"github.com/cosmos/cosmos-sdk/runtime"
	"cosmossdk.io/store/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/cosmos-sdk/types/query"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"structs/x/structs/types"

    "encoding/binary"

)


func (k Keeper) Address(goCtx context.Context, req *types.QueryGetAddressRequest) (*types.QueryAddressResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	ctx := sdk.UnwrapSDKContext(goCtx)

    addressPermissionId := GetAddressPermissionIDBytes(req.Address)
    permissionValue := uint64(k.GetPermissionsByBytes(ctx, addressPermissionId))

	var permission types.QueryAddressResponse
    permission.Address  = req.Address
    permission.PlayerId = playerIdFromAddressIndex(k.GetPlayerIndexFromAddress(ctx, permission.Address))
    permission.Permissions = permissionValue
    // The client needs this to build the next registration proof, and needs it
    // for addresses that are not currently associated, which is exactly the case
    // a re-registration is.
    permission.ProofNonce = k.GetAddressProofNonce(ctx, permission.Address)

	return &permission, nil
}

// playerIdFromAddressIndex formats a player id from the address index, or "" when
// the address is unassociated. Index 0 means "not in the store" (see
// GetPlayerIndexFromAddress), and formatting it as GetObjectID(player, 0) would
// invent "1-0" — a player that does not exist and that AddressRevoke's callers
// correctly treat as still bound.
func playerIdFromAddressIndex(playerIndex uint64) string {
	if playerIndex == 0 {
		return ""
	}
	return GetObjectID(types.ObjectType_player, playerIndex)
}


func (k Keeper) AddressAll(goCtx context.Context, req *types.QueryAllAddressRequest) (*types.QueryAllAddressResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

    var permissions []*types.QueryAddressResponse

	ctx := sdk.UnwrapSDKContext(goCtx)

	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	addressPlayerStore := prefix.NewStore(store, types.KeyPrefix(types.AddressPlayerKey))

	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(addressPlayerStore, pagination, func(key []byte, value []byte) error {
		var permission types.QueryAddressResponse

        permission.Address = string(key)
        permission.PlayerId = playerIdFromAddressIndex(k.GetPlayerIndexFromAddress(ctx, permission.Address))

        addressPermissionId := GetAddressPermissionIDBytes(permission.Address)
        permission.Permissions = uint64(k.GetPermissionsByBytes(ctx, addressPermissionId))

        permissions = append(permissions, &permission)

        return nil
	})

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &types.QueryAllAddressResponse{Address: permissions, Pagination: pageRes}, nil
}

func (k Keeper) AddressAllByPlayer(goCtx context.Context, req *types.QueryAllAddressByPlayerRequest) (*types.QueryAllAddressResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "invalid request")
	}

	if len(req.PlayerId) > maxQueryIDLength {
		return nil, status.Error(codes.InvalidArgument, "player_id exceeds max length")
	}
	// Preserve the empty result for unknown or noncanonical player IDs.
	kind, index, err := types.ParseAssetOwnerID(req.PlayerId)
	if err != nil || kind != types.ObjectType_player {
		return &types.QueryAllAddressResponse{Pagination: &query.PageResponse{}}, nil
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	// Only this player's addresses should consume offsets and page slots.
	owned := prefix.NewStore(store, addressOwnerPrefix(index))
	associations := prefix.NewStore(store, types.KeyPrefix(types.AddressPlayerKey))
	var permissions []*types.QueryAddressResponse
	pagination, err := boundedPagination(req.Pagination)
	if err != nil {
		return nil, err
	}
	pageRes, err := query.Paginate(owned, pagination, func(key, _ []byte) error {
		if row := associations.Get(key); len(row) != 8 || binary.BigEndian.Uint64(row) != index {
			return status.Error(codes.Internal, "address owner index is inconsistent")
		}
		address := string(key)
		permissions = append(permissions, &types.QueryAddressResponse{
			Address:     address,
			PlayerId:    req.PlayerId,
			Permissions: uint64(k.GetPermissionsByBytes(ctx, GetAddressPermissionIDBytes(address))),
		})
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &types.QueryAllAddressResponse{Address: permissions, Pagination: pageRes}, nil
}
