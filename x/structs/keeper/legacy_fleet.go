package keeper

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

type fleetSlotGroup struct {
	ambit types.Ambit
	slots []string
}

func fleetSlotGroups(f *types.Fleet) [4]fleetSlotGroup {
	return [4]fleetSlotGroup{
		{types.Ambit_space, f.Space}, {types.Ambit_air, f.Air},
		{types.Ambit_land, f.Land}, {types.Ambit_water, f.Water},
	}
}

// Older fleets shared one backing array across all four ambits. Only consult
// the ship record for repeated IDs. Keep every entry if the recorded slot,
// fleet or owner is ambiguous, and leave Command Ships to their own field.
func clearDuplicateFleetSlots(cc *CurrentContext, f *types.Fleet) int {
	groups := fleetSlotGroups(f)
	counts := make(map[string]int)
	for _, group := range groups {
		for _, id := range group.slots {
			if id != "" {
				counts[id]++
			}
		}
	}
	cleared := 0
	for _, group := range groups {
		for index, id := range group.slots {
			if counts[id] < 2 || f.CommandStruct == id {
				continue
			}
			ship := cc.GetStruct(id).GetStruct()
			if ship.Id != id || ship.Index == 0 || GetObjectID(types.ObjectType_struct, ship.Index) != id ||
				ship.LocationType != types.ObjectType_fleet || ship.LocationId != f.Id || ship.Owner != f.Owner ||
				ship.Type == types.CommandStructTypeId || !fleetSlotMatches(*f, ship) {
				continue
			}
			if ship.OperatingAmbit != group.ambit || ship.Slot != uint64(index) {
				group.slots[index] = ""
				cleared++
			}
		}
	}
	return cleared
}

// MigrateLegacyFleetState repairs the native database in store order. A
// departing sole visitor once cleared the head but left its ID in the tail.
// Check actual fleet locations too, since an unlinked visitor is still there.
func (k Keeper) MigrateLegacyFleetState(ctx sdk.Context) {
	cc := k.NewCurrentContext(ctx)
	fleets := k.GetAllFleet(ctx)
	present := make(map[string][]*types.Fleet)
	slots, tails := 0, 0
	for i := range fleets {
		f := &fleets[i]
		if f.LocationId != "" {
			present[f.LocationId] = append(present[f.LocationId], f)
		}
		if n := clearDuplicateFleetSlots(cc, f); n != 0 {
			k.SetFleet(ctx, *f)
			slots += n
		}
	}
	for _, p := range k.GetAllPlanet(ctx) {
		if p.LocationListStart != "" || p.LocationListCount != 0 || p.LocationListLast == "" {
			continue
		}
		// Only the home fleet can share an empty queue's location.
		if here := present[p.Id]; len(here) != 0 {
			f := here[0]
			if len(here) != 1 || f.Owner != p.Owner || f.Status != types.FleetStatus_onStation ||
				f.LocationType != types.ObjectType_planet || f.LocationListForward != "" || f.LocationListBackward != "" {
				continue
			}
			owner, err := cc.GetExistingPlayer(p.Owner)
			if err != nil || owner.GetPlanetId() != p.Id || owner.GetFleetId() != f.Id {
				continue
			}
		}
		p.LocationListLast = ""
		k.setPlanet(ctx, p, p.Owner)
		tails++
	}
	k.Logger().Info("legacy fleet repairs complete", "duplicateSlots", slots, "staleTails", tails)
}

func (k Keeper) checkFleetState(ctx sdk.Context, structures map[string]types.Struct) error {
	players := k.GetAllPlayer(ctx)
	owners := make(map[string]*types.Player, len(players))
	for i := range players {
		owners[players[i].Id] = &players[i]
	}
	fleets := k.GetAllFleet(ctx)
	byID := make(map[string]*types.Fleet, len(fleets))
	visitors := make(map[string]*types.Fleet)
	for i := range fleets {
		f := &fleets[i]
		byID[f.Id] = f
		owner, ok := owners[f.Owner]
		if !ok || owner.FleetId != f.Id {
			return fmt.Errorf("fleet %s has inconsistent owner %s", f.Id, f.Owner)
		}
		// Before the first exploration both location IDs can be empty.
		if f.LocationId == owner.PlanetId {
			if f.Status != types.FleetStatus_onStation || f.LocationListForward != "" || f.LocationListBackward != "" {
				return fmt.Errorf("home fleet %s has visitor state", f.Id)
			}
		} else {
			if f.LocationId == "" || f.LocationType != types.ObjectType_planet || f.Status != types.FleetStatus_away {
				return fmt.Errorf("fleet %s has invalid visitor location %s", f.Id, f.LocationId)
			}
			visitors[f.Id] = f
		}
		if id := f.CommandStruct; id != "" {
			s, ok := structures[id]
			if !ok || s.LocationType != types.ObjectType_fleet || s.LocationId != f.Id || s.Owner != f.Owner ||
				s.Type != types.CommandStructTypeId {
				return fmt.Errorf("fleet %s has invalid Command Ship %s", f.Id, id)
			}
		}
		for _, group := range fleetSlotGroups(f) {
			for index, id := range group.slots {
				if id == "" {
					continue
				}
				s, ok := structures[id]
				if !ok || s.LocationType != types.ObjectType_fleet || s.LocationId != f.Id || s.Owner != f.Owner ||
					s.Type == types.CommandStructTypeId || s.OperatingAmbit != group.ambit || s.Slot != uint64(index) {
					return fmt.Errorf("fleet %s has invalid %s slot %d for %s", f.Id, group.ambit, index, id)
				}
			}
		}
	}
	for _, p := range players {
		if p.FleetId != "" {
			if f := byID[p.FleetId]; f == nil || f.Owner != p.Id {
				return fmt.Errorf("player %s has inconsistent fleet %s", p.Id, p.FleetId)
			}
		}
	}
	// Check the reverse direction too, including destroyed ships until their
	// sweep. Report the lowest offending ID regardless of map iteration order.
	var missing string
	for id, s := range structures {
		if s.LocationType == types.ObjectType_fleet {
			f := byID[s.LocationId]
			if (f == nil || !fleetSlotMatches(*f, s)) && (missing == "" || id < missing) {
				missing = id
			}
		}
	}
	if missing != "" {
		return fmt.Errorf("ship %s missing from its fleet position", missing)
	}

	// Consume each visiting fleet once. Cycles, duplicate references and
	// home fleets in the queue all fail the same lookup.
	for _, p := range k.GetAllPlanet(ctx) {
		var last string
		var count uint64
		for id := p.LocationListStart; id != ""; {
			f := visitors[id]
			if f == nil || f.LocationId != p.Id || f.Owner == p.Owner || f.LocationListForward != last {
				return fmt.Errorf("planet %s has invalid visitor link at %s", p.Id, id)
			}
			delete(visitors, id)
			last, id = id, f.LocationListBackward
			count++
		}
		if last != p.LocationListLast || count != p.LocationListCount {
			return fmt.Errorf("planet %s visitor queue disagrees with its tail or count", p.Id)
		}
	}
	if len(visitors) != 0 {
		for _, f := range fleets {
			if visitors[f.Id] != nil {
				return fmt.Errorf("fleet %s missing from planet %s visitor queue", f.Id, f.LocationId)
			}
		}
	}
	return nil
}
