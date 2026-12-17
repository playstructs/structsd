package keeper

import (
	"strings"
	"structs/x/structs/types"
)

type AllocationCache struct {
    CC              *CurrentContext
    AllocationId    string
	Allocation      types.Allocation
	Loaded          bool
	Changed         bool
	Deleted         bool

	PowerAttributeId            string
	SourceCapacityAttributeId   string
	SourceLoadAttributeId       string

}



func (cache *AllocationCache) Commit() {
    if cache.Changed {

    	cache.CC.k.logger.Info("Updating Allocation From Cache", "allocationId", cache.ID())

    	if cache.Deleted {
    	    cache.CC.k.RemoveAllocation(cache.CC.ctx, cache.ID())
    	} else {
    		cache.CC.k.SetAllocationOnly(cache.CC.ctx, cache.Allocation)
    	}

        cache.Changed = false

    }

}

func (cache *AllocationCache) IsChanged() bool {
	return cache.Changed
}

func (cache *AllocationCache) ID() string {
	return cache.AllocationId
}

func (cache *AllocationCache) GetAllocationId() string {
	return cache.AllocationId
}

func (cache *AllocationCache) LoadAllocation() bool {
	allocation, allocationFound := cache.CC.k.GetAllocation(cache.CC.ctx, cache.AllocationId)

	if allocationFound {
		cache.Allocation = allocation
		cache.Loaded = true
	}

	return allocationFound
}

func (cache *AllocationCache) GetAllocation() types.Allocation {
	if !cache.Loaded {
		cache.LoadAllocation()
	}
	return cache.Allocation
}

func (cache *AllocationCache) GetOwnerId() string {
	return cache.GetAllocation().Controller
}

func (cache *AllocationCache) GetOwner() *PlayerCache {
	// This legacy accessor represents a personal owner only. A guild
	// controller must not allocate a phantom player under the guild's id.
	owner, err := cache.CC.GetExistingAssetOwner(cache.GetOwnerId())
	if err != nil {
		return nil
	}
	player, _ := owner.(*PlayerCache)
	return player
}

func (cache *AllocationCache) GetSourceId() string {
    return cache.GetAllocation().SourceObjectId
}

func (cache *AllocationCache) GetSource() PermissionedObject {
	// Legacy generator allocations may still need teardown. Structs are
	// otherwise retired as direct permission targets.
	if types.IsCanonicalObjectID(cache.GetSourceId(), types.ObjectType_struct) {
		return cache.CC.GetStruct(cache.GetSourceId())
	}
	return cache.CC.GetPermissionedObject(cache.GetSourceId())
}

func (cache *AllocationCache) GetDestination() *SubstationCache {
	return cache.CC.GetSubstation(cache.GetAllocation().DestinationId)
}

func (cache *AllocationCache) IsAutomated() bool {
    return cache.GetAllocation().Type == types.AllocationType_automated
}

func (cache *AllocationCache) IsDynamic() bool {
    return cache.GetAllocation().Type == types.AllocationType_dynamic
}

func (cache *AllocationCache) IsProviderAgreement() bool {
    return cache.GetAllocation().Type == types.AllocationType_providerAgreement
}

func (cache *AllocationCache) IsStatic() bool {
    return cache.GetAllocation().Type == types.AllocationType_static
}

func (cache *AllocationCache) GetPower() (uint64) {
    return cache.CC.GetGridAttribute(cache.PowerAttributeId)
}

func (cache *AllocationCache) GetObjectCapacity(objectId string) (uint64) {
    return cache.CC.GetEffectiveGridCapacity(objectId)
}

func (cache *AllocationCache) GetObjectLoad(objectId string) (uint64) {
    objectLoadAttributeId := GetGridAttributeIDByObjectId(types.GridAttributeType_load, objectId)
    return cache.CC.GetGridAttribute(objectLoadAttributeId)
}

func (cache *AllocationCache) SetController(playerId string) () {
    if !cache.Loaded {
        cache.LoadAllocation()
    }
    cache.Allocation.Controller = playerId
    cache.Changed = true
}

func (cache *AllocationCache) SetAllocationSourceObjectId(sourceObjectId string) (bool) {
    if ! cache.Loaded {
        if ! cache.LoadAllocation() {
            return false
        }
    }

    cache.Allocation.SourceObjectId = sourceObjectId
    cache.Changed = true
    return true
}

func (cache *AllocationCache) SetAllocationDestinationId(destinationId string) (bool) {
    if ! cache.Loaded {
        if ! cache.LoadAllocation() {
            return false
        }
    }

    cache.Allocation.DestinationId = destinationId
    cache.Changed = true
    return true
}

