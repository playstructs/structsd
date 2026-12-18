package app_test

import (
	"context"
	"strings"
	"testing"

	"cosmossdk.io/collections"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/types"
)

// Recreate the legacy records through the SDK's indexed collections. Keep all
// current send restrictions in place, including the empty recipient guard.
func seedEmptyRecipient(t *testing.T, b *app.App, ctx sdk.Context, number, sequence uint64, coins sdk.Coins) {
	t.Helper()
	empty := sdk.AccAddress{}
	b.AccountKeeper.SetAccount(ctx, authtypes.NewBaseAccount(empty, nil, number, sequence))
	bank := b.BankKeeper.(bankkeeper.BaseKeeper)
	for _, c := range coins {
		require.NoError(t, bank.Balances.Set(ctx, collections.Join(empty, c.Denom), c.Amount))
		require.NoError(t, bank.Supply.Set(ctx, c.Denom, bank.GetSupply(ctx, c.Denom).Amount.Add(c.Amount)))
	}
}

func applyEmptyRecipientUpgrade(b *app.App, ctx sdk.Context) error {
	keepers := delegationUpgradeKeepers(b)
	keepers.CircuitKeeper = &b.CircuitBreakerKeeper
	handler := v24.CreateUpgradeHandler(b.ModuleManager, b.Configurator(), keepers)
	_, err := handler(ctx, upgradetypes.Plan{Name: v24.UpgradeName}, b.ModuleManager.GetVersionMap())
	return err
}

func TestV24EmptyRecipientBurn(t *testing.T) {
	for _, tc := range []string{"original", "mixed", "account only", "balances only", "absent"} {
		t.Run(tc, func(t *testing.T) {
			b, ctx := setupJailGateApp(t)
			// A module balance and an all-zero, nonempty address are real
			// balances. Both must survive the burn byte for byte.
			module := types.ModuleName
			require.NoError(t, b.BankKeeper.MintCoins(ctx, module, sdk.NewCoins(
				sdk.NewInt64Coin("ualpha", 91_000_000), sdk.NewInt64Coin("uother", 9))))
			zero := sdk.AccAddress(make([]byte, 20))
			require.NoError(t, b.BankKeeper.SendCoinsFromModuleToAccount(ctx, module, zero,
				sdk.NewCoins(sdk.NewInt64Coin("ualpha", 123))))
			require.NoError(t, b.AccountKeeper.AccountNumber.Set(ctx, 2000))
			baseline := bankAndAuthStateRows(b, ctx)
			number := uint64(1543)
			coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 90_000_000))
			switch tc {
			case "mixed":
				number = 1789
				coins = sdk.NewCoins(sdk.NewInt64Coin("ualpha", 47), sdk.NewInt64Coin("uother", 19),
					sdk.NewInt64Coin("uguild.0-1", 11), sdk.NewInt64Coin("ibc/"+strings.Repeat("B", 64), 7))
			case "account only", "absent":
				coins = nil
			}
			if tc != "absent" {
				seedEmptyRecipient(t, b, ctx, number, 0, coins)
				if tc == "balances only" {
					require.NoError(t, b.AccountKeeper.Accounts.Remove(ctx, sdk.AccAddress{}))
				}
			}
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			for range 2 {
				require.NoError(t, applyEmptyRecipientUpgrade(b, ctx))
				require.False(t, b.AccountKeeper.HasAccount(ctx, sdk.AccAddress{}))
				_, err := b.AccountKeeper.Accounts.Indexes.Number.MatchExact(ctx, number)
				require.ErrorIs(t, err, collections.ErrNotFound)
				require.Equal(t, baseline, bankAndAuthStateRows(b, ctx))
			}
			var burns int
			for _, event := range ctx.EventManager().Events() {
				if event.Type == banktypes.EventTypeCoinBurn {
					burns++
				}
			}
			require.Equal(t, len(coins), burns)
		})
	}
}

func TestV24EmptyRecipientGuardAndRollback(t *testing.T) {
	for _, tc := range []string{"sequence", "mismatched address", "undersupply", "redirect"} {
		t.Run(tc, func(t *testing.T) {
			b, ctx := setupJailGateApp(t)
			coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 101), sdk.NewInt64Coin("uother", 29))
			seedEmptyRecipient(t, b, ctx, 1200, 0, coins)
			switch tc {
			case "sequence":
				b.AccountKeeper.SetAccount(ctx, authtypes.NewBaseAccount(nil, nil, 1200, 1))
			case "mismatched address":
				acc := &authtypes.BaseAccount{Address: "bad-address", AccountNumber: 1200}
				require.NoError(t, b.AccountKeeper.Accounts.Set(ctx, sdk.AccAddress{}, acc))
			case "undersupply":
				// The failure in the second denomination must roll back the first.
				require.NoError(t, b.BankKeeper.(bankkeeper.BaseKeeper).Supply.Remove(ctx, "uother"))
			case "redirect":
				// A successful send must not allow another account to take the
				// funds while the module pays for the burn.
				require.NoError(t, b.BankKeeper.MintCoins(ctx, types.ModuleName, coins))
				other, _, _ := newTransferPlayer(t, b, ctx)
				b.BankKeeper.AppendSendRestriction(func(context.Context, sdk.AccAddress, sdk.AccAddress, sdk.Coins) (sdk.AccAddress, error) {
					return other, nil
				})
			}
			before := bankAndAuthStateRows(b, ctx)
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			require.ErrorContains(t, applyEmptyRecipientUpgrade(b, ctx), "empty")
			require.Empty(t, ctx.EventManager().Events())
			require.Equal(t, before, bankAndAuthStateRows(b, ctx))
		})
	}
}
