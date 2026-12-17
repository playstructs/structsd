package keeper

import (
	"math"

	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/runtime"

	"structs/x/structs/types"
)

// FleetCache.LoadFleet can issue a starter ship. Market reads must never do so.
func (cc *CurrentContext) GetExistingFleet(id string) (*FleetCache, error) {
	f, err := cc.GetFleetById(id)
	if err != nil {
		return nil, err
	}
	if !f.FleetLoaded {
		f.Fleet, f.FleetLoaded = cc.k.GetFleet(cc.ctx, id)
	}
	if !f.FleetLoaded || f.Fleet.Id != id || f.ID() != id || f.Fleet.Owner != f.PlayerId {
		return nil, types.NewObjectNotFoundError("fleet", id)
	}
	return f, nil
}

func (cc *CurrentContext) tradeFleet(p *PlayerCache) (*FleetCache, error) {
	f, err := cc.GetExistingFleet(p.GetFleetId())
	if err != nil {
		return nil, err
	}
	if !p.IsOnline() || f.GetOwnerId() != p.ID() || !f.IsOnStation() ||
		f.GetLocationType() != types.ObjectType_planet || f.GetLocationId() != p.GetPlanetId() ||
		p.GetPlanetId() == "" {
		return nil, depotError("not_home_online")
	}
	home := p.GetPlanet()
	if !home.LoadPlanet() || home.GetPlanet().Id != p.GetPlanetId() || home.GetOwnerId() != p.ID() ||
		!home.IsActive() || home.GetLocationListStart() != "" || home.GetLocationListLast() != "" ||
		home.GetLocationListCount() != 0 {
		return nil, depotError("planet_unavailable")
	}
	return f, nil
}

func fleetSlotMatches(f types.Fleet, s types.Struct) bool {
	if s.Type == types.CommandStructTypeId {
		return f.CommandStruct == s.Id
	}
	var slots []string
	var n uint64
	switch s.OperatingAmbit {
	case types.Ambit_air:
		slots, n = f.Air, f.AirSlots
	case types.Ambit_land:
		slots, n = f.Land, f.LandSlots
	case types.Ambit_water:
		slots, n = f.Water, f.WaterSlots
	case types.Ambit_space:
		slots, n = f.Space, f.SpaceSlots
	}
	return s.Slot < n && s.Slot < uint64(len(slots)) && slots[s.Slot] == s.Id
}

func (cc *CurrentContext) delivery(p *PlayerCache, t uint64, ambit types.Ambit, slot uint64) (types.Struct, error) {
	var empty types.Struct
	f, err := cc.tradeFleet(p)
	if err != nil {
		return empty, err
	}
	st, ok := cc.GetStructType(t)
	if !ok || types.DepotWork(t) == 0 || st.StructType.Id != t || st.StructType.MaxHealth == 0 {
		return empty, depotError("unknown_ship")
	}
	if f.Fleet.CommandStruct == "" {
		return empty, depotError("command_required")
	}
	cmd := cc.GetStruct(f.Fleet.CommandStruct)
	if cmd.CheckStruct() != nil || cmd.IsDestroyed() || !cmd.IsBuilt() || !cmd.IsOnline() ||
		cmd.GetOwnerId() != p.ID() || cmd.GetTypeId() != types.CommandStructTypeId || cmd.GetLocationId() != f.ID() ||
		cmd.GetStruct().LocationType != types.ObjectType_fleet || cmd.GetStruct().Id != cmd.ID() {
		return empty, depotError("command_required")
	}
	n := p.GetBuiltQuantity(t)
	if n == math.MaxUint64 || st.StructType.BuildLimit != 0 && n >= st.StructType.BuildLimit ||
		!p.CanSupportLoadAddition(st.StructType.PassiveDraw) {
		return empty, depotError("ship_capacity")
	}
	s := types.CreateBaseStruct(t, p.GetPrimaryAddress(), p.ID(), types.ObjectType_fleet, ambit)
	if err = f.BuildInitiateReadiness(&s, st, ambit, slot); err != nil {
		return empty, err
	}
	s.LocationId = f.ID()
	s.Slot = slot
	s.Index = cc.k.GetStructCount(cc.ctx)
	s.Id = GetObjectID(types.ObjectType_struct, s.Index)
	if s.Index == 0 || s.Index == math.MaxUint64 || cc.GetStruct(s.Id).CheckStruct() == nil {
		return empty, depotError("invalid_next_struct")
	}
	return s, nil
}

func (cc *CurrentContext) shipIn(p *PlayerCache, s types.Struct) error {
	f, err := cc.GetExistingFleet(s.LocationId)
	if err != nil {
		return err
	}
	if err = f.SetSlot(s); err != nil {
		return err
	}
	cc.k.SetStructCount(cc.ctx, s.Index+1)
	h := cc.GetStruct(s.Id)
	h.Structure, h.StructureLoaded, h.Changed = s, true, true
	cc.SetStructAttribute(h.HealthAttributeId, h.GetStructType().MaxHealth)
	cc.SetStructAttribute(h.StatusAttributeId, uint64(types.StructStateMaterialized|types.StructStateBuilt|types.StructStateShippedIn))
	p.BuildQuantityIncrement(s.Type)
	h.GoOnline()
	return cc.productionErr
}

