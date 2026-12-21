package v0_24_0

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// MigrateValidatorUnbondingIDs retires completed validator references left on
// legacy rows. SDK v0.53.9 persists the unbonded validator before clearing its
// IDs in memory. Rebonding can also cancel a queue entry without clearing IDs.
// On chains that once restarted without the sequence, those IDs can overlap
// other operations. Keep the sequence and every pending or held operation.
func MigrateValidatorUnbondingIDs(ctx sdk.Context, k *stakingkeeper.Keeper) error {
	validators, err := k.GetAllValidators(ctx)
	if err != nil {
		return err
	}
	// Use the validators' store order for writes. A nil action means no
	// remaining operation has claimed the old index.
	var retired []uint64
	var changed []stakingtypes.Validator
	restore := make(map[uint64]func() error)
	for i := range validators {
		v := &validators[i]
		if len(v.UnbondingIds) == 0 || (!v.IsBonded() && !v.IsUnbonded()) ||
			v.UnbondingOnHoldRefCount != 0 || v.UnbondingTime.After(ctx.BlockTime()) {
			continue
		}
		for _, id := range v.UnbondingIds {
			if _, seen := restore[id]; !seen {
				retired = append(retired, id)
				restore[id] = nil
			}
		}
		v.UnbondingIds = nil
		changed = append(changed, *v)
	}
	if len(retired) == 0 {
		return nil
	}

	// Validator, delegation and redelegation IDs share one reverse index.
	// Look at the primary rows since the previous holder of a reused ID may
	// have overwritten or deleted its index. Reject ambiguous live claims.
	var conflict error
	claim := func(id uint64, set func() error) bool {
		if current, affected := restore[id]; affected {
			if current != nil {
				conflict = fmt.Errorf("multiple live staking operations claim ID %d", id)
				return true
			}
			restore[id] = set
		}
		return false
	}
	for _, v := range validators {
		for _, id := range v.UnbondingIds {
			if claim(id, func() error { return k.SetValidatorByUnbondingID(ctx, v, id) }) {
				return conflict
			}
		}
	}
	if err := k.IterateUnbondingDelegations(ctx, func(_ int64, u stakingtypes.UnbondingDelegation) bool {
		for _, e := range u.Entries {
			if claim(e.UnbondingId, func() error { return k.SetUnbondingDelegationByUnbondingID(ctx, u, e.UnbondingId) }) {
				return true
			}
		}
		return false
	}); err != nil {
		return err
	}
	if conflict != nil {
		return conflict
	}
	if err := k.IterateRedelegations(ctx, func(_ int64, r stakingtypes.Redelegation) bool {
		for _, e := range r.Entries {
			if claim(e.UnbondingId, func() error { return k.SetRedelegationByUnbondingID(ctx, r, e.UnbondingId) }) {
				return true
			}
		}
		return false
	}); err != nil {
		return err
	}
	if conflict != nil {
		return conflict
	}

	for _, v := range changed {
		if err := k.SetValidator(ctx, v); err != nil {
			return err
		}
	}
	for _, id := range retired {
		if set := restore[id]; set != nil {
			if err := set(); err != nil {
				return err
			}
		} else if err := k.DeleteUnbondingIndex(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
