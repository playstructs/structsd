package app_test

import (
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
	"structs/app"
)

func TestRedelegationPenaltyAcrossEntriesAndRestart(t *testing.T) {
	home := t.TempDir()
	open := func() dbm.DB {
		db, err := dbm.NewDB("application", dbm.GoLevelDBBackend, home)
		require.NoError(t, err)
		return db
	}
	b, ctx := setupReactorAppGenesisWithDB(t, 2, true, open())
	start := ctx.BlockTime()
	commit := func(height int64) {
		_, err := b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Time: start.Add(time.Duration(height-1) * time.Second)})
		require.NoError(t, err)
		_, err = b.Commit()
		require.NoError(t, err)
		ctx = b.NewUncachedContext(false, ctx.BlockHeader()).WithBlockHeight(height + 1).WithBlockTime(start.Add(time.Duration(height) * time.Second))
	}
	reopen := func() {
		id := b.LastCommitID()
		require.NoError(t, b.Close())
		var err error
		b, err = app.New(log.NewNopLogger(), open(), nil, true, sim.AppOptionsMap{flags.FlagHome: home}, baseapp.SetChainID(jailGateChainID))
		require.NoError(t, err)
		require.Equal(t, id, b.LastCommitID())
		ctx = b.NewUncachedContext(false, ctx.BlockHeader())
	}
	validators, err := b.StakingKeeper.GetLastValidators(ctx)
	require.NoError(t, err)
	src, err := sdk.ValAddressFromBech32(validators[0].OperatorAddress)
	require.NoError(t, err)
	dst, err := sdk.ValAddressFromBech32(validators[1].OperatorAddress)
	require.NoError(t, err)
	denom, err := b.StakingKeeper.BondDenom(ctx)
	require.NoError(t, err)
	owner, _, _ := newTransferPlayer(t, b, ctx)
	server := stakingkeeper.NewMsgServerImpl(b.StakingKeeper)
	delegate(t, b, ctx, server, denom, owner, src, math.NewInt(3_000_000))
	for i, withdrawal := range []int64{110_000, 20_000} {
		_, err = server.BeginRedelegate(ctx, stakingtypes.NewMsgBeginRedelegate(owner.String(), src.String(), dst.String(), sdk.NewInt64Coin(denom, 1_000_000)))
		require.NoError(t, err)
		_, err = server.Undelegate(ctx, stakingtypes.NewMsgUndelegate(owner.String(), dst.String(), sdk.NewInt64Coin(denom, withdrawal)))
		require.NoError(t, err)
		commit(int64(i + 1))
	}
	reopen()
	row, err := b.StakingKeeper.GetRedelegation(ctx, owner, src, dst)
	require.NoError(t, err)
	require.Len(t, row.Entries, 2)
	pending, err := b.StakingKeeper.GetUnbondingDelegation(ctx, owner, dst)
	require.NoError(t, err)
	require.Len(t, pending.Entries, 2)
	supply := b.BankKeeper.GetSupply(ctx, denom).Amount
	pool := func(name string) math.Int {
		return b.BankKeeper.GetBalance(ctx, b.AccountKeeper.GetModuleAddress(name), denom).Amount
	}
	bonded, unbonded := pool(stakingtypes.BondedPoolName), pool(stakingtypes.NotBondedPoolName)
	factor := math.LegacyNewDecWithPrec(1, 1)
	// A later infraction cannot consume the older pending balance.
	preview, _ := ctx.CacheContext()
	nominal, err := b.StakingPenalties.SlashRedelegation(preview, row, 2, factor)
	require.NoError(t, err)
	require.Equal(t, int64(100_000), nominal.Int64())
	previewPending, err := b.StakingKeeper.GetUnbondingDelegation(preview, owner, dst)
	require.NoError(t, err)
	require.Equal(t, int64(110_000), previewPending.Entries[0].Balance.Int64())
	require.True(t, previewPending.Entries[1].Balance.IsZero())
	require.Equal(t, nominal, supply.Sub(b.BankKeeper.GetSupply(preview, denom).Amount))

	nominal, err = b.StakingPenalties.SlashRedelegation(ctx, row, 1, factor)
	require.NoError(t, err)
	require.Equal(t, int64(200_000), nominal.Int64())
	commit(3)
	reopen()
	defer b.Close()
	require.Equal(t, nominal, supply.Sub(b.BankKeeper.GetSupply(ctx, denom).Amount))
	require.Equal(t, int64(70_000), bonded.Sub(pool(stakingtypes.BondedPoolName)).Int64())
	require.Equal(t, int64(130_000), unbonded.Sub(pool(stakingtypes.NotBondedPoolName)).Int64())
	pending, err = b.StakingKeeper.GetUnbondingDelegation(ctx, owner, dst)
	require.NoError(t, err)
	for _, entry := range pending.Entries {
		require.True(t, entry.Balance.IsZero())
	}
	active, err := b.StakingKeeper.GetDelegation(ctx, owner, dst)
	require.NoError(t, err)
	validator, err := b.StakingKeeper.GetValidator(ctx, dst)
	require.NoError(t, err)
	require.Equal(t, math.NewInt(1_800_000), validator.TokensFromShares(active.Shares).TruncateInt())
	requireStakingAndDistributionHealthy(t, b, ctx)
}
