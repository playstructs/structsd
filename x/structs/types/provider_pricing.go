package types

import (
	"fmt"
	stdmath "math"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// PricingUnit is the immutable number of mW covered by one rate per block.
// Legacy protobufs omit rateCapacity. Canonicalize it on creation and import.
func (p Provider) PricingUnit() uint64 {
	if p.RateCapacity == 0 {
		return 1
	}
	return p.RateCapacity
}

// Limits are inclusive bounds, not necessarily purchasable quantities.
// Checking the largest multiple avoids overflow near MaxUint64.
func (p Provider) validatePricingRange(minimum, maximum uint64) error {
	unit := p.PricingUnit()
	if unit > maximum || maximum-maximum%unit < minimum {
		return NewParameterValidationError("rateCapacity", unit, "no_whole_increment_in_range").
			WithProvider(p.Id).WithRange(minimum, maximum)
	}
	return nil
}

func (p Provider) ValidateIncrement(capacity uint64) error {
	if capacity == 0 || capacity%p.PricingUnit() != 0 {
		return NewParameterValidationError("capacity", capacity, "not_rate_capacity_multiple").WithProvider(p.Id)
	}
	return nil
}

// ValidateTerms checks the parts of the contract used by settlement. A legacy
// provider can remain in custody across a restart even if it cannot be priced.
func (p Provider) ValidateTerms() error {
	if err := ValidateProviderRate(p.Rate); err != nil {
		return err
	}
	return p.ValidatePenalties()
}

// Divide only physical capacity. A partial increment cannot be bought even
// when multiplying it by the duration would produce a whole coin amount.
func (p Provider) rateBlocks(capacity, blocks uint64) math.Int {
	return math.NewIntFromUint64(capacity / p.PricingUnit()).Mul(math.NewIntFromUint64(blocks))
}

// Quote validates new obligations before they can enter settlement. Existing
// contracts may be extended even after the provider changes its capacity bounds.
func (p Provider) Quote(capacity, blocks uint64) (sdk.Coin, error) {
	if err := p.ValidateIncrement(capacity); err != nil {
		return sdk.Coin{}, err
	}
	if err := ValidateProviderRate(p.Rate); err != nil {
		return sdk.Coin{}, err
	}
	amount, err := p.rateBlocks(capacity, blocks).SafeMul(p.Rate.Amount)
	if err != nil {
		return sdk.Coin{}, NewParameterValidationError("rate", capacity, "collateral_overflow").WithProvider(p.Id)
	}
	return sdk.NewCoin(p.Rate.Denom, amount), nil
}

// ServiceCost prices admitted agreements and their aggregate load, which
// are exact multiples by construction. Zero load costs zero.
func (p Provider) ServiceCost(capacity, blocks uint64) math.Int {
	return p.rateBlocks(capacity, blocks).Mul(p.Rate.Amount)
}

// ValidateProviderPricing also runs in InitGenesis. An imported agreement
// can predate the current bounds but must use the immutable pricing unit.
func (gs GenesisState) ValidateProviderPricing() error {
	providers := make(map[string]Provider, len(gs.ProviderList))
	for _, p := range gs.ProviderList {
		if _, exists := providers[p.Id]; exists {
			return NewParameterValidationError("provider", p.Index, "duplicate_provider").WithProvider(p.Id)
		}
		if p.PricingUnit() > 1 {
			if err := p.validatePricingRange(p.CapacityMinimum, p.CapacityMaximum); err != nil {
				return err
			}
		}
		if _, _, err := p.Accounting(); err != nil { return err }
		providers[p.Id] = p
	}
	seen := make(map[string]bool, len(gs.AgreementList))
	load := make(map[string]uint64)
	for _, a := range gs.AgreementList {
		if a.Id == "" || seen[a.Id] {
			return fmt.Errorf("missing or duplicate agreement id %q", a.Id)
		}
		seen[a.Id] = true
		p, ok := providers[a.ProviderId]
		if !ok {
			return NewObjectNotFoundError("provider", a.ProviderId)
		}
		if a.EndBlock <= a.StartBlock || (a.EndBlock > stdmath.MaxInt64 && !p.ReserveSetAside) {
			return fmt.Errorf("agreement %s invalid service window", a.Id)
		}
		if stdmath.MaxUint64-load[p.Id] < a.Capacity {
			return fmt.Errorf("provider %s load overflow", p.Id)
		}
		load[p.Id] += a.Capacity
		// Set-aside rows cannot accept new business. Preserve their original
		// terms for repair, while still requiring well-formed links and load.
		if p.ReserveSetAside {
			if err := p.ValidateIncrement(a.Capacity); err != nil {
				return err
			}
			continue
		}
		if err := p.ValidatePenalties(); err != nil {
			return err
		}
		if _, err := p.Quote(a.Capacity, a.EndBlock-a.StartBlock); err != nil {
			return err
		}
	}
	return nil
}