func (cache *AllocationCache) SetAllocationController(playerId string) (bool) {
    if ! cache.Loaded {
        if ! cache.LoadAllocation() {
            return false
        }
    }

    cache.Allocation.Controller = playerId
    cache.Changed = true
    return true
}


func (cache *AllocationCache) validateSource(sourceObjectId string) error {
    if strings.HasPrefix(sourceObjectId, "3-") && !cache.CC.reactorSourceEligible(sourceObjectId) {
        return types.NewAllocationError(sourceObjectId, "unsupported_supply")
    }
    if cache.IsAutomated() {
        _, found := cache.CC.k.GetAutoResizeAllocationBySource(cache.CC.ctx, sourceObjectId)
        if found || cache.GetObjectLoad(sourceObjectId) > 0 {
            return types.NewAllocationError(sourceObjectId, "automated_conflict")
        }
    }
    if cache.IsAutomated() && (strings.HasPrefix(sourceObjectId, "0-") || strings.HasPrefix(sourceObjectId, "1-")) {
        if cache.CC.getUsableOwnerCapacity(sourceObjectId) < cache.GetObjectCapacity(sourceObjectId) {
            return types.NewAllocationError(sourceObjectId, "unsupported_supply")
        }
    }
    return nil
}

// setValidatedSource performs no reads that can reject the creation. Keep the
// public setter's validation and the constructor's preflight on the same rule.
func (cache *AllocationCache) setValidatedSource(sourceObjectId string) {
    if cache.IsAutomated() {
        cache.CC.k.SetAutoResizeAllocationSource(cache.CC.ctx, cache.ID(), sourceObjectId)
    }
    cache.SetAllocationSourceObjectId(sourceObjectId)
    cache.CC.k.SetAllocationSourceIndex(cache.CC.ctx, sourceObjectId, cache.ID())
}

func (cache *AllocationCache) SetSource(sourceObjectId string) (error) {
    if err := cache.validateSource(sourceObjectId); err != nil {
        return err
    }
    cache.setValidatedSource(sourceObjectId)
    return nil
}

func (cache *AllocationCache) SetAutomatedPower() (uint64, error) {
    if !cache.IsAutomated() {
        return 0, types.NewAllocationError(cache.ID(), "incorrect_type")
    }

    newPower := cache.GetObjectCapacity(cache.GetAllocation().SourceObjectId)
    return cache.SetPower(newPower)
}

func (cache *AllocationCache) SetDynamicPower(newPower uint64) (uint64, error) {
    if !cache.IsDynamic() {
        return 0, types.NewAllocationError(cache.ID(), "incorrect_type")
    }

    if (newPower == 0) {
        return 0, types.NewAllocationError(cache.GetAllocation().SourceObjectId, "new_power_zero")
    }

    currentPower := cache.GetPower()
    if newPower > currentPower && strings.HasPrefix(cache.GetSourceId(), "3-") && !cache.CC.reactorSourceEligible(cache.GetSourceId()) {
        return 0, types.NewAllocationError(cache.GetSourceId(), "unsupported_supply")
    }
    sourceLoad := cache.CC.GetGridAttribute(cache.SourceLoadAttributeId)
    sourceCapacity := cache.GetObjectCapacity(cache.GetSourceId())

    // Reductions remain possible during repair. Only an increase must fit
    // the owner's currently usable primary supply rather than stale totals.
    if newPower > currentPower && (strings.HasPrefix(cache.GetSourceId(), "0-") || strings.HasPrefix(cache.GetSourceId(), "1-")) {
        sourceCapacity = cache.CC.getUsableOwnerCapacity(cache.GetSourceId())
    }

    // Release this allocation's current power before checking: the capacity it
    // already holds belongs to it (create-vs-update asymmetry).
    effectiveLoad := sourceLoad
    if sourceLoad >= currentPower {
        effectiveLoad = sourceLoad - currentPower
    }

    if effectiveLoad >= sourceCapacity {
        return 0, types.NewAllocationError(cache.GetAllocation().SourceObjectId, "capacity_exceeded").WithCapacity(0, newPower)
    }
    availableCapacity := sourceCapacity - effectiveLoad
    if availableCapacity < newPower {
        return 0, types.NewAllocationError(cache.GetAllocation().SourceObjectId, "capacity_exceeded").WithCapacity(availableCapacity, newPower)
    }

    return cache.SetPower(newPower)
}

