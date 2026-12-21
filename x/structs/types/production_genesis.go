package types

import (
	"bytes"
	"fmt"
)

// ValidateProduction accepts an absent section only for fresh or legacy genesis.
func (gs GenesisState) ValidateProduction() error {
	rules := gs.Params.Production.WithDefaults()
	if err := rules.Validate(); err != nil {
		return err
	}
	c := gs.ProductionClock
	if gs.ProductionVersion == 0 && c == nil && len(gs.ProductionOwners) == 0 {
		return nil
	}
	if gs.ProductionVersion != ProductionVersion || !c.Valid() || !rules.Equal(c.Rules.WithDefaults()) {
		return fmt.Errorf("invalid production configuration")
	}
	seen := make(map[string]bool)
	for _, p := range gs.ProductionOwners {
		if p == nil || seen[p.PlayerId] || !IsCanonicalObjectID(p.PlayerId, ObjectType_player) || p.Mine == nil || p.Refine == nil {
			return fmt.Errorf("invalid or duplicate production owner")
		}
		seen[p.PlayerId] = true
		for kind := uint32(1); kind <= 2; kind++ {
			s := p.Slot(kind)
			if s.HasSolved && s.Attempt == 0 || s.SolvedDay > c.Day || !s.HasSolved && s.SolvedDay != 0 ||
				s.Progress >= rules.Required(kind) || s.Progress != s.Steps(c.Day) {
				return fmt.Errorf("invalid production progress")
			}
			if s.StructId == "" {
				if s.Job != nil || s.PlanetId != "" || s.Progress != 0 {
					return fmt.Errorf("unbound production progress")
				}
				continue
			}
			if !IsCanonicalObjectID(s.StructId, ObjectType_struct) || !IsCanonicalObjectID(s.PlanetId, ObjectType_planet) ||
				s.Attempt == 0 {
				return fmt.Errorf("invalid production binding")
			}
			if j := s.Job; j != nil {
				seed, err := rules.Challenge(c.ChainId, p.PlayerId, kind, s)
				if err != nil || !bytes.Equal(seed, j.Challenge) || j.Day != c.Day || s.Solved(c.Day) ||
					j.Step != s.Progress+1 || j.Work != rules.Work || j.StartSeconds < 0 || uint64(j.StartSeconds)/uint64(rules.WindowSeconds) != j.Day ||
					j.StartNanos < 0 || j.StartNanos >= 1000000000 {
					return fmt.Errorf("invalid active production challenge")
				}
			}
		}
	}
	return gs.validateProductionFlags()
}

// Raw status and the exported jobs must describe the same set of online
// producers. Otherwise a truncated export could silently discard active work.
func (gs GenesisState) validateProductionFlags() error {
	if len(gs.StructList) == 0 {
		return nil
	}
	catalog := make(map[uint64]StructType)
	for _, t := range CreateStructTypeGenesis() {
		if ProductionKind(t) != 0 {
			catalog[t.Id] = t
		}
	}
	status := make(map[string]StructState)
	for _, a := range gs.StructAttributeList {
		if a == nil {
			return fmt.Errorf("missing production attribute")
		}
		status[a.AttributeId] = StructState(a.Value)
	}
	type binding struct {
		owner string
		kind  uint32
		slot  *ProductionSlot
	}
	slots := make(map[string]binding)
	for _, o := range gs.ProductionOwners {
		for kind := uint32(1); kind <= 2; kind++ {
			s := o.Slot(kind)
			if s.StructId == "" {
				continue
			}
			if slots[s.StructId].slot != nil {
				return fmt.Errorf("duplicate production binding")
			}
			slots[s.StructId] = binding{o.PlayerId, kind, s}
		}
	}
	for _, u := range gs.StructList {
		t, ok := catalog[u.Type]
		if !ok {
			continue
		}
		flags := status["1-"+u.Id]
		entry := slots[u.Id]
		s := entry.slot
		if (flags&StructStateOnline != 0) != (s != nil && s.Job != nil) {
			return fmt.Errorf("production flag mismatch on %s", u.Id)
		}
		if s == nil {
			continue
		}
		if entry.owner != u.Owner || entry.kind != ProductionKind(t) ||
			flags&(StructStateBuilt|StructStateMaterialized|StructStateDestroyed) != StructStateBuilt|StructStateMaterialized || s.PlanetId != u.LocationId || u.LocationType != ObjectType_planet || s.Job != nil && s.Job.Draw != t.PassiveDraw {
			return fmt.Errorf("invalid production rig %s", u.Id)
		}
		delete(slots, u.Id)
	}
	if len(slots) != 0 {
		return fmt.Errorf("unresolved production rig")
	}
	return nil
}
