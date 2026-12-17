package app_test

import (
	"fmt"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
)

// Keep the complete cap matrix mandatory on the application's slashing path.
func TestReproduceSDKRedelegationSlashOvercharge(t *testing.T) {
	for _, fullSourceSlash := range []bool{false, true} {
		for _, pendingAmount := range []int64{0, 1, 30000, 100000, 150000} {
			for _, priorDestinationSlash := range []bool{false, true} {
				t.Run(fmt.Sprintf("source_infraction=%t/pending=%d/prior_destination_slash=%t", fullSourceSlash, pendingAmount, priorDestinationSlash), func(t *testing.T) {
					bApp, ctx := setupJailGateAppWithValidators(t, 2)
					validators, err := bApp.StakingKeeper.GetLastValidators(ctx)
					require.NoError(t, err)
					source, err := sdk.ValAddressFromBech32(validators[0].OperatorAddress)
					require.NoError(t, err)
					destination, err := sdk.ValAddressFromBech32(validators[1].OperatorAddress)
					require.NoError(t, err)
					denom, err := bApp.StakingKeeper.BondDenom(ctx)
					require.NoError(t, err)
					primary, _, _ := newTransferPlayer(t, bApp, ctx)
					server := stakingkeeper.NewMsgServerImpl(bApp.StakingKeeper)
					delegate(t, bApp, ctx, server, denom, primary, source, math.NewInt(2000000))
					historicalSource, err := bApp.StakingKeeper.GetValidator(ctx, source)
					require.NoError(t, err)
					historicalPower := historicalSource.GetConsensusPower(bApp.StakingKeeper.PowerReduction(ctx))
					_, err = server.BeginRedelegate(ctx, stakingtypes.NewMsgBeginRedelegate(primary.String(), source.String(), destination.String(), sdk.NewInt64Coin(denom, 1000000)))
					require.NoError(t, err)
					if pendingAmount != 0 {
						_, err = server.Undelegate(ctx, stakingtypes.NewMsgUndelegate(primary.String(), destination.String(), sdk.NewInt64Coin(denom, pendingAmount)))
						require.NoError(t, err)
					}

					delegator := primary
					factor := math.LegacyNewDecWithPrec(1, 1)
					if priorDestinationSlash {
						validator, err := bApp.StakingKeeper.GetValidator(ctx, destination)
						require.NoError(t, err)
						consensus, err := validator.GetConsAddr()
						require.NoError(t, err)
						// A current-height infraction reaches active stake, not the
						// pending withdrawals. This changes the real share price.
						_, err = bApp.StakingPenalties.Slash(ctx, consensus, ctx.BlockHeight(), validator.GetConsensusPower(bApp.StakingKeeper.PowerReduction(ctx)), factor)
						require.NoError(t, err)
					}
					row, err := bApp.StakingKeeper.GetRedelegation(ctx, delegator, source, destination)
					require.NoError(t, err)
					require.Len(t, row.Entries, 1)
					before, err := bApp.StakingKeeper.GetDelegation(ctx, delegator, destination)
					require.NoError(t, err)
					dst, err := bApp.StakingKeeper.GetValidator(ctx, destination)
					require.NoError(t, err)
					originalShareCap := factor.Mul(row.Entries[0].SharesDst)
					if originalShareCap.GT(before.Shares) {
						originalShareCap = before.Shares
					}
					_, originalTokenCap := dst.RemoveDelShares(originalShareCap)
					pendingPaid := min(pendingAmount, int64(100000))
					activeLimit := math.MinInt(math.NewInt(100000-pendingPaid), originalTokenCap)
					beforeSupply := bApp.BankKeeper.GetSupply(ctx, denom).Amount
					beforeLiquid := bApp.BankKeeper.GetAllBalances(ctx, delegator)
					src, err := bApp.StakingKeeper.GetValidator(ctx, source)
					require.NoError(t, err)
					sourceBurn := math.ZeroInt()
					if fullSourceSlash {
						// The historical source infraction must discover the native
						// redelegation through its index, collect the pending/active
						// destination penalty, and deduct only the remainder at source.
						consensus, err := src.GetConsAddr()
						require.NoError(t, err)
						ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 1)
						err = bApp.SlashingKeeper.SlashWithInfractionReason(ctx, consensus, factor, historicalPower, row.Entries[0].CreationHeight, stakingtypes.Infraction_INFRACTION_DOWNTIME)
						require.NoError(t, err)
						wantedTotal := factor.MulInt(bApp.StakingKeeper.TokensFromConsensusPower(ctx, historicalPower)).TruncateInt()
						sourceBurn = wantedTotal.SubRaw(100000)
						afterSource, err := bApp.StakingKeeper.GetValidator(ctx, source)
						require.NoError(t, err)
						require.Equal(t, src.Tokens.Sub(sourceBurn), afterSource.Tokens)
					} else {
						nominal, err := bApp.StakingPenalties.SlashRedelegation(ctx, row, row.Entries[0].CreationHeight, factor)
						require.NoError(t, err)
						require.Equal(t, int64(100000), nominal.Int64())
					}
					burned := beforeSupply.Sub(bApp.BankKeeper.GetSupply(ctx, denom).Amount).Sub(sourceBurn)
					activeBurn := burned.SubRaw(pendingPaid)
					require.True(t, activeBurn.Equal(activeLimit), "pending=%d total burn=%s active limit=%s actual active burn=%s", pendingPaid, burned, activeLimit, activeBurn)

					after, err := bApp.StakingKeeper.GetDelegation(ctx, delegator, destination)
					require.NoError(t, err)
					require.True(t, before.Shares.Sub(after.Shares).LTE(originalShareCap), "a lower share price must not increase the native share penalty")
					require.Equal(t, beforeLiquid, bApp.BankKeeper.GetAllBalances(ctx, delegator))
					if pendingAmount != 0 {
						ubd, err := bApp.StakingKeeper.GetUnbondingDelegation(ctx, delegator, destination)
						require.NoError(t, err)
						require.Equal(t, pendingAmount-pendingPaid, ubd.Entries[0].Balance.Int64())
					}
					requireStakingAndDistributionHealthy(t, bApp, ctx)
				})
			}
		}
	}
}