func (cache *AllocationCache) validateInitialPower(newPower uint64) error {
    if cache.IsAutomated() {
        return types.NewAllocationError(cache.ID(), "incorrect_type")
    }

    if (newPower == 0) {
        return types.NewAllocationError(cache.GetAllocation().SourceObjectId, "new_power_zero")
    }

    sourceLoad := cache.CC.GetGridAttribute(cache.SourceLoadAttributeId)
    sourceCapacity := cache.GetObjectCapacity(cache.GetSourceId())
    if strings.HasPrefix(cache.GetSourceId(), "0-") || strings.HasPrefix(cache.GetSourceId(), "1-") {
        sourceCapacity = cache.CC.getUsableOwnerCapacity(cache.GetSourceId())
    }
    if sourceLoad >= sourceCapacity {
        return types.NewAllocationError(cache.GetAllocation().SourceObjectId, "capacity_exceeded").WithCapacity(0, newPower)
    }
    availableCapacity := sourceCapacity - sourceLoad
    if (availableCapacity < newPower) {
        return types.NewAllocationError(cache.GetAllocation().SourceObjectId, "capacity_exceeded").WithCapacity(availableCapacity, newPower)
    }

    return nil
}


func (cache *AllocationCache) SetInitialPower(newPower uint64) (uint64, error) {
    if err := cache.validateInitialPower(newPower); err != nil {
        return 0, err
    }
    return cache.SetPower(newPower)
}

func (cache *AllocationCache) SetPower(newPower uint64) (uint64, error) {
    // A destroyed allocation contributes nothing, and its power attribute still
    // holds the value it had when it was torn down, so a delta computed from it
    // would move the source and destination by an amount Destroy already
    // removed. Callers reaching here with a deleted cache are holding a stale
    // pointer; GetAllocation no longer hands one out.
    if cache.Deleted {
        return 0, types.NewAllocationError(cache.ID(), "unknown_allocation")
    }

    previousPower := cache.GetPower()
    destinationId := cache.GetAllocation().DestinationId

    if previousPower != newPower {
        if destinationId != "" {
            destinationCapacityAttributeId := GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, destinationId)
            cache.CC.SetGridAttributeDelta(destinationCapacityAttributeId, previousPower, newPower)

            // Update Connection Capacity
            cache.CC.UpdateSubstationConnectionCapacity(destinationId)

            if (previousPower > newPower) {
                // Add Destination to the Grid Queue
                cache.CC.k.AppendGridCascadeQueue(cache.CC.ctx, destinationId)
            }
        }
        cache.CC.SetGridAttributeDelta(cache.PowerAttributeId, previousPower, newPower)
        cache.CC.SetGridAttributeDelta(cache.SourceLoadAttributeId, previousPower, newPower)
        // Outgoing reservations reduce the source station's player shares.
        // Recompute after the load delta, through this same grid cache.
        cache.CC.UpdateSubstationConnectionCapacity(cache.GetSourceId())
    }

    return newPower, nil
}


func (cache *AllocationCache) SetDestination(objectId string) (error) {

    previousDestinationId := cache.GetAllocation().DestinationId

    if (previousDestinationId != objectId) {

        // Refuse before removing the old index or changing cached capacity.
        // A cache-level caller may continue and commit after an error; only a
        // valid move (or an explicit empty-destination disconnect) may cut supply.
        if objectId != "" && cache.CC.GetSubstation(objectId).CheckAcceptingConnections() != nil {
            return types.NewAllocationError(cache.ID(), "unacceptable_destination")
        }

        cache.CC.k.RemoveAllocationDestinationIndex(cache.CC.ctx, previousDestinationId, cache.ID())

        // Deal with the previous Destination first
        if (previousDestinationId != "") {
            // Decrease the Capacity of the old Destination
            previousDestinationCapacityAttributeId := GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, previousDestinationId)
            cache.CC.SetGridAttributeDecrement(previousDestinationCapacityAttributeId, cache.GetPower())

            // Deal with the player connection capacity
            cache.CC.UpdateSubstationConnectionCapacity(previousDestinationId)

            // Add old Destination to the Grid Queue
            cache.CC.k.AppendGridCascadeQueue(cache.CC.ctx, previousDestinationId)

        }

        // Deal with the new Destination
        if (objectId != "") {

            if cache.GetPower() > 0 {
                // Increment the Capacity of the new Destination
                destinationCapacityAttributeId := GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, objectId)
                cache.CC.SetGridAttributeIncrement(destinationCapacityAttributeId, cache.GetPower())

                // Deal with the player connection capacity
                cache.CC.UpdateSubstationConnectionCapacity(objectId)
            }

            // Update the Destination Allocation Index
            cache.CC.k.SetAllocationDestinationIndex(cache.CC.ctx, objectId, cache.ID())
        }

        cache.SetAllocationDestinationId(objectId)
    }

    return nil
}

