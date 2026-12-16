package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	"structs/x/structs/types"
)

// MaxSweepDenoms bounds both caller-selected lookups and extra denominations
// moved, independent of how much dust a third party has sent the account.
const MaxSweepDenoms = 100

type sweepPlan struct {
	coins      sdk.Coins
	incomplete bool
}

func validatePriorities(priority []string) error {
	if len(priority) > MaxSweepDenoms {
		return types.NewParameterValidationError("priorityDenoms", uint64(len(priority)), "too_many")
	}
	seen := make(map[string]bool, len(priority))
	for i, denom := range priority {
		if sdk.ValidateDenom(denom) != nil || seen[denom] {
			return types.NewParameterValidationError("priorityDenoms", uint64(i), "invalid_or_duplicate")
		}
		seen[denom] = true
	}
	return nil
}

// planSweep always includes spendable Alpha and a provider's valid rate.
// Priority selections count against the same budget as automatic selections.
// Reverse bank order puts guild balances ahead of ibc/ vouchers. A single
// lookahead beyond the maximum payout detects overflow without a second scan.
func (k Keeper) planSweep(ctx context.Context, from sdk.AccAddress, rate string, priority []string) (sweepPlan, error) {
	var plan sweepPlan
	if err := validatePriorities(priority); err != nil {
		return plan, err
	}
	locked := k.bankKeeper.LockedCoins(ctx, from)
	seen := make(map[string]bool)
	remaining := MaxSweepDenoms
	add := func(coin sdk.Coin, mandatory bool) {
		if seen[coin.Denom] {
			return
		}
		seen[coin.Denom] = true
		lock := locked.AmountOf(coin.Denom)
		if lock.IsPositive() && coin.Amount.IsPositive() {
			// A locked balance is still held. In particular, never discard
			// the last recovery record for a vesting pool at import.
			plan.incomplete = true
		}
		if !coin.Amount.GT(lock) {
			return
		}
		if !mandatory {
			if remaining == 0 {
				plan.incomplete = true
				return
			}
			remaining--
		}
		plan.coins = append(plan.coins, coin.SubAmount(lock))
	}
	for _, denom := range []string{"ualpha", rate} {
		// A malformed legacy rate must never reach bank.GetBalance.
		if !seen[denom] && sdk.ValidateDenom(denom) == nil {
			add(k.bankKeeper.GetBalance(ctx, from, denom), true)
		}
	}
	for _, denom := range priority {
		if !seen[denom] {
			add(k.bankKeeper.GetBalance(ctx, from, denom), false)
		}
	}
	page, err := k.bankKeeper.AllBalances(ctx, &banktypes.QueryAllBalancesRequest{
		Address: from.String(), Pagination: &query.PageRequest{Limit: MaxSweepDenoms + 3, Reverse: true},
	})
	if err != nil {
		return sweepPlan{}, err
	}
	for _, coin := range page.Balances {
		add(coin, false)
	}
	// Locked balances can consume the page. Report unexamined balances
	// conservatively instead of scanning farther at someone else's expense.
	if page.Pagination != nil && len(page.Pagination.NextKey) != 0 {
		plan.incomplete = true
	}
	plan.coins = plan.coins.Sort()
	return plan, nil
}

func (k Keeper) paySweep(ctx context.Context, plan sweepPlan, from, to sdk.AccAddress, operation, providerID string) error {
	// Preserve the bank transfer event on an empty settlement-only
	// withdrawal or address sweep. Do not pay an empty recovery pool.
	if providerID == "" || operation == "withdraw" || !plan.coins.IsZero() {
		if err := k.bankKeeper.SendCoins(ctx, from, to, plan.coins); err != nil {
			return err
		}
	}
	if plan.incomplete {
		return sdk.UnwrapSDKContext(ctx).EventManager().EmitTypedEvent(&types.EventSweepIncomplete{
			Operation: operation, Source: from.String(), Destination: to.String(), ProviderId: providerID,
		})
	}
	return nil
}

func (k Keeper) sweepAddress(ctx context.Context, from, vault sdk.AccAddress, operation string, priority []string) error {
	plan, err := k.planSweep(ctx, from, "", priority)
	if err != nil {
		return err
	}
	return k.paySweep(ctx, plan, from, vault, operation, "")
}
