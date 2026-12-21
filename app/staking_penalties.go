// Historical slash accounting adapted from Cosmos SDK v0.53.9
// x/staking/keeper/slash.go (Apache-2.0). Structs v0.24.0 caps the active
// component of each redelegation after pending withdrawals have paid.
package app

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"cosmossdk.io/depinject"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// Only x/slashing (including evidence and downtime) needs this adapter.
// Keep the ordinary staking keeper for messages, hooks, queries and migrations.
type StakingPenalties struct {
	slashingtypes.StakingKeeper
	staking *stakingkeeper.Keeper
	bank    bankkeeper.Keeper
}

func ProvideStakingPenalties(sk *stakingkeeper.Keeper, bank bankkeeper.Keeper) StakingPenalties {
	return StakingPenalties{StakingKeeper: sk, staking: sk, bank: bank}
}

func stakingPenaltyConfig() depinject.Config {
	return depinject.Configs(
		depinject.Provide(ProvideStakingPenalties),
		depinject.BindInterfaceInModule(slashingtypes.ModuleName,
			"github.com/cosmos/cosmos-sdk/x/slashing/types/types.StakingKeeper", "structs/app/app.StakingPenalties"),
	)
}

func (p StakingPenalties) SlashWithInfractionReason(ctx context.Context, addr sdk.ConsAddress, height, power int64, factor math.LegacyDec, _ stakingtypes.Infraction) (math.Int, error) {
	return p.Slash(ctx, addr, height, power, factor)
}

func (p StakingPenalties) burn(ctx context.Context, pool string, amount math.Int) error {
	if !amount.IsPositive() {
		return nil
	}
	denom, err := p.staking.BondDenom(ctx)
	if err != nil {
		return err
	}
	return p.bank.BurnCoins(ctx, pool, sdk.NewCoins(sdk.NewCoin(denom, amount)))
}

// The SDK's Slash calls its own concrete SlashRedelegation method. Keep
// historical dispatch here so the corrected calculation is actually used.
// Like the SDK, return the source validator's burn for the slash event.
func (p StakingPenalties) Slash(ctx context.Context, addr sdk.ConsAddress, height, power int64, factor math.LegacyDec) (math.Int, error) {
	k := p.staking
	if height >= sdk.UnwrapSDKContext(ctx).BlockHeight() || factor.IsNegative() {
		// No historical entries are eligible. Preserve SDK validation too.
		return k.Slash(ctx, addr, height, power, factor)
	}
	validator, err := k.GetValidatorByConsAddr(ctx, addr)
	if errors.Is(err, stakingtypes.ErrNoValidatorFound) {
		k.Logger(ctx).Error("ignored attempt to slash a nonexistent validator", "validator", addr.String())
		return math.ZeroInt(), nil
	}
	if err != nil {
		return math.ZeroInt(), err
	}
	if validator.IsUnbonded() {
		return math.ZeroInt(), fmt.Errorf("should not be slashing unbonded validator: %s", validator.GetOperator())
	}
	operator, err := k.ValidatorAddressCodec().StringToBytes(validator.GetOperator())
	if err != nil {
		return math.ZeroInt(), err
	}
	if err := k.Hooks().BeforeValidatorModified(ctx, operator); err != nil {
		k.Logger(ctx).Error("failed to call before validator modified hook", "error", err)
	}
	remaining := factor.MulInt(k.TokensFromConsensusPower(ctx, power)).TruncateInt()
	pending, err := k.GetUnbondingDelegationsFromValidator(ctx, operator)
	if err != nil {
		return math.ZeroInt(), err
	}
	for _, row := range pending {
		nominal, err := k.SlashUnbondingDelegation(ctx, row, height, factor)
		if err != nil {
			return math.ZeroInt(), err
		}
		remaining = remaining.Sub(nominal)
	}
	moved, err := k.GetRedelegationsFromSrcValidator(ctx, operator)
	if err != nil {
		return math.ZeroInt(), err
	}
	for _, row := range moved {
		nominal, err := p.SlashRedelegation(ctx, row, height, factor)
		if err != nil {
			return math.ZeroInt(), err
		}
		remaining = remaining.Sub(nominal)
	}
	amount := math.MaxInt(math.ZeroInt(), math.MinInt(remaining, validator.Tokens))
	if amount.IsZero() {
		return amount, nil
	}
	effective := math.LegacyNewDecFromInt(amount).QuoRoundUp(math.LegacyNewDecFromInt(validator.Tokens))
	if err := k.Hooks().BeforeValidatorSlashed(ctx, operator, effective); err != nil {
		k.Logger(ctx).Error("failed to call before validator slashed hook", "error", err)
	}
	validator, err = k.RemoveValidatorTokens(ctx, validator, amount)
	if err != nil {
		return math.ZeroInt(), err
	}
	pool := stakingtypes.NotBondedPoolName
	if validator.IsBonded() {
		pool = stakingtypes.BondedPoolName
	}
	if err := p.burn(ctx, pool, amount); err != nil {
		return math.ZeroInt(), err
	}
	return amount, nil
}