func (cache *AllocationCache) Destroy() (error) {

    // Destroying twice is a no-op, not a second teardown. The record survives in
    // the store until CommitAll, so LoadAllocation below would succeed on a
    // second pass, and the power attribute is never zeroed - so the grid deltas
    // would come off again, taking the load of whatever allocations are still
    // sharing this source. Already gone is not a failure, so this returns nil
    // and lets the teardown paths that call it in a loop carry on.
    if cache.Deleted {
        return nil
    }

    if !cache.LoadAllocation() {
        return types.NewAllocationError(cache.ID(), "unknown_allocation")
    }

    // Settle any related Agreement before touching the grid, so a settlement that
    // cannot pay out leaves the allocation whole instead of half torn down.
    //
    // An agreement only ever exists against a providerAgreement allocation, and it
    // shares this allocation's index. An agreement already tearing down is the one
    // that called us, so settling it here would pay it out a second time.
    if cache.IsProviderAgreement() {
        agreement := cache.CC.GetAgreement(GetObjectID(types.ObjectType_agreement, cache.GetAllocation().Index))
        if !agreement.IsTearingDown() && agreement.LoadAgreement() {
            if err := agreement.PrematureCloseByAllocation(); err != nil {
                return err
            }
        }
    }

    power := cache.GetPower()

    // Decrease the Load of the Source
    cache.CC.SetGridAttributeDecrement(cache.SourceLoadAttributeId, power)

    // Update Connection Capacity
    cache.CC.UpdateSubstationConnectionCapacity(cache.GetAllocation().SourceObjectId)

    // Decrease the Capacity of the Destination
    if (cache.GetAllocation().DestinationId != ""){
        destinationCapacityId := GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, cache.GetAllocation().DestinationId)
        cache.CC.SetGridAttributeDecrement(destinationCapacityId, power)

        // Update Connection Capacity
        cache.CC.UpdateSubstationConnectionCapacity(cache.GetAllocation().DestinationId)


        // Add Destination to the Grid Queue
        cache.CC.k.AppendGridCascadeQueue(cache.CC.ctx, cache.GetAllocation().DestinationId)

        // Remove the destination index
        cache.CC.k.RemoveAllocationDestinationIndex(cache.CC.ctx, cache.GetAllocation().DestinationId, cache.ID())
    }

    // Clear the AutoResize hook on the source. The index is keyed by source
    // object id, not by allocation id: clearing it with cache.ID() deletes a key
    // that was never written, leaving the real entry naming a destroyed
    // allocation. SetSource then refuses every replacement on that source as an
    // automated_conflict, and the infusion capacity path treats the hook as live.
    if cache.IsAutomated() {
        cache.CC.k.ClearAutoResizeAllocationBySource(cache.CC.ctx, cache.GetAllocation().SourceObjectId)
    }

    cache.CC.k.RemoveAllocationSourceIndex(cache.CC.ctx, cache.GetAllocation().SourceObjectId, cache.ID())

    // The record and indices are gone at commit, so its power row must go too.
    // Use the shared grid cache: a previously loaded/changed power entry must
    // not recreate an orphan after allocation commits run earlier in CommitAll.
    cache.CC.ClearGridAttribute(cache.PowerAttributeId)

    cache.CC.ClearPermissionsForObject(cache.ID())

    cache.Changed = true
    cache.Deleted = true
    return nil
}

/* Permissions */
func (cache *AllocationCache) CanSourceDetailsBeUpdatedBy(activePlayer *PlayerCache) error {
    return cache.CC.PermissionCheck(cache.GetSource(), activePlayer, types.PermSourceAllocation)
}

func (cache *AllocationCache) CanBeUpdatedBy(activePlayer *PlayerCache) error {
    return cache.CC.PermissionCheck(cache, activePlayer, types.PermUpdate)
}


func (cache *AllocationCache) CanBeDeletedBy(activePlayer *PlayerCache) error {
    return cache.CC.PermissionCheck(cache, activePlayer, types.PermDelete)
}

func (cache *AllocationCache) CanBeTransferBy(activePlayer *PlayerCache) error {
    return cache.CC.PermissionCheck(cache, activePlayer, types.PermAdmin)
}

func (cache *AllocationCache) CanBeConnectedBy(activePlayer *PlayerCache) error {
    return cache.CC.PermissionCheck(cache, activePlayer, types.PermAllocationConnection)
}

func (cache *AllocationCache) CanBeDisconnectedBy(activePlayer *PlayerCache) error {
    err := cache.CC.PermissionCheck(cache, activePlayer, types.PermAllocationConnection)

    // success on first try
    if err == nil {
        return nil
    }

    return cache.CC.PermissionCheck(cache.GetDestination(), activePlayer, types.PermAllocationConnection)
}

func (cache *AllocationCache) CanAllocateAsSourceBy(activePlayer *PlayerCache) error {
    return types.NewAllocationError(cache.ID(), "unacceptable_source")
}
