package app_test

import (
	"testing"

	"cosmossdk.io/core/comet"
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
)

// Enter through the missed-signature tracker. An incorrect keeper binding
// burns 130,000 instead of 100,000 on the destination in the first case.
func TestDowntimeRedelegationPenalty(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		mature, holdMove, holdWithdrawal bool
		pendingPaid, activePaid          int64
	}{
		{"in flight", false, false, false, 30_000, 70_000},
		{"both mature", true, false, false, 0, 0},
		{"only withdrawal held", true, false, true, 0, 0},
		{"only move held", true, true, false, 0, 100_000},
		{"both held", true, true, true, 30_000, 70_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, ctx := setupJailGateApp(t)
			k := b.StakingKeeper
			denom, err := k.BondDenom(ctx)
			require.NoError(t, err)
			server := stakingkeeper.NewMsgServerImpl(k)
			src := createRedelegationValidator(t, b, ctx, server, denom, "source")
			dst := createRedelegationValidator(t, b, ctx, server, denom, "destination")
			owner, _, _ := newTransferPlayer(t, b, ctx)
			delegate(t, b, ctx, server, denom, owner, src, math.NewInt(2_000_000))
			_, err = k.ApplyAndReturnValidatorSetUpdates(ctx)
			require.NoError(t, err)
			params, err := b.SlashingKeeper.GetParams(ctx)
			require.NoError(t, err)
			params.SignedBlocksWindow = 2
			params.MinSignedPerWindow = math.LegacyOneDec()
			params.SlashFractionDowntime = math.LegacyNewDecWithPrec(1, 1)
			require.NoError(t, b.SlashingKeeper.SetParams(ctx, params))
			historical, err := k.GetValidator(ctx, src)
			require.NoError(t, err)
			addr, err := historical.GetConsAddr()
			require.NoError(t, err)
			power := historical.GetConsensusPower(k.PowerReduction(ctx))
			require.Equal(t, int64(12), power)
			// At height 10 the tracker applies the penalty to distribution
			// height 8, exactly when the move and withdrawal started.
			ctx = ctx.WithBlockHeight(8)
			_, err = server.BeginRedelegate(ctx, stakingtypes.NewMsgBeginRedelegate(owner.String(), src.String(), dst.String(), sdk.NewInt64Coin(denom, 1_000_000)))
			require.NoError(t, err)
			_, err = server.Undelegate(ctx, stakingtypes.NewMsgUndelegate(owner.String(), dst.String(), sdk.NewInt64Coin(denom, 30_000)))
			require.NoError(t, err)
			move, err := k.GetRedelegation(ctx, owner, src, dst)
			require.NoError(t, err)
			pending, err := k.GetUnbondingDelegation(ctx, owner, dst)
			require.NoError(t, err)
			require.Equal(t, move.Entries[0].CompletionTime, pending.Entries[0].CompletionTime)
			if tc.holdMove {
				require.NoError(t, k.PutUnbondingOnHold(ctx, move.Entries[0].UnbondingId))
			}
			if tc.holdWithdrawal {
				require.NoError(t, k.PutUnbondingOnHold(ctx, pending.Entries[0].UnbondingId))
			}
			if tc.mature {
				ctx = ctx.WithBlockTime(move.Entries[0].CompletionTime)
			}
			before := b.BankKeeper.GetSupply(ctx, denom).Amount
			ctx = ctx.WithBlockHeight(10)
			require.NoError(t, b.SlashingKeeper.HandleValidatorSignature(ctx, addr, power, comet.BlockIDFlagAbsent))
			source, err := k.GetValidator(ctx, src)
			require.NoError(t, err)
			require.True(t, source.IsJailed())
			destination, err := k.GetValidator(ctx, dst)
			require.NoError(t, err)
			pending, err = k.GetUnbondingDelegation(ctx, owner, dst)
			require.NoError(t, err)
			require.Equal(t, 30_000-tc.pendingPaid, pending.Entries[0].Balance.Int64())
			require.Equal(t, 10_970_000-tc.activePaid, destination.Tokens.Int64())
			require.Equal(t, 11_000_000-(1_200_000-tc.pendingPaid-tc.activePaid), source.Tokens.Int64())
			require.Equal(t, int64(1_200_000), before.Sub(b.BankKeeper.GetSupply(ctx, denom).Amount).Int64())
			requireStakingAndDistributionHealthy(t, b, ctx)
		})
	}
}
