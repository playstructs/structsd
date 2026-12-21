package app

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

// A caller of the bank keeper can bypass Bech32 decoding entirely. Check the
// bytes before the bank credits a balance and provisions an auth account.
func rejectEmptyRecipient(_ context.Context, _, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
	if len(to) == 0 {
		return nil, sdkerrors.ErrInvalidAddress.Wrap("empty bank recipient")
	}
	return to, nil
}
