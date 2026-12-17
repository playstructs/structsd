package types_test

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
)

func TestGenesisReactorIdentities(t *testing.T) {
	operator := sdk.ValAddress(bytes.Repeat([]byte{1}, 20))
	other := sdk.ValAddress(bytes.Repeat([]byte{2}, 20))
	row := types.CreateEmptyReactor()
	row.Id, row.Validator, row.RawAddress = "3-1", operator.String(), operator
	gs := types.DefaultGenesis()
	gs.ReactorList = []types.Reactor{row}
	require.NoError(t, gs.Validate(), "a historical reactor need not be bonded")
	for _, tc := range []struct {
		name, encoded string
		raw           []byte
	}{
		{"account", sdk.AccAddress(operator).String(), operator},
		{"consensus", sdk.ConsAddress(operator).String(), operator},
		{"noncanonical", strings.ToUpper(operator.String()), operator},
		{"malformed", "bad", operator},
		{"empty", "", nil},
		{"mismatch", operator.String(), other},
		{"missing raw", operator.String(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := types.DefaultGenesis()
			state.ReactorList = []types.Reactor{{Id: row.Id, Validator: tc.encoded, RawAddress: tc.raw}}
			require.ErrorIs(t, state.Validate(), types.ErrAddressValidation)
		})
	}
	second := row
	second.Id = "3-2"
	gs.ReactorList = []types.Reactor{row, second}
	require.ErrorContains(t, gs.Validate(), "duplicate_reactor_validator")
	second.Validator, second.RawAddress = other.String(), other
	for _, id := range []string{"", "1-2", "3-1", "3-0", "3-02", "3-18446744073709551615"} {
		second.Id = id
		gs.ReactorList = []types.Reactor{row, second}
		require.Error(t, gs.Validate(), id)
	}
}
