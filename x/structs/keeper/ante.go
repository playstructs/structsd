package keeper

import (
	"context"
	"encoding/binary"

	"structs/x/structs/types"
)

const (
	anteThrottlePrefix = "ante/throttle/"
	anteMsgCountPrefix = "ante/msgcount/"
)

// HasTransientStore reports whether the keeper was initialized with a
// transient store. NewKeeper panics if the transient store is nil, so this
// should always return true in production.
func (k Keeper) HasTransientStore() bool {
	return k.transientStoreService != nil
}

/* IsPlayerPrimaryAddress reports whether an address is the player's primary one.
 *
 * The ante uses this for one thing: deciding whether a recovery message spends
 * the shared per-player message quota. The primary address is the recovery
 * identity, and it is not the address a griefing delegate holds, so exempting it
 * is what keeps a bad key from blocking its own eviction. See
 * ante.RecoveryMessages.
 *
 * Read-only, and only reached for a message in that set.
 */
func (k Keeper) IsPlayerPrimaryAddress(ctx context.Context, playerId string, address string) bool {
	if playerId == "" || address == "" {
		return false
	}

	player, found := k.GetPlayer(ctx, playerId)
	if !found {
		return false
	}

	return player.PrimaryAddress == address
}

// IncrementPlayerMsgCount atomically reads, adds delta, and writes the
// per-player message count in the transient store. Returns the new total.
func (k Keeper) IncrementPlayerMsgCount(ctx context.Context, playerId string, delta uint64) uint64 {
	// Defensive: unreachable since NewKeeper panics if transientStoreService is nil
	if k.transientStoreService == nil {
		return 0
	}
	tStore := k.transientStoreService.OpenTransientStore(ctx)
	key := []byte(anteMsgCountPrefix + playerId)

	var current uint64
	bz, err := tStore.Get(key)
	if err == nil && bz != nil {
		current = binary.BigEndian.Uint64(bz)
	}

	newCount := current + delta
	out := make([]byte, 8)
	binary.BigEndian.PutUint64(out, newCount)
	tStore.Set(key, out)

	return newCount
}

// GetPlayerMsgCount reads the current per-player message count from the
// transient store without modifying it.
func (k Keeper) GetPlayerMsgCount(ctx context.Context, playerId string) uint64 {
	// Defensive: unreachable since NewKeeper panics if transientStoreService is nil
	if k.transientStoreService == nil {
		return 0
	}
	tStore := k.transientStoreService.OpenTransientStore(ctx)
	key := []byte(anteMsgCountPrefix + playerId)

	bz, err := tStore.Get(key)
	if err != nil || bz == nil {
		return 0
	}
	return binary.BigEndian.Uint64(bz)
}

// HasThrottleKey checks whether a throttle key exists in the transient store.
func (k Keeper) HasThrottleKey(ctx context.Context, throttleKey string) bool {
	// Defensive: unreachable since NewKeeper panics if transientStoreService is nil
	if k.transientStoreService == nil {
		return false
	}
	tStore := k.transientStoreService.OpenTransientStore(ctx)
	has, err := tStore.Has([]byte(anteThrottlePrefix + throttleKey))
	return err == nil && has
}

// SetThrottleKey writes a throttle key to the transient store. The value is
// a single byte (presence marker). Auto-clears at block boundary.
//
// The caller must have established that the signer is authorized to act on the
// object the key names — see ThrottleTargetAuthorized. An ante write survives a
// failed message, so an unauthorized reservation is not undone by the handler
// rejecting it.
func (k Keeper) SetThrottleKey(ctx context.Context, throttleKey string) {
	// Defensive: unreachable since NewKeeper panics if transientStoreService is nil
	if k.transientStoreService == nil {
		return
	}
	tStore := k.transientStoreService.OpenTransientStore(ctx)
	tStore.Set([]byte(anteThrottlePrefix+throttleKey), []byte{0x01})
}

// ThrottleTargetAuthorized reports whether creator may act on targetId under
// perm, using the same owner PermissionCheck as the handler.
//
// This context is read-only and never committed. A false result skips the
// reservation rather than rejecting because ante sees pre-transaction state,
// while a later message may rely on an earlier message in the same transaction.
func (k Keeper) ThrottleTargetAuthorized(ctx context.Context, creator string, kind types.ObjectType, targetId string, perm types.Permission) bool {
	if creator == "" || targetId == "" {
		return false
	}

	cc := k.NewCurrentContext(ctx)

	signer, err := cc.GetSigningPlayer(creator)
	if err != nil {
		return false
	}

	var owner *PlayerCache

	switch kind {
	case types.ObjectType_player:
		// A nonexistent player owns nothing, so PermissionCheck refuses it.
		owner = cc.GetPlayer(targetId)

	case types.ObjectType_struct:
		structure := cc.GetStruct(targetId)
		if !structure.LoadStruct() {
			return false
		}
		if structure.IsDestroyed() {
			return false
		}
		switch perm {
		case types.PermPlay | types.PermTokenTransfer:
			return structure.CanSellBy(signer) == nil
		case types.PermHashBuild:
			if structure.IsBuilt() {
				return false
			}
		case types.PermHashMine, types.PermHashRefine:
			t, ok := cc.GetStructType(structure.GetTypeId())
			if !ok || !structure.IsBuilt() || !types.ValidProductionType(t.StructType) ||
				(perm == types.PermHashMine) != t.StructType.HasOreMiningSystem() {
				return false
			}
		}
		owner = structure.GetOwner()

	case types.ObjectType_fleet:
		// The malformed-id path returns a zero FleetCache with a nil CC, so
		// GetOwner would panic on it. The id here is caller-supplied.
		fleet, fleetErr := cc.GetFleetById(targetId)
		if fleetErr != nil {
			return false
		}
		owner = fleet.GetOwner()

	case types.ObjectType_address:
		// Signer-scoped keys may target only the signing address itself.
		if targetId != creator {
			return false
		}
		owner = signer

	default:
		return false
	}

	if owner == nil {
		return false
	}

	return cc.PermissionCheck(owner, signer, perm) == nil
}
