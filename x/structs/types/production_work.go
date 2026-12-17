package types

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strconv"
)

const (
	ProductionVersion        = 1
	MineKind                 = 1
	RefineKind               = 2
	ProductionWork    uint64 = 600_000_000
)

// ProductionKinds lists every production operation, in the order owner slots
// are settled and exported.
var ProductionKinds = [...]uint32{MineKind, RefineKind}

func ProductionKind(t StructType) uint32 {
	if t.HasOreMiningSystem() {
		return MineKind
	}
	if t.HasOreRefiningSystem() {
		return RefineKind
	}
	return 0
}

func ValidProductionType(t StructType) bool {
	return t.Category == ObjectType_planet && t.HasOreMiningSystem() != t.HasOreRefiningSystem() && !t.Movable &&
		!t.HasPowerGenerationSystem() && !t.HasPlanetaryDefensesSystem() && !t.HasOreReserveDefensesSystem()
}

// IsCanonicalObjectID reports whether id is "<type>-<index>" exactly as the
// keeper writes it: the single-digit object type, then a uint64 index of at
// least 1 with no sign, padding or leading zero. Production binds these
// strings into proof preimages, so two spellings of one object would be two
// challenges; the handlers and the throttle ante also use it to refuse
// malformed ids before any store read.
func IsCanonicalObjectID(id string, kind ObjectType) bool {
	prefix := strconv.Itoa(int(kind)) + "-"
	if kind < 0 || len(id) <= len(prefix) || len(id) > len(prefix)+20 || id[:len(prefix)] != prefix || id[len(prefix)] < '1' || id[len(prefix)] > '9' {
		return false
	}
	_, err := strconv.ParseUint(id[len(prefix):], 10, 64)
	return err == nil
}

func (o *ProductionOwner) Slot(kind uint32) *ProductionSlot {
	if kind == MineKind {
		return o.Mine
	}
	return o.Refine
}

func (s *ProductionSlot) Solved(day uint64) bool { return s.HasSolved && s.SolvedDay == day }

func (s *ProductionSlot) Steps(day uint64) uint32 {
	if s.HasSolved && day >= s.SolvedDay && day-s.SolvedDay <= 1 {
		return s.Progress
	}
	return 0
}

// ProductionChallenge binds work to an activation, including reactivations at the same height.
func ProductionChallenge(chain, owner string, kind uint32, s *ProductionSlot) ([]byte, error) {
	return DefaultProductionRules().Challenge(chain, owner, kind, s)
}

func (r *ProductionRules) Challenge(chain, owner string, kind uint32, s *ProductionSlot) ([]byte, error) {
	if r == nil || s == nil {
		return nil, errors.New("missing production slot")
	}
	j := s.Job
	if len(chain) == 0 || len(chain) > 65535 || !IsCanonicalObjectID(owner, ObjectType_player) ||
		!IsCanonicalObjectID(s.PlanetId, ObjectType_planet) || !IsCanonicalObjectID(s.StructId, ObjectType_struct) ||
		kind < 1 || kind > 2 || j == nil || len(j.Header) != 32 || j.Step == 0 || j.Step > math.MaxUint8 ||
		j.Step > r.Required(kind) || s.Attempt == 0 ||
		j.StartHeight == 0 || j.Version != ProductionVersion || j.Work == 0 {
		return nil, errors.New("invalid production challenge")
	}
	b := []byte("structs/production/v1")
	str := func(v string) { b = append(binary.BigEndian.AppendUint16(b, uint16(len(v))), v...) }
	num := func(n uint64) { b = binary.BigEndian.AppendUint64(b, n) }
	str(chain)
	b = append(b, byte(kind))
	str(owner)
	str(s.PlanetId)
	str(s.StructId)
	num(j.Day)
	b = append(b, byte(j.Step))
	num(s.Attempt)
	num(j.StartHeight)
	num(j.Work)
	sum := sha256.Sum256(append(b, j.Header...))
	return sum[:], nil
}

func ScoreMeetsWork(score, work uint64) bool {
	return work != 0 && score <= math.MaxUint64/work
}

func WorkDigest(input *[40]byte, nonce uint64) [32]byte {
	binary.BigEndian.PutUint64(input[32:], nonce)
	return sha256.Sum256(input[:])
}

func CheckProductionProof(j *ProductionJob, proof, nonce string) bool {
	return j != nil && CheckWorkProof(j.Challenge, j.Work, proof, nonce)
}

func CheckWorkProof(challenge []byte, work uint64, proof, nonce string) bool {
	if len(challenge) != 32 || work == 0 || len(proof) != 64 || len(nonce) == 0 || len(nonce) > 20 ||
		nonce[0] < '0' || nonce[0] > '9' || len(nonce) > 1 && nonce[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(nonce, 10, 64)
	if err != nil {
		return false
	}
	var input [40]byte
	copy(input[:], challenge)
	digest := WorkDigest(&input, n)
	if !ScoreMeetsWork(binary.BigEndian.Uint64(digest[:8]), work) {
		return false
	}
	var encoded [64]byte
	hex.Encode(encoded[:], digest[:])
	return string(encoded[:]) == proof
}

func (c *ProductionClock) Valid() bool {
	return c != nil && c.Version == ProductionVersion && c.Rules.WithDefaults().ValidWindow(c.Day) && len(c.ChainId) > 0 && len(c.ChainId) <= 65535
}
