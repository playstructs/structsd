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
//   - A provider pool has no key, so strays leave only when the provider is
//     deleted. The provider's own price currency is admitted.
//   - Staking rewards are settled for every denomination a validator was ever
//     paid in, on every delegation change by every delegator. One donation to the
//     rewards pool, or fees paid in vouchers, would price all of them out of the
//     free gas cap, revocation included.
//
// An incoming transfer this refuses goes back to its sender by the IBC error
// acknowledgement. Nothing already inside is trapped: a pool may pay any address,
// and the fee collector may still pay distribution. That last one is not a
// nicety. Distribution empties the collector in BeginBlock, so refusing a voucher
// collected before the upgrade would halt the chain.
func (k Keeper) VoucherSendRestriction(
	ctx context.Context,
	fromAddr sdk.AccAddress,
	toAddr sdk.AccAddress,
	amount sdk.Coins,
) (sdk.AccAddress, error) {
	var vouchers []string
	for _, coin := range amount {
		if strings.HasPrefix(coin.Denom, "ibc/") {
			vouchers = append(vouchers, coin.Denom)
		}
	}
	if len(vouchers) == 0 {
		return toAddr, nil
	}
	refused := types.NewAddressValidationError(toAddr.String(), "voucher_not_accepted")

	collector := k.accountKeeper.GetModuleAddress(authtypes.FeeCollectorName)
	if toAddr.Equals(collector) {
		return nil, refused
	}
	if toAddr.Equals(k.accountKeeper.GetModuleAddress(distrtypes.ModuleName)) {
		if fromAddr.Equals(collector) {
			return toAddr, nil
		}
		return nil, refused
	}

	providerId, _, found := k.GetProviderPoolAddress(ctx, toAddr.String())
	if !found {
		return toAddr, nil
	}
	// Deletion drains collateral by way of the earnings pool.
	if _, _, pool := k.GetProviderPoolAddress(ctx, fromAddr.String()); pool {
		return toAddr, nil
	}
	provider, _ := k.GetProvider(ctx, providerId)
	for _, denom := range vouchers {
		if denom != provider.Rate.Denom {
			return nil, refused
		}
	}
	return toAddr, nil
}
