package v0_24_0

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"structs/app/upgrades"
	"structs/x/structs/types"
)

// Legacy sends could credit a zero-length address before recipient validation.
// Burn its actual balances once in the upgrade cache. A nonempty address made
// entirely of zero bytes is a different key and remains a valid recipient.
func burnEmptyAddress(ctx sdk.Context, keepers *upgrades.Keepers) error {
	empty := sdk.AccAddress{}
	auth, bank := keepers.AccountKeeper, keepers.BankKeeper
	account := auth.GetAccount(ctx, empty)
	if account != nil {
		// GetAddress also returns nil on decoding errors. Check the stored
		// address and its number index before removing either one.
		base, ok := account.(*authtypes.BaseAccount)
		if !ok || base.Address != "" || base.Sequence != 0 || base.PubKey != nil {
			return fmt.Errorf("v0.24.0: unexpected auth record at empty address")
		}
		address, err := auth.Accounts.Indexes.Number.MatchExact(ctx, base.AccountNumber)
		if err != nil || len(address) != 0 {
			return fmt.Errorf("v0.24.0: inconsistent account number index for empty address")
		}
	}

	// Close the address-scoped iterator before changing balances. Process one
	// denomination at a time so only the affected module balances are read.
	var balances sdk.Coins
	bank.IterateAccountBalances(ctx, empty, func(coin sdk.Coin) bool {
		balances = append(balances, coin)
		return false
	})
	module := auth.GetModuleAddress(types.ModuleName)
	for _, coin := range balances {
		supply := bank.GetSupply(ctx, coin.Denom)
		if !coin.IsPositive() || supply.IsLT(coin) {
			return fmt.Errorf("v0.24.0: invalid empty address burn of %s against supply %s", coin, supply)
		}
		amount := sdk.NewCoins(coin)
		before := bank.GetBalance(ctx, module, coin.Denom)
		if err := bank.SendCoinsFromAccountToModule(ctx, empty, types.ModuleName, amount); err != nil {
			return fmt.Errorf("v0.24.0: collect empty address balance: %w", err)
		}
		if err := bank.BurnCoins(ctx, types.ModuleName, amount); err != nil {
			return fmt.Errorf("v0.24.0: burn empty address balance: %w", err)
		}
		remaining := supply.Sub(coin)
		if !before.Equal(bank.GetBalance(ctx, module, coin.Denom)) ||
			!remaining.Equal(bank.GetSupply(ctx, coin.Denom)) || !bank.GetBalance(ctx, empty, coin.Denom).IsZero() {
			return fmt.Errorf("v0.24.0: empty address burn failed reconciliation for %s", coin.Denom)
		}
	}
	if account != nil {
		// Remove the number index with the account. Never rewind the allocator.
		return auth.Accounts.Remove(ctx, empty)
	}
	return nil
}
