package types

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ValidateReactors keeps the validator index and the staking lookup in sync.
// Historical reactors can outlive a validator. Check identity, not membership
// in the current bonded set.
func (gs GenesisState) ValidateReactors() error {
	ids := make(map[string]bool, len(gs.ReactorList))
	operators := make(map[string]bool, len(gs.ReactorList))
	for _, reactor := range gs.ReactorList {
		_, suffix, _ := strings.Cut(reactor.Id, "-")
		index, err := strconv.ParseUint(suffix, 10, 64)
		if err != nil || index == 0 || index == ^uint64(0) || reactor.Id != fmt.Sprintf("%d-%d", ObjectType_reactor, index) || ids[reactor.Id] {
			return NewParameterValidationError("reactor.id", index, "invalid_or_duplicate_reactor_id")
		}
		ids[reactor.Id] = true
		operator, err := sdk.ValAddressFromBech32(reactor.Validator)
		if err != nil || operator.String() != reactor.Validator {
			return NewAddressValidationError(reactor.Validator, "invalid_reactor_validator")
		}
		if !bytes.Equal(operator, reactor.RawAddress) {
			return NewAddressValidationError(reactor.Validator, "reactor_raw_address_mismatch")
		}
		if operators[reactor.Validator] {
			return NewAddressValidationError(reactor.Validator, "duplicate_reactor_validator")
		}
		operators[reactor.Validator] = true
	}
	return nil
}