func (cc *CurrentContext) saleHull(id string) (*StructCache, error) {
	h := cc.GetStruct(id)
	if h.CheckStruct() != nil || h.Structure.Id != id || h.Structure.Index == 0 ||
		GetObjectID(types.ObjectType_struct, h.Structure.Index) != id || h.IsDestroyed() ||
		h.Structure.LocationType != types.ObjectType_fleet || types.DepotWork(h.Structure.Type) == 0 {
		return nil, depotError("invalid_ship")
	}
	return h, nil
}

func (h *StructCache) saleReady(p *PlayerCache) error {
	s := h.Structure
	if s.Owner != p.ID() {
		return depotError("not_ship_owner")
	}
	f, err := h.CC.tradeFleet(p)
	if err != nil {
		return err
	}
	flags := h.GetStatus()
	const required = types.StructStateMaterialized | types.StructStateBuilt | types.StructStateOnline
	if flags&^(types.StructStateHidden|types.StructStateShippedIn) != required || s.LocationId != f.ID() ||
		!fleetSlotMatches(f.Fleet, s) {
		return depotError("ineligible_hull")
	}
	t, ok := h.CC.GetStructType(s.Type)
	if !ok || t.StructType.Id != s.Type || t.StructType.Category != types.ObjectType_fleet ||
		types.Ambit_flag[s.OperatingAmbit]&t.StructType.PossibleAmbit == 0 || h.GetHealth() != t.StructType.MaxHealth ||
		p.GetBuiltQuantity(s.Type) == 0 || p.GetStructsLoad() < t.StructType.PassiveDraw {
		return depotError("damaged_or_unaccounted_ship")
	}
	return nil
}

// Cap both admission and cleanup. Read keys first, never mutate while iterating.
func (cc *CurrentContext) defenseKeys(id string) ([]string, error) {
	store := prefix.NewStore(runtime.KVStoreAdapter(cc.k.storeService.OpenKVStore(cc.ctx)), DefenderKeyPrefix(id))
	it := store.Iterator(nil, nil)
	defer it.Close()
	var ids []string
	for ; it.Valid(); it.Next() {
		if len(ids) == types.FleetDepotDefenseLimit {
			return nil, depotError("defense_limit")
		}
		ids = append(ids, string(it.Key()))
	}
	return ids, nil
}

func (h *StructCache) shipOut(p *PlayerCache, defenders []string) error {
	cc := h.CC
	s := h.Structure
	f, err := cc.GetExistingFleet(s.LocationId)
	if err != nil {
		return err
	}
	terminal := h.GetStatus()&types.StructStateShippedIn | types.StructStateShippedOut
	h.GoOffline()
	if cc.productionErr != nil {
		return cc.productionErr
	}
	p.BuildQuantityDecrement(s.Type)
	f.ClearSlot(s.OperatingAmbit, s.Slot)
	if target := cc.GetStructAttribute(h.ProtectedStructIndexAttributeId); target != 0 {
		cc.k.RemoveStructDefender(cc.ctx, GetObjectID(types.ObjectType_struct, target), s.Id)
	}
	for _, id := range defenders {
		if id == s.Id {
			continue
		}
		key := GetStructAttributeIDByObjectId(types.StructAttributeType_protectedStructIndex, id)
		if cc.GetStructAttribute(key) != s.Index {
			store := prefix.NewStore(runtime.KVStoreAdapter(cc.k.storeService.OpenKVStore(cc.ctx)), DefenderKeyPrefix(s.Id))
			store.Delete([]byte(id))
			continue
		}
		cc.k.RemoveStructDefender(cc.ctx, s.Id, id)
		cc.ClearStructAttribute(key)
	}
	for _, key := range []string{h.ProtectedStructIndexAttributeId, h.HealthAttributeId, h.BlockStartBuildAttributeId, GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreMine, s.Id), GetStructAttributeIDByObjectId(types.StructAttributeType_blockStartOreRefine, s.Id), h.StatusAttributeId} {
		cc.ClearStructAttribute(key)
	}
	cc.structAttributes[h.StatusAttributeId].terminal = uint64(terminal)
	h.shippedOut = true
	h.Changed = true
	return nil
}

func (h *StructCache) commitShipment() {
	if h.Changed {
		store := prefix.NewStore(runtime.KVStoreAdapter(h.CC.k.storeService.OpenKVStore(h.CC.ctx)), types.KeyPrefix(types.StructKey))
		store.Delete([]byte(h.ID()))
		h.Changed = false
	}
}

func (h *StructCache) CanSellBy(p *PlayerCache) error {
	if h.GetOwnerId() != p.ID() || types.DepotWork(h.GetTypeId()) == 0 || h.Structure.LocationType != types.ObjectType_fleet {
		return depotError("not_ship_owner")
	}
	return h.CC.PermissionCheck(p, p, types.PermPlay|types.PermTokenTransfer)
}
