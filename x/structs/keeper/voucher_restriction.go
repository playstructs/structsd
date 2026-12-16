package keeper

import (
	"context"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"

	"structs/x/structs/types"
)

// VoucherSendRestriction keeps IBC vouchers out of the accounts whose balances
// somebody else pays to enumerate. Minting a worthless voucher denomination costs
// a stranger almost nothing, and no bound on our own sweeps helps here:
//
//   - A provider pool has no signing key. Only Alpha and its price currency
//     are admitted, including when the sender is another provider.
//   - Staking rewards are settled for every denomination a validator was ever
//     paid in, on every delegation change by every delegator. One donation to the
//     rewards pool, or fees paid in vouchers, would price all of them out of the
//     free gas cap, revocation included.
//
// An incoming transfer this refuses goes back to its sender by the IBC error
// acknowledgement. The fee collector may still pay distribution.
// Distribution empties the collector in BeginBlock, so refusing a voucher
// collected before the upgrade would halt the chain.
func (k Keeper) VoucherSendRestriction(
	ctx context.Context,
	fromAddr sdk.AccAddress,
	toAddr sdk.AccAddress,
	amount sdk.Coins,
) (sdk.AccAddress, error) {
	var nonAlpha, voucher bool
	for _, coin := range amount {
		nonAlpha = nonAlpha || coin.Denom != "ualpha"
		voucher = voucher || strings.HasPrefix(coin.Denom, "ibc/")
	}
	if !nonAlpha {
		return toAddr, nil
	}
	if voucher {
		collector := k.accountKeeper.GetModuleAddress(authtypes.FeeCollectorName)
		if toAddr.Equals(collector) || (toAddr.Equals(k.accountKeeper.GetModuleAddress(distrtypes.ModuleName)) && !fromAddr.Equals(collector)) {
			return nil, types.NewAddressValidationError(toAddr.String(), "voucher_not_accepted")
		}
	}

	// Apply the same destination rule to every sender, including pool
	// withdrawals. Internal collateral settlement uses the rate denomination.
	id, _, found := k.GetProviderPoolAddress(ctx, toAddr.String())
	if !found {
		return toAddr, nil
	}
	provider, live := k.GetProvider(ctx, id)
	for _, coin := range amount {
		if coin.Denom != "ualpha" && (!live || coin.Denom != provider.Rate.Denom) {
			reason := "provider_currency_not_accepted"
			if strings.HasPrefix(coin.Denom, "ibc/") {
				reason = "voucher_not_accepted"
			}
			return nil, types.NewAddressValidationError(toAddr.String(), reason)
		}
	}
	return toAddr, nil
}
