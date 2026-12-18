package types

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	ProofVersion = 1
	// Consensus setting, 4..63. The first legal age and clients follow this gate.
	OpeningBits       = 31
	CommandBuildRange = 160
)

func (o *WorkOpening) Valid() bool {
	return o != nil && o.StartHeight > 0 && o.StartHeight <= math.MaxInt64 && len(o.Header) == sha256.Size
}

// The domain fixes the identity fields and their order. Height, range and
// live shield changes must never invalidate a candidate for the same opening.
func (o *WorkOpening) challenge(domain, chain, first, second string, typeID uint64) []byte {
	if !o.Valid() || len(chain) == 0 || len(chain) > math.MaxUint16 {
		return nil
	}
	b := []byte(domain)
	for _, id := range []string{chain, first, second} {
		b = append(binary.BigEndian.AppendUint16(b, uint16(len(id))), id...)
	}
	if typeID != 0 {
		b = binary.BigEndian.AppendUint64(b, typeID)
	}
	b = binary.BigEndian.AppendUint64(b, o.StartHeight)
	sum := sha256.Sum256(append(b, o.Header...))
	return sum[:]
}

func (s Struct) BuildChallenge(chain string) []byte {
	if s.Type == 0 || !IsCanonicalObjectID(s.Id, ObjectType_struct) || !IsCanonicalObjectID(s.Owner, ObjectType_player) {
		return nil
	}
	return s.BuildOpening.challenge("structs/build/v1", chain, s.Owner, s.Id, s.Type)
}

func (p Planet) RaidChallenge(chain, fleet string) []byte {
	if !IsCanonicalObjectID(p.Id, ObjectType_planet) || !IsCanonicalObjectID(fleet, ObjectType_fleet) {
		return nil
	}
	return p.RaidOpening.challenge("structs/raid/v1", chain, fleet, p.Id, 0)
}

// Integer powers have at most 252*64 bits. Binary search needs at most
// eight comparisons for the exact exponent, independent of elapsed time.
func workPower(n, exponent uint64) *big.Int {
	return new(big.Int).Exp(new(big.Int).SetUint64(n), new(big.Int).SetUint64(exponent), nil)
}

func TimedTarget(start, height, r uint64) (uint32, uint64) {
	if start == 0 || height <= start || height-start < 2 || r < 2 {
		return 256, 0
	}
	age := height - start
	if age >= r {
		return 4, 16
	}
	a := workPower(age, 252)
	lo, hi := uint64(0), uint64(252)
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if workPower(r, mid).Cmp(a) <= 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	b := uint32(256 - lo)
	if b > OpeningBits {
		return b, 0
	}
	return b, uint64(1) << b
}

func FirstLegalHeight(start, r uint64) uint64 {
	if start == 0 || r < 2 {
		return 0
	}
	threshold := workPower(r, 256-OpeningBits)
	lo, hi := uint64(1), r
	for lo+1 < hi {
		mid := lo + (hi-lo)/2
		if workPower(mid, 252).Cmp(threshold) >= 0 {
			hi = mid
		} else {
			lo = mid
		}
	}
	if hi > math.MaxUint64-start {
		return 0
	}
	return start + hi
}

// Only the first 200 bonus points are discounted. The base and any
// excess count in full. Stored shields and power draw stay unchanged.
const RaidBonusPercent = 75

func RaidRange(displayed uint64) uint64 {
	if displayed < PlanetaryShieldBase {
		return 0
	}
	band := min(displayed-PlanetaryShieldBase, 200)
	return displayed - band + band*RaidBonusPercent/100
}

func (s StructState) IsPendingBuild() bool {
	return s&(StructStateMaterialized|StructStateDestroyed|StructStateBuilt) == StructStateMaterialized
}

