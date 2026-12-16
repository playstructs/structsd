package types

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"cosmossdk.io/math"
)



func CreateBaseProvider(creator string, owner string) (Provider) {
    return Provider{
        Creator: creator,
        Owner: owner,

    }
}

func (provider *Provider) SetSubstationId(substationId string) error {
    provider.SubstationId = substationId
	return nil
}

func (provider *Provider) SetRate(rate sdk.Coin) error {
    if err := ValidateProviderRate(rate); err != nil {
        return err
    }
    provider.Rate = rate

	return nil
}

// ValidateProviderRate also protects imported and previously stored offerings.
// CLI coin parsing is not transaction validation: signed protobuf messages can
// contain negative amounts or malformed denominations. Zero remains a valid
// rate for a free offering.
func ValidateProviderRate(rate sdk.Coin) error {
    if err := rate.Validate(); err != nil {
        return NewParameterValidationError("rate", 0, "invalid_coin: " + err.Error())
    }
    return nil
}

func (provider *Provider) SetCapacityRange(minimum uint64, maximum uint64) error {
    if minimum > maximum {
        return NewParameterValidationError("capacity_minimum", minimum, "exceeds_maximum").WithRange(0, maximum)
    }

    minimum, maximum = max(1, minimum), max(1, maximum)
    if err := provider.validatePricingRange(minimum, maximum); err != nil {
        return err
    }
    provider.CapacityMinimum, provider.CapacityMaximum = minimum, maximum

    return nil
}

func (provider *Provider) SetCapacityMaximum(maximum uint64) error {
    if provider.CapacityMinimum > maximum {
        return NewParameterValidationError("capacity_maximum", maximum, "below_minimum").WithRange(provider.CapacityMinimum, 0)
    }

    maximum = max(1, maximum)
    if err := provider.validatePricingRange(provider.CapacityMinimum, maximum); err != nil {
        return err
    }
    provider.CapacityMaximum = maximum

    return nil
}

func (provider *Provider) SetCapacityMinimum(minimum uint64) error {
    if minimum > provider.CapacityMaximum {
        return NewParameterValidationError("capacity_minimum", minimum, "exceeds_maximum").WithRange(0, provider.CapacityMaximum)
    }

    minimum = max(1, minimum)
    if err := provider.validatePricingRange(minimum, provider.CapacityMaximum); err != nil {
        return err
    }
    provider.CapacityMinimum = minimum

    return nil
}


func (provider *Provider) SetDurationRange(minimum uint64, maximum uint64) error {
    if minimum > maximum {
        return NewParameterValidationError("duration_minimum", minimum, "exceeds_maximum").WithRange(0, maximum)
    }

    if minimum == 0 {
        provider.DurationMinimum = 1
    } else {
        provider.DurationMinimum = minimum
    }

    if maximum == 0 {
        provider.DurationMaximum = 1
    } else {
        provider.DurationMaximum = maximum
    }

    return nil
}

func (provider *Provider) SetDurationMaximum(maximum uint64) error {
    if provider.DurationMinimum > maximum {
        return NewParameterValidationError("duration_maximum", maximum, "below_minimum").WithRange(provider.DurationMinimum, 0)
    }

    if maximum == 0 {
        provider.DurationMaximum = 1
    } else {
        provider.DurationMaximum = maximum
    }
    return nil
}

func (provider *Provider) SetDurationMinimum(minimum uint64) error {
    if minimum > provider.DurationMaximum {
        return NewParameterValidationError("duration_minimum", minimum, "exceeds_maximum").WithRange(0, provider.DurationMaximum)
    }

    if minimum == 0 {
        provider.DurationMinimum = 1
    } else {
        provider.DurationMinimum = minimum
    }
    return nil
}


func (provider *Provider) SetProviderCancellationPenalty(penalty math.LegacyDec) error {
    one, _ := math.LegacyNewDecFromStr("1.0")

    // 1 <= Provider Cancellation Policy => 0
    if (!penalty.GTE(math.LegacyZeroDec())) || (!penalty.LTE(one)) {
        return NewParameterValidationError("provider_cancellation_penalty", 0, "out_of_range")
    }

    provider.ProviderCancellationPenalty = penalty
	return nil
}


func (provider *Provider) SetConsumerCancellationPenalty(penalty math.LegacyDec) error {
    one, _ := math.LegacyNewDecFromStr("1.0")

    // 1 <= Provider Cancellation Policy => 0
    if (!penalty.GTE(math.LegacyZeroDec())) || (!penalty.LTE(one)) {
        return NewParameterValidationError("consumer_cancellation_penalty", 0, "out_of_range")
    }

    provider.ConsumerCancellationPenalty = penalty
	return nil
}

func (provider *Provider) SetAccessPolicy(accessPolicy ProviderAccessPolicy) error {
    switch accessPolicy {
    case ProviderAccessPolicy_openMarket,
         ProviderAccessPolicy_guildMarket,
         ProviderAccessPolicy_closedMarket:
        provider.AccessPolicy = accessPolicy
        return nil
    default:
        return NewParameterValidationError("access_policy", uint64(accessPolicy), "invalid_policy")
    }
}
