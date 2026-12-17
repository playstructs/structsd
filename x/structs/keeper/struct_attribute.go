package keeper

import (
	"encoding/binary"
	"context"
	"github.com/cosmos/cosmos-sdk/runtime"
	"cosmossdk.io/store/prefix"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
	storetypes "cosmossdk.io/store/types"

	//sdkerrors "cosmossdk.io/errors"

	"fmt"
)



// GetStructAttributeID returns the string representation of the ID
func GetStructAttributeID(structAttributeType types.StructAttributeType, objectType types.ObjectType, objectId uint64) string {
    id := fmt.Sprintf("%d-%d-%d", structAttributeType, objectType, objectId)
	return id
}

// GetStructAttributeIDByObjectId returns the string representation of the ID
func GetStructAttributeIDByObjectId(structAttributeType types.StructAttributeType, objectId string) string {
    id := fmt.Sprintf("%d-%s", structAttributeType, objectId)
	return id
}

// GetStructAttributeIDByObjectIdAndSubIndex returns the string representation of the ID
func GetStructAttributeIDByObjectIdAndSubIndex(structAttributeType types.StructAttributeType, objectId string, index uint64) string {
    id := fmt.Sprintf("%d-%s-%d", structAttributeType, objectId, index)
	return id
}

func (k Keeper) GetStructAttribute(ctx context.Context, structAttributeId string) (amount uint64) {
	structAttributeStore := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructAttributeKey))

	bz := structAttributeStore.Get([]byte(structAttributeId))

	if bz == nil {
        // return error?
        // err =
		amount = 0
	} else {
		amount = binary.BigEndian.Uint64(bz)
	}

	return
}

func (k Keeper) ClearStructAttribute(ctx context.Context, structAttributeId string) error {
	structAttributeStore := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructAttributeKey))
	structAttributeStore.Delete([]byte(structAttributeId))

    ctxSDK := sdk.UnwrapSDKContext(ctx)
    err := ctxSDK.EventManager().EmitTypedEvent(&types.EventStructAttribute{&types.StructAttributeRecord{AttributeId: structAttributeId, Value: 0}})
    k.logger.Info("Struct Change (Clear)", "structAttributeId", structAttributeId)
    return err
}


func (k Keeper) SetStructAttribute(ctx context.Context, structAttributeId string, amount uint64) error {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructAttributeKey))

	bz := make([]byte, 8)
	binary.BigEndian.PutUint64(bz, amount)

	store.Set([]byte(structAttributeId), bz)


	ctxSDK := sdk.UnwrapSDKContext(ctx)
    err := ctxSDK.EventManager().EmitTypedEvent(&types.EventStructAttribute{&types.StructAttributeRecord{AttributeId: structAttributeId, Value: amount}})
    k.logger.Info("Struct Change (Set)", "structAttributeId", structAttributeId, "amonunt", amount)
    return err
}


func (k Keeper) GetStructAttributesByObject(ctx context.Context, objectId string) (types.StructAttributes) {
    status := k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_status, objectId))
    return types.StructAttributes{
        Health: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_health, objectId)),
        Status: status,

        BlockStartBuild: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartBuild, objectId)),
        BlockStartOreMine: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreMine, objectId)),
        BlockStartOreRefine: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreRefine, objectId)),

        ProtectedStructIndex: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_protectedStructIndex, objectId)),

        //typeCount: k.GetStructAttribute(ctx, GetStructAttributeIDByObjectIdAndSubIndex(types.StructAttributeType_typeCount, objectId),

        IsMaterialized:    types.StructState(status)&types.StructStateMaterialized != 0,
        IsBuilt:           types.StructState(status)&types.StructStateBuilt != 0,
        IsOnline:          types.StructState(status)&types.StructStateOnline != 0,
        IsHidden:          types.StructState(status)&types.StructStateHidden != 0,
        IsDestroyed:       types.StructState(status)&types.StructStateDestroyed != 0,
        IsShippedIn:       types.StructState(status)&types.StructStateShippedIn != 0,
        IsShippedOut:      types.StructState(status)&types.StructStateShippedOut != 0,
        IsLocked:          types.StructState(status)&types.StructStateLocked != 0,

  }
}

func (k Keeper) GetAllStructAttributeExport(ctx context.Context) (list []*types.StructAttributeRecord) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructAttributeKey))
	iterator := storetypes.KVStorePrefixIterator(store, []byte{})
	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		list = append(list, &types.StructAttributeRecord{
			AttributeId: string(iterator.Key()),
			Value:       binary.BigEndian.Uint64(iterator.Value()),
		})
	}
	return
}