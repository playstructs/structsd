package keeper

import (
	"slices"

	"structs/x/structs/types"
)

// CombatDefenderIDs returns candidates in registration key order. The caller
// still checks IsProtecting and readiness. A false result means the location
// was inconsistent and the attack must stop before any defender acts.
func (target *StructCache) CombatDefenderIDs() ([]string, bool) {
	cc := target.CC
	if ids, more := cc.defenseKeyPage(target.ID()); !more {
		return ids, true
	}

	// Registrations survive fleet movement and can grow with every past
	// visitor. For a long list look up each occupied slot at the battle.
	var candidates []string
	addSlots := func(groups ...[]string) {
		for _, slots := range groups {
			for _, id := range slots {
				if id != "" {
					candidates = append(candidates, id)
				}
			}
		}
	}
	addFleet := func(f types.Fleet) {
		if f.CommandStruct != "" {
			candidates = append(candidates, f.CommandStruct)
		}
		addSlots(f.Space, f.Air, f.Land, f.Water)
	}

	// IsProtecting allows another ship in the same fleet or a struct on
	// the planet below it. Ships in a different fleet cannot defend it.
	var planetID string
	switch target.GetLocationType() {
	case types.ObjectType_planet:
		planetID = target.GetLocationId()
	case types.ObjectType_fleet:
		f, err := cc.GetExistingFleet(target.GetLocationId())
		if err != nil {
			return nil, false
		}
		addFleet(f.Fleet)
		planetID = f.Fleet.LocationId
	}
	if planetID == "" {
		return nil, false
	}
	planet := cc.GetPlanet(planetID).GetPlanet()
	if planet.Id != planetID {
		return nil, false
	}
	addSlots(planet.Space, planet.Air, planet.Land, planet.Water)

	if target.GetLocationType() == types.ObjectType_planet {
		// The home fleet is outside the visitor queue.
		owner, err := cc.GetExistingPlayer(planet.Owner)
		if err != nil {
			return nil, false
		}
		if f, err := cc.GetExistingFleet(owner.GetFleetId()); err == nil && f.Fleet.LocationId == planetID {
			addFleet(f.Fleet)
		}
		// Legacy queues can be broken. Refuse a partial battle if the
		// chain cycles, leaves this planet or ends at the wrong fleet.
		seen := make(map[string]bool)
		var last string
		for id := planet.LocationListStart; id != ""; {
			if seen[id] || uint64(len(seen)) >= planet.LocationListCount {
				return nil, false
			}
			f, err := cc.GetExistingFleet(id)
			if err != nil || f.Fleet.LocationId != planetID || f.Fleet.LocationListForward != last {
				return nil, false
			}
			addFleet(f.Fleet)
			seen[id] = true
			last, id = id, f.Fleet.LocationListBackward
		}
		if last != planet.LocationListLast || uint64(len(seen)) != planet.LocationListCount {
			return nil, false
		}
	}

	// Fleet arrival order must not determine the first eligible blocker.
	slices.Sort(candidates)
	var ids []string
	for _, id := range slices.Compact(candidates) {
		if _, ok := cc.k.GetStructDefender(cc.ctx, target.ID(), id); ok {
			ids = append(ids, id)
		}
	}
	return ids, true
}
