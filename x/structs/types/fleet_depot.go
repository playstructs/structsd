package types

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	FleetDepotProofVersion    = "structs/fleet-depot-sell/v1"
	FleetDepotPrefix          = "FleetDepot/value/"
	FleetDepotStationPrefix   = "FleetDepot/station/"
	FleetDepotReferencePrefix = "FleetDepot/reference/"
	FleetDepotWindow          = 3600
	FleetDepotDefenseLimit    = 64
	FleetDepotRights          = PermAdmin | PermTokenTransfer | PermSubstationConnection
)

func DepotGuild(id string) (string, error) {
	suffix, ok := strings.CutPrefix(id, "12-")
	if ok {
		guild := "0-" + suffix
		if _, _, err := ParseAssetOwnerID(guild); err == nil {
			return guild, nil
		}
	}
	return "", NewObjectNotFoundError("fleet_depot", id)
}

func IsDepot(id string) bool { return strings.HasPrefix(id, "12-") }

func DepotID(guild string) string { return "12-" + strings.TrimPrefix(guild, "0-") }

func DepotWork(id uint64) uint64 {
	switch id {
	case 3, 5, 9:
		return 600000000
	case 4, 6, 7, 8, 10, 13:
		return 1200000000
	case 2, 11, 12:
		return 2400000000
	}
	return 0
}

func DepotChallenge(chain, seller, hull string, kind, height uint64, header []byte) ([]byte, error) {
	work := DepotWork(kind)
	if len(header) != 32 || height == 0 || work == 0 {
		return nil, NewParameterValidationError("reference", height, "invalid")
	}
	data := []byte(FleetDepotProofVersion)
	for _, s := range []string{chain, seller, hull} {
		if len(s) == 0 || len(s) > math.MaxUint16 {
			return nil, NewParameterValidationError("challenge", 0, "invalid_id")
		}
		data = binary.BigEndian.AppendUint16(data, uint16(len(s)))
		data = append(data, s...)
	}
	for _, n := range []uint64{kind, height, work} {
		data = binary.BigEndian.AppendUint64(data, n)
	}
	h := sha256.Sum256(append(data, header...))
	return h[:], nil
}

func NewFleetDepot(guild string) FleetDepot {
	d := FleetDepot{Id: DepotID(guild)}
	for i := uint64(2); i <= 13; i++ {
		d.Listings = append(d.Listings, FleetDepotListing{TypeId: i})
	}
	return d
}

func (d FleetDepot) Validate() error {
	if _, err := DepotGuild(d.Id); err != nil {
		return err
	}
	if len(d.Listings) != 12 {
		return NewParameterValidationError("listings", 0, "invalid_length")
	}
	for i, row := range d.Listings {
		if row.TypeId != uint64(i+2) || DepotWork(row.TypeId) == 0 {
			return NewParameterValidationError("type", row.TypeId, "invalid_listing")
		}
	}
	return nil
}

// ValidateDefenseLimit bounds the set a sale may need to unlink in one transaction.
func ValidateDefenseLimit(edges []*StructDefender, hulls []Struct) error {
	count := make(map[string]int)
	for _, edge := range edges {
		if edge == nil {
			return fmt.Errorf("nil defense edge")
		}
		count[edge.ProtectedStructId]++
	}
	for _, h := range hulls {
		if DepotWork(h.Type) != 0 && count[h.Id] > FleetDepotDefenseLimit {
			return fmt.Errorf("defense limit exceeded for %s", h.Id)
		}
	}
	return nil
}

func (gs GenesisState) ValidateDepots() error {
	if err := ValidateDefenseLimit(gs.StructDefenderList, gs.StructList); err != nil {
		return err
	}
	guilds := map[string]bool{}
	for _, g := range gs.GuildList {
		guilds[g.Id] = true
	}
	stations := map[string]bool{"": true}
	for _, s := range gs.SubstationList {
		stations[s.Id] = true
	}
	seen := map[string]bool{}
	for _, d := range gs.FleetDepotList {
		if err := d.Validate(); err != nil {
			return err
		}
		g, _ := DepotGuild(d.Id)
		if !guilds[g] || seen[d.Id] || !stations[d.SubstationId] {
			return fmt.Errorf("invalid depot identity or station %s", d.Id)
		}
		seen[d.Id] = true
	}
	if len(seen) != 0 && len(seen) != len(guilds) {
		return fmt.Errorf("incomplete fleet depot export")
	}
	// A legacy genesis has neither depot records nor depot vaults. Never
	// silently backfill a partially exported market.
	associations := make(map[string]bool)
	for _, id := range gs.VaultOwnerList {
		if IsDepot(id) {
			if !seen[id] || associations[id] {
				return fmt.Errorf("unexpected depot vault %s", id)
			}
			associations[id] = true
		}
	}
	if len(associations) != len(seen) {
		return fmt.Errorf("missing fleet depot vault")
	}
	for _, r := range gs.GuildRankPermissionList {
		if r != nil && strings.HasPrefix(r.ObjectId, "5-") {
			return fmt.Errorf("individual Struct rank permissions retired")
		}
		if r != nil && IsDepot(r.ObjectId) {
			g, err := DepotGuild(r.ObjectId)
			if err != nil || !seen[r.ObjectId] || g != r.GuildId || r.Rank == 0 ||
				(Permission(r.Permissions) != PermTokenTransfer && Permission(r.Permissions) != PermSubstationConnection) {
				return fmt.Errorf("invalid depot rank")
			}
		}
	}
	for _, r := range gs.PermissionList {
		if r == nil {
			continue
		}
		id, _, _ := strings.Cut(r.PermissionId, "@")
		if strings.HasPrefix(id, "5-") {
			return fmt.Errorf("individual Struct permissions retired")
		}
		if IsDepot(id) {
			_, err := DepotGuild(id)
			if err != nil || !seen[id] || Permission(r.Value)&^FleetDepotRights != 0 {
				return fmt.Errorf("invalid depot permission")
			}
		}
	}
	shipped := map[string]bool{}
	statuses := map[string]bool{}
	for _, a := range gs.StructAttributeList {
		if a == nil {
			continue
		}
		prefix, id, _ := strings.Cut(a.AttributeId, "-")
		n, err := strconv.ParseUint(prefix, 10, 64)
		if err != nil || StructAttributeType(n) != StructAttributeType_status {
			continue
		}
		flags := StructState(a.Value)
		if statuses[id] || flags&StructStateShippedOut != 0 {
			return fmt.Errorf("duplicate or retired Struct status %s", id)
		}
		statuses[id] = true
		if flags&StructStateShippedIn != 0 {
			if flags&(StructStateMaterialized|StructStateBuilt) != StructStateMaterialized|StructStateBuilt ||
				flags&(StructStateOnline|StructStateDestroyed) == StructStateOnline|StructStateDestroyed {
				return fmt.Errorf("invalid purchased Struct status %s", id)
			}
			shipped[id] = true
		}
	}
	for _, s := range gs.StructList {
		if shipped[s.Id] && s.LocationType == ObjectType_fleet && DepotWork(s.Type) != 0 {
			delete(shipped, s.Id)
		}
	}
	if len(shipped) > 0 {
		return fmt.Errorf("invalid shipped-in Struct")
	}
	return nil
}
