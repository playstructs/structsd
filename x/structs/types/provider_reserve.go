package types

import (
	"fmt"
	"math"

	sdkmath "cosmossdk.io/math"
)

// ReserveString gives zero the protobuf default, including on idle legacy offers.
func ReserveString(value sdkmath.LegacyDec) string {
	if value.IsZero() {
		return ""
	}
	return value.String()
}

func (p Provider) Accounting() (sdkmath.LegacyDec, sdkmath.Int, error) {
	reserve, pending := sdkmath.LegacyZeroDec(), sdkmath.ZeroInt()
	if p.CollateralReserve != "" {
		var err error
		reserve, err = sdkmath.LegacyNewDecFromStr(p.CollateralReserve)
		if err != nil || reserve.IsNegative() || ReserveString(reserve) != p.CollateralReserve {
			return reserve, pending, NewParameterValidationError("collateralReserve", 0, "invalid_ledger").WithProvider(p.Id)
		}
	}
	if p.PendingEarnings != "" {
		var ok bool
		pending, ok = sdkmath.NewIntFromString(p.PendingEarnings)
		if !ok || !pending.IsPositive() || pending.String() != p.PendingEarnings {
			return reserve, pending, NewParameterValidationError("pendingEarnings", 0, "invalid_ledger").WithProvider(p.Id)
		}
	}
	whole := reserve.TruncateInt()
	var err error
	if !reserve.IsInteger() {
		whole, err = whole.SafeAdd(sdkmath.OneInt())
	}
	if err == nil {
		_, err = whole.SafeAdd(pending)
	}
	if err != nil {
		return reserve, pending, NewParameterValidationError("collateralReserve", 0, "collateral_overflow").WithProvider(p.Id)
	}
	return reserve, pending, nil
}

// Sum whole coins separately from the fraction. Check the ceiling before
// adding decimals, whose range also has a 256-bit whole part.
func AddReserve(a, b sdkmath.LegacyDec) (sdkmath.LegacyDec, error) {
	whole, err := a.TruncateInt().SafeAdd(b.TruncateInt())
	if err == nil {
		_, err = whole.SafeAdd(a.Sub(a.TruncateDec()).Add(b.Sub(b.TruncateDec())).Ceil().TruncateInt())
	}
	if err != nil {
		return sdkmath.LegacyDec{}, NewParameterValidationError("collateralReserve", 0, "collateral_overflow")
	}
	return a.Add(b), nil
}

func (p Provider) ValidatePenalties() error {
	if p.ProviderCancellationPenalty.IsNil() || p.ConsumerCancellationPenalty.IsNil() {
		return NewParameterValidationError("cancellationPenalty", 0, "missing_penalty").WithProvider(p.Id)
	}
	if err := p.SetProviderCancellationPenalty(p.ProviderCancellationPenalty); err != nil {
		return err
	}
	return p.SetConsumerCancellationPenalty(p.ConsumerCancellationPenalty)
}

// ReserveAtCheckpoint prices each agreement at the shared checkpoint. All
// service after it is still protected in full. Round only the aggregate up.
func (p Provider) ReserveAtCheckpoint(agreements []Agreement, checkpoint, height uint64) (sdkmath.LegacyDec, uint64, error) {
	var load uint64
	nextExpiry := uint64(math.MaxUint64)
	total := sdkmath.LegacyZeroDec()
	if checkpoint > height {
		return total, 0, fmt.Errorf("provider %s checkpoint after current height", p.Id)
	}
	for _, a := range agreements {
		if a.ProviderId != p.Id || a.EndBlock < height || a.EndBlock <= a.StartBlock || a.EndBlock > math.MaxInt64 {
			return total, 0, fmt.Errorf("agreement %s invalid checkpoint or service window", a.Id)
		}
		if err := p.ValidatePenalties(); err != nil {
			return total, 0, err
		}
		full, err := p.Quote(a.Capacity, a.EndBlock-a.StartBlock)
		if err != nil {
			return total, 0, err
		}
		if math.MaxUint64-load < a.Capacity {
			return total, 0, fmt.Errorf("provider %s load overflow", p.Id)
		}
		load += a.Capacity
		nextExpiry = min(nextExpiry, a.EndBlock)
		var value sdkmath.LegacyDec
		if a.StartBlock > checkpoint {
			// Before v0.21.0 an agreement started the block after the checkpoint
			// that opened it, and v0.21.0 left that start in place. The next
			// checkpoint releases those blocks at full load, so protect them too.
			// The full agreement can fit even when the larger span the
			// provider would bill does not. Check before any multiplication.
			gross, err := p.Quote(a.Capacity, a.EndBlock-checkpoint)
			if err != nil {
				return total, 0, err
			}
			early := sdkmath.LegacyNewDecFromInt(gross.Amount.Sub(full.Amount))
			value = sdkmath.LegacyNewDecFromInt(full.Amount).Add(early.Sub(early.Mul(p.ProviderCancellationPenalty)))
		} else {
			served := p.ServiceCost(a.Capacity, checkpoint-a.StartBlock)
			holdback := sdkmath.LegacyNewDecFromInt(served).Mul(p.ProviderCancellationPenalty)
			value = sdkmath.LegacyNewDecFromInt(full.Amount.Sub(served)).Add(holdback)
		}
		total, err = AddReserve(total, value)
		if err != nil {
			return total, 0, err
		}
	}
	// Checkpoint bills the full aggregate before applying any penalty.
	// A large holdback can make the reserve fit even when that gross does not.
	if load != 0 {
		if _, err := p.Quote(load, nextExpiry-checkpoint); err != nil {
			return total, 0, err
		}
	}
	return total, load, nil
}