// A legacy build may have no opening or usable start. The first authenticated
// block supplies both, but cannot repair the identity or its references.
func (gs GenesisState) validatePendingBuilds(pending []*Struct) error {
	catalog := map[uint64]ObjectType{}
	for _, t := range CreateStructTypeGenesis() {
		catalog[t.Id] = t.Category
	}
	// Keep only the references needed by the queue, even in a large export.
	type reference struct {
		kind      ObjectType
		id, owner string
	}
	missing := map[reference]bool{}
	seen := map[string]bool{}
	for _, s := range pending {
		category, known := catalog[s.Type]
		if !IsCanonicalObjectID(s.Id, ObjectType_struct) || seen[s.Id] || !known ||
			!IsCanonicalObjectID(s.Owner, ObjectType_player) {
			return ErrInvalidParameters.Wrapf("invalid pending build %q", s.Id)
		}
		seen[s.Id] = true
		missing[reference{ObjectType_player, s.Owner, ""}] = true
		// Older genesis files can omit the location entirely.
		if s.LocationId != "" || s.LocationType != 0 {
			if s.LocationType != category || !IsCanonicalObjectID(s.LocationId, category) {
				return ErrInvalidParameters.Wrapf("invalid location for pending build %s", s.Id)
			}
			missing[reference{category, s.LocationId, s.Owner}] = true
		}
	}
	for _, p := range gs.PlayerList {
		delete(missing, reference{ObjectType_player, p.Id, ""})
	}
	for _, f := range gs.FleetList {
		delete(missing, reference{ObjectType_fleet, f.Id, f.Owner})
	}
	for _, p := range gs.PlanetList {
		delete(missing, reference{ObjectType_planet, p.Id, p.Owner})
	}
	if len(missing) != 0 {
		return ErrInvalidParameters.Wrap("unresolved pending build owner or location")
	}
	return nil
}

// ValidateWorkOpenings returns the same status map used to import and queue
// builds. An opening, when present, must agree with its public start attribute.
func (gs GenesisState) ValidateWorkOpenings() (map[string]StructState, error) {
	statuses := map[string]StructState{}
	for _, a := range gs.StructAttributeList {
		if a == nil {
			return nil, ErrInvalidParameters.Wrap("missing struct attribute")
		}
		prefix, id, _ := strings.Cut(a.AttributeId, "-")
		n, err := strconv.ParseUint(prefix, 10, 64)
		if err == nil && StructAttributeType(n) == StructAttributeType_status {
			statuses[id] = StructState(a.Value)
		}
	}
	builds, raids := map[string]uint64{}, map[string]uint64{}
	var pending []*Struct
	for i := range gs.StructList {
		s := &gs.StructList[i]
		if statuses[s.Id].IsPendingBuild() {
			pending = append(pending, s)
		}
		if s.BuildOpening == nil {
			continue
		}
		if !s.BuildOpening.Valid() || s.Type == 0 || !IsCanonicalObjectID(s.Id, ObjectType_struct) || !IsCanonicalObjectID(s.Owner, ObjectType_player) {
			return nil, ErrInvalidParameters.Wrap("invalid build opening")
		}
		builds["2-"+s.Id] = s.BuildOpening.StartHeight
	}
	if len(pending) != 0 {
		if err := gs.validatePendingBuilds(pending); err != nil {
			return nil, err
		}
	}
	for _, p := range gs.PlanetList {
		if p.RaidOpening == nil {
			continue
		}
		if !p.RaidOpening.Valid() || p.Status != PlanetStatus_active || !IsCanonicalObjectID(p.Id, ObjectType_planet) || !IsCanonicalObjectID(p.LocationListStart, ObjectType_fleet) {
			return nil, ErrInvalidParameters.Wrap("invalid raid opening")
		}
		raids["10-"+p.Id] = p.RaidOpening.StartHeight
	}
	if len(builds) > 0 {
		for _, a := range gs.StructAttributeList {
			if a != nil && a.Value > 0 && builds[a.AttributeId] == a.Value {
				delete(builds, a.AttributeId)
			}
		}
	}
	if len(raids) > 0 {
		for _, a := range gs.PlanetAttributeList {
			if a != nil && a.Value > 0 && raids[a.AttributeId] == a.Value {
				delete(raids, a.AttributeId)
			}
		}
	}
	if len(builds)+len(raids) != 0 {
		return nil, ErrInvalidParameters.Wrap("opening does not match start attribute")
	}
	return statuses, nil
}
