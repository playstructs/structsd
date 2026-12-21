package keeper

import (
	"encoding/binary"

	"github.com/cosmos/cosmos-sdk/runtime"
	"cosmossdk.io/store/prefix"
	storetypes "cosmossdk.io/store/types"
    "strings"
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
    //sdkerrors "cosmossdk.io/errors"
	"structs/x/structs/types"
	"strconv"

	"bytes"
	"slices"


)

// GetStructCount get the total number of struct
func (k Keeper) GetStructCount(ctx context.Context) uint64 {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte{})
	byteKey := types.KeyPrefix(types.StructCountKey)
	bz := store.Get(byteKey)

	// Count doesn't exist: no element
	if bz == nil || binary.BigEndian.Uint64(bz) == 0  {
		return types.KeeperStartValue
	}

	// Parse bytes
	return binary.BigEndian.Uint64(bz)
}

// SetStructCount set the total number of struct
func (k Keeper) SetStructCount(ctx context.Context, count uint64) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte{})
	byteKey := types.KeyPrefix(types.StructCountKey)
	bz := make([]byte, 8)
	binary.BigEndian.PutUint64(bz, count)
	store.Set(byteKey, bz)
}

/*
  string id         = 1;
  uint64 index      = 2;
  uint64 type       = 3;

  // Who is it
  string creator  = 4;
  string owner    = 5;

  // Where it is
  string  locationId      = 6;
  ambit   operatingAmbit  = 7;
  uint64  slot            = 8;
  */


// SetStruct set a specific struct in the store
func (k Keeper) SetStruct(ctx context.Context, structure types.Struct) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructKey))
	b := k.cdc.MustMarshal(&structure)
	store.Set([]byte(structure.Id), b)

	ctxSDK := sdk.UnwrapSDKContext(ctx)
    _ = ctxSDK.EventManager().EmitTypedEvent(&types.EventStruct{Structure: &structure})
}

// GetStruct returns a struct from its id
func (k Keeper) GetStruct(ctx context.Context, structId string) (val types.Struct, found bool) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructKey))
	b := store.Get([]byte(structId))
	if b == nil {
		return val, false
	}
	k.cdc.MustUnmarshal(b, &val)

	return val, true
}

// RemoveStruct removes a struct from the store
func (k Keeper) RemoveStruct(ctx context.Context, structId string) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructKey))
	store.Delete([]byte(structId))

	ctxSDK := sdk.UnwrapSDKContext(ctx)
    _ = ctxSDK.EventManager().EmitTypedEvent(&types.EventDelete{ ObjectId: structId })
}

// GetAllStruct returns all struct
func (k Keeper) GetAllStruct(ctx context.Context) (list []types.Struct) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructKey))
	iterator := storetypes.KVStorePrefixIterator(store, []byte{})

	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		var val types.Struct
		k.cdc.MustUnmarshal(iterator.Value(), &val)
		list = append(list, val)
	}

	return
}

func StructDestructionQueueReadKeyPrefix(blockHeight int64) []byte {
	return []byte(types.StructDestroyedQueueKey + strconv.FormatInt(blockHeight, 10) + "/")
}

func StructDestructionQueueAddKeyPrefix(blockHeight int64) []byte {
    sweepHeight := blockHeight + types.StructSweepDelay
	return []byte(types.StructDestroyedQueueKey + strconv.FormatInt(sweepHeight, 10) + "/")
}


func (k Keeper) AppendStructDestructionQueue(ctx context.Context, structId string) {
    k.logger.Info("Struct Sweep Queue Add", "structId", structId)

    unwrapCtx := sdk.UnwrapSDKContext(ctx)
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), StructDestructionQueueAddKeyPrefix(unwrapCtx.BlockHeight()))

	store.Set([]byte(structId), []byte{})
}


