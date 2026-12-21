package keeper

import (
	"encoding/binary"
	"fmt"
	"strings"

	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

func (k Keeper) defenseAttributes(ctx sdk.Context) prefix.Store {
	id := GetStructAttributeIDByObjectId(types.StructAttributeType_protectedStructIndex, "")
	return prefix.NewStore(runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx)), []byte(types.StructAttributeKey+id))
}

// Only the defender owns a live assignment. A swept target can have an
// arbitrarily long list of incoming defenses, so those paired records stay
// until each defender clears its assignment, changes target or leaves play.
// This read-only check deliberately accepts an absent target.
func (k Keeper) checkDefenseState(ctx sdk.Context, structures map[string]types.Struct) error {
	store := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	protecting := make(map[string]string)
	attrs := k.defenseAttributes(ctx).Iterator(nil, nil)
	defer attrs.Close()
	for ; attrs.Valid(); attrs.Next() {
		defender := string(attrs.Key())
		if len(attrs.Value()) != 8 {
			return fmt.Errorf("invalid defense attribute of %s", defender)
		}
		index := binary.BigEndian.Uint64(attrs.Value())
		if index == 0 {
			continue
		}
		if _, ok := structures[defender]; !ok {
			return fmt.Errorf("missing defender %s", defender)
		}
		target := GetObjectID(types.ObjectType_struct, index)
		if s, ok := structures[target]; ok && s.Index != index {
			return fmt.Errorf("defender %s protects misindexed target %s", defender, target)
		}
		protecting[defender] = target
	}

	links := prefix.NewStore(store, []byte(types.StructDefenderKey)).Iterator(nil, nil)
	defer links.Close()
	for ; links.Valid(); links.Next() {
		target, defender, ok := strings.Cut(string(links.Key()), "/")
		var row types.StructDefender
		if !ok || target == "" || defender == "" || k.cdc.Unmarshal(links.Value(), &row) != nil ||
			row.ProtectedStructId != target || row.DefendingStructId != defender {
			return fmt.Errorf("invalid defense assignment %q", links.Key())
		}
		if protecting[defender] != target {
			return fmt.Errorf("defense assignment %s/%s disagrees with reverse index", target, defender)
		}
		delete(protecting, defender)
	}
	if len(protecting) != 0 {
		return fmt.Errorf("%d defense attributes lack a matching assignment", len(protecting))
	}
	return nil
}
