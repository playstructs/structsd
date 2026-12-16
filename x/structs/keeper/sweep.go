package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// MaxSweepDenoms bounds how many denominations one sweep moves beyond those it
// names. Anyone can send an address any number of IBC vouchers, so a sweep of
// everything has a cost a stranger chooses, and past the free gas cap that is a
// revocation or a payout somebody else can block.
const MaxSweepDenoms = 100

// sweepableCoins returns what a bounded sweep of from should move: the named
// denominations, then up to MaxSweepDenoms others. Balances are stored in denomination
// order, which puts every "ibc/" voucher ahead of "ualpha" and "uguild.", so the
// page is read in reverse. Otherwise worthless vouchers would fill the limit and
// leave guild tokens behind.
func (k Keeper) sweepableCoins(ctx context.Context, from sdk.AccAddress, first ...string) (sdk.Coins, error) {
	seen := make(map[string]bool, len(first))
	var held []sdk.Coin
	for _, denom := range first {
		// Legacy provider rates can name a denomination the bank panics on.
		if !seen[denom] && sdk.ValidateDenom(denom) == nil {
			seen[denom] = true
			held = append(held, k.bankKeeper.GetBalance(ctx, from, denom))
		}
	}
	page, err := k.bankKeeper.AllBalances(ctx, &banktypes.QueryAllBalancesRequest{
		Address: from.String(), Pagination: &query.PageRequest{Limit: MaxSweepDenoms, Reverse: true},
	})
	if err != nil {
		return nil, err
	}
	for _, coin := range page.Balances {
		if !seen[coin.Denom] {
			held = append(held, coin)
		}
	}

	// Vesting can lock more than the account still holds, so compare first.
	locked := k.bankKeeper.LockedCoins(ctx, from)
	var coins sdk.Coins
	for _, coin := range held {
		if lock := locked.AmountOf(coin.Denom); coin.Amount.GT(lock) {
			coins = append(coins, coin.SubAmount(lock))
		}
	}
	return coins.Sort(), nil
}

// sweepAddress moves a player address's Alpha and up to MaxSweepDenoms other
// balances to its vault. Whatever is left stays where it was, under the same key.
func (k Keeper) sweepAddress(ctx context.Context, from, vault sdk.AccAddress) error {
	coins, err := k.sweepableCoins(ctx, from, "ualpha")
	if err != nil {
		return err
	}
	return k.bankKeeper.SendCoins(ctx, from, vault, coins)
}