func (k Keeper) StructSweepDestroyed(ctx context.Context) {
    unwrapCtx := sdk.UnwrapSDKContext(ctx)
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), StructDestructionQueueReadKeyPrefix(unwrapCtx.BlockHeight()))
	iterator := storetypes.KVStorePrefixIterator(store, []byte{})

    var keysToDelete [][]byte
	for ; iterator.Valid(); iterator.Next() {
	    keysToDelete = append(keysToDelete, append([]byte{}, iterator.Key()...))
	}
	iterator.Close()

    slices.SortFunc(keysToDelete, bytes.Compare)

    for _, key := range keysToDelete {
        k.logger.Info("Struct Sweep", "structId", key)
        structId := string(key)

        statusAttributeId := GetStructAttributeIDByObjectId(types.StructAttributeType_status, structId)

        // Backstop. Anything reaching the sweep was taken offline when it was
        // destroyed, and nothing may bring a destroyed struct back online, so this
        // branch is unreachable by design.
        //
        // It exists because the sweep is the point of no return: the struct is
        // deleted here, and every contribution a still-online struct is making —
        // the owner's load, the planet's shield, its defensive cannon or
        // interceptor count — would outlive the object with nothing left to
        // reverse it. Undo them first and log loudly, because reaching this branch
        // means a path back to online was found and the log is the only way anyone
        // will know.
        if types.StructState(k.GetStructAttribute(ctx, statusAttributeId))&types.StructStateOnline != 0 {
            k.logger.Error("Destroyed struct reached the sweep still online, reversing its contributions",
                "structId", structId,
                "blockHeight", unwrapCtx.BlockHeight(),
            )

            // GoOffline can touch stores and emit events outside CurrentContext.
            // Keep the whole reversal isolated until accounting succeeds.
            cached, commit := unwrapCtx.CacheContext()
            cc := k.NewCurrentContext(cached)
            structure := cc.GetStruct(structId)
            if !structure.LoadStruct() {
                k.logger.Error("Cannot settle missing online struct", "structId", structId)
                continue
            }
            if _, ok := cc.GetStructType(structure.GetTypeId()); !ok {
                k.logger.Error("Cannot settle unknown struct type", "structId", structId)
                continue
            }
            if types.ProductionKind(structure.GetStructType()) != 0 {
                structure.stopProduction(true)
            } else {
                structure.GoOffline()
            }
            // A clamped subtraction must never consume another job's draw.
            settlementErr := cc.productionErr
            if settlementErr == nil && cc.clock() != nil {
                var load uint64
                load, settlementErr = structure.GetOwner().productionLoad()
                if settlementErr == nil && load < types.PlayerPassiveDraw {
                    settlementErr = types.ErrProductionAccountingInconsistent
                }
            }
            if settlementErr != nil {
                // One delayed retry. Persistent failures retain their original
                // evidence for reconciliation without a perpetual block loop.
                retry := len(store.Get(key)) == 0
                if retry {
                    later := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), StructDestructionQueueAddKeyPrefix(unwrapCtx.BlockHeight()))
                    later.Set(key, []byte{1})
                    store.Delete(key)
                }
                k.logger.Error("Struct sweep deferred", "structId", structId, "retryScheduled", retry, "error", settlementErr)
                continue
            }
            cc.CommitAll()
            commit()
        }

        // Attributes
        // "health":               StructAttributeType_health,
        k.ClearStructAttribute(ctx, GetStructAttributeIDByObjectId(types.StructAttributeType_health, structId ))
        // "status":               StructAttributeType_status,
        k.ClearStructAttribute(ctx, statusAttributeId)

        structure, structFound := k.GetStruct(ctx, structId)
        if structFound {
            // Location Back-Reference
            switch structure.LocationType {
                case types.ObjectType_planet:
                    planet, planetFound := k.GetPlanet(ctx, structure.LocationId)
                    if planetFound && planetSlotMatches(planet, structure) {
                        switch structure.OperatingAmbit {
                            case types.Ambit_water:
                                planet.Water[structure.Slot] = ""
                            case types.Ambit_land:
                                planet.Land[structure.Slot]  = ""
                            case types.Ambit_air:
                                planet.Air[structure.Slot]   = ""
                            case types.Ambit_space:
                                planet.Space[structure.Slot] = ""
                        }
                        k.SetPlanet(ctx, planet)
                    }
                case types.ObjectType_fleet:
                    fleet, fleetFound := k.GetFleet(ctx, structure.LocationId)
                    if fleetFound && fleetSlotMatches(fleet, structure) {
                        if structure.Type == types.CommandStructTypeId {
                            fleet.CommandStruct = ""
                        } else {
                            switch structure.OperatingAmbit {
                                case types.Ambit_water:
                                    fleet.Water[structure.Slot] = ""
                                case types.Ambit_land:
                                    fleet.Land[structure.Slot]  = ""
                                case types.Ambit_air:
                                    fleet.Air[structure.Slot]   = ""
                                case types.Ambit_space:
                                    fleet.Space[structure.Slot] = ""
                            }
                        }
                        k.SetFleet(ctx, fleet)
                    }
            }
        }

        // Object
        k.RemoveStruct(ctx, structId)

        store.Delete(key)
	}
}

func (k Keeper) GetStructDestructionQueueExport(ctx context.Context) (list []*types.StructDestructionQueueRecord) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), types.KeyPrefix(types.StructDestroyedQueueKey))
	iterator := storetypes.KVStorePrefixIterator(store, []byte{})
	defer iterator.Close()

	for ; iterator.Valid(); iterator.Next() {
		// key format: "{sweepHeight}/{structId}"
		key := string(iterator.Key())
		parts := strings.SplitN(key, "/", 2)
		if len(parts) != 2 {
			continue
		}
		sweepHeight, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			continue
		}
		list = append(list, &types.StructDestructionQueueRecord{
			SweepHeight: sweepHeight,
			StructId:    parts[1],
		})
	}
	return
}

func (k Keeper) SetStructDestructionQueueAtHeight(ctx context.Context, sweepHeight int64, structId string) {
	store := prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)),
		StructDestructionQueueReadKeyPrefix(sweepHeight),
	)
	store.Set([]byte(structId), []byte{})
}