package types

import (
	"errors"
	"math"
	"time"
)

func DefaultProductionRules() *ProductionRules {
	return &ProductionRules{
		Work: ProductionWork, WindowSeconds: 86400,
		MineSteps: 3, RefineSteps: 6,
	}
}

// Only a missing pre-v0.24 section inherits the defaults. Never fill in
// individual fields.
func (r *ProductionRules) WithDefaults() *ProductionRules {
	if r == nil {
		return DefaultProductionRules()
	}
	return r
}

func (r *ProductionRules) Validate() error {
	if r == nil {
		return ErrInvalidParameters.Wrap("missing production rules")
	}
	// The v1 proof preimage encodes the step as one byte.
	for _, f := range []struct {
		name             string
		value, low, high uint64
	}{
		{"production.work", r.Work, 1, 1 << 44},
		{"production.windowSeconds", uint64(r.WindowSeconds), 1, math.MaxUint32},
		{"production.mineSteps", uint64(r.MineSteps), 1, math.MaxUint8},
		{"production.refineSteps", uint64(r.RefineSteps), 1, math.MaxUint8},
	} {
		if f.value < f.low || f.value > f.high {
			return NewParameterValidationError(f.name, f.value, "outside_range").WithRange(f.low, f.high)
		}
	}
	return nil
}

func (r *ProductionRules) Required(kind uint32) uint32 {
	switch kind {
	case MineKind:
		return r.MineSteps
	case RefineKind:
		return r.RefineSteps
	default:
		return 0
	}
}

// Window indices retain the v1 "day" wire name. Epoch alignment keeps the
// standard boundary at midnight UTC on every validator, including after a halt.
func (r *ProductionRules) WindowIndex(t time.Time) (uint64, error) {
	if t.Unix() < 0 || r == nil || r.WindowSeconds == 0 {
		return 0, errors.New("invalid production time or window")
	}
	return uint64(t.Unix()) / uint64(r.WindowSeconds), nil
}

func (r *ProductionRules) ValidWindow(index uint64) bool {
	return r.Validate() == nil && index < math.MaxInt64/uint64(r.WindowSeconds)
}