// SlashRedelegation returns the nominal penalty even when earlier losses
// prevent full collection. Charging the shortfall to the source would shift
// it to the other delegators.
func (p StakingPenalties) SlashRedelegation(ctx context.Context, row stakingtypes.Redelegation, height int64, factor math.LegacyDec) (math.Int, error) {
	k := p.staking
	now := sdk.UnwrapSDKContext(ctx).BlockHeader().Time
	dst, err := sdk.ValAddressFromBech32(row.ValidatorDstAddress)
	if err != nil {
		return math.ZeroInt(), err
	}
	owner, err := sdk.AccAddressFromBech32(row.DelegatorAddress)
	if err != nil {
		return math.ZeroInt(), err
	}
	pending, err := k.GetUnbondingDelegation(ctx, owner, dst)
	if err != nil && !errors.Is(err, stakingtypes.ErrNoUnbondingDelegation) {
		return math.ZeroInt(), err
	}
	total, bonded, unbonded := math.ZeroInt(), math.ZeroInt(), math.ZeroInt()
	for _, entry := range row.Entries {
		if entry.CreationHeight < height || (entry.IsMature(now) && !entry.OnHold()) {
			continue
		}
		due := factor.MulInt(entry.InitialBalance).TruncateInt()
		total = total.Add(due)
		paid := math.ZeroInt()
		for i := range pending.Entries {
			u := &pending.Entries[i]
			if due.IsZero() {
				break
			}
			if u.CreationHeight < height || (u.IsMature(now) && !u.OnHold()) {
				continue
			}
			take := math.MinInt(due, u.Balance)
			u.Balance = u.Balance.Sub(take)
			due = due.Sub(take)
			paid = paid.Add(take)
		}
		if paid.IsPositive() {
			// Delegation hooks must see the reduced pending balance.
			if err := k.SetUnbondingDelegation(ctx, pending); err != nil {
				return math.ZeroInt(), err
			}
			unbonded = unbonded.Add(paid)
		}
		if due.IsZero() {
			continue
		}
		delegation, err := k.GetDelegation(ctx, owner, dst)
		if errors.Is(err, stakingtypes.ErrNoDelegation) {
			continue
		}
		if err != nil {
			return math.ZeroInt(), err
		}
		// Re-read after each Unbond, which changes the exchange rate and
		// may remove the last share of an unbonded validator.
		validator, err := k.GetValidator(ctx, dst)
		if err != nil {
			return math.ZeroInt(), err
		}
		shares := math.LegacyMinDec(factor.Mul(entry.SharesDst), delegation.Shares)
		shares = cappedSlashShares(validator, shares, due)
		if shares.IsZero() {
			continue
		}
		burn, err := k.Unbond(ctx, owner, dst, shares)
		if err != nil {
			return math.ZeroInt(), err
		}
		if burn.GT(due) {
			// cappedSlashShares prevents this. Unbond has already removed the
			// tokens, so burn them as the SDK would: an error here halts the block.
			k.Logger(ctx).Error("staking burn exceeds remaining redelegation penalty",
				"delegator", owner.String(), "validator", dst.String(), "burn", burn.String(), "due", due.String())
		}
		if validator.IsBonded() {
			bonded = bonded.Add(burn)
		} else {
			unbonded = unbonded.Add(burn)
		}
	}
	if err := p.burn(ctx, stakingtypes.BondedPoolName, bonded); err != nil {
		return math.ZeroInt(), err
	}
	if err := p.burn(ctx, stakingtypes.NotBondedPoolName, unbonded); err != nil {
		return math.ZeroInt(), err
	}
	return total, nil
}

// Preserve the SDK share limit whenever its exact redemption (including
// last-share dust) fits. Otherwise round up to the first 10^-18 share unit
// covering due. If that unit would overpay, take the lower representable
// value. BigInt returns a copy and avoids an intermediate decimal overflow.
func cappedSlashShares(v stakingtypes.Validator, limit math.LegacyDec, due math.Int) math.LegacyDec {
	if due.IsZero() || limit.IsZero() {
		return math.LegacyZeroDec()
	}
	if _, charge := v.RemoveDelShares(limit); charge.LTE(due) {
		return limit
	}
	units := new(big.Int).Mul(v.DelegatorShares.BigInt(), due.BigInt())
	rem := new(big.Int)
	units.QuoRem(units, v.Tokens.BigInt(), rem)
	if rem.Sign() != 0 {
		units.Add(units, big.NewInt(1))
	}
	shares := math.LegacyNewDecFromBigIntWithPrec(units, math.LegacyPrecision)
	if _, charge := v.RemoveDelShares(shares); charge.GT(due) {
		shares = shares.Sub(math.LegacySmallestDec())
	}
	return shares
}
