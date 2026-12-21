package app_test

import (
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	v24 "structs/app/upgrades/v0_24_0"
)

func TestV24RetiredValidatorIDsAcrossRestart(t *testing.T) {
	b, ctx := setupJailGateApp(t)
	k := b.StakingKeeper
	seed, err := k.GetLastValidators(ctx)
	require.NoError(t, err)
	// Exercise the SDK completion path. The index disappears at maturity,
	// but v0.53.9 leaves the old ID in the persisted unbonded validator.
	retire := newBondedValidator(t, b, ctx, "retire")
	v, err := k.GetValidator(ctx, retire)
	require.NoError(t, err)
	cons, err := v.GetConsAddr()
	require.NoError(t, err)
	require.NoError(t, k.Jail(ctx, cons))
	_, err = k.ApplyAndReturnValidatorSetUpdates(ctx)
	require.NoError(t, err)
	v, err = k.GetValidator(ctx, retire)
	require.NoError(t, err)
	require.True(t, v.IsUnbonding())
	require.Len(t, v.UnbondingIds, 1)
	oldID := v.UnbondingIds[0]
	ctx = ctx.WithBlockTime(v.UnbondingTime.Add(time.Second))
	require.NoError(t, k.UnbondAllMatureValidators(ctx))
	v, err = k.GetValidator(ctx, retire)
	require.NoError(t, err)
	require.True(t, v.IsUnbonded())
	require.Equal(t, []uint64{oldID}, v.UnbondingIds)

	// Model the same historical ID on a rebonded validator and a stale
	// lookup left pointing at it, as can occur after a sequence reset.
	other := seed[0]
	other.UnbondingIds = []uint64{oldID}
	other.UnbondingTime = v.UnbondingTime
	require.NoError(t, k.SetValidator(ctx, other))
	require.NoError(t, k.SetValidatorByUnbondingID(ctx, other, oldID))
	last, err := k.IncrementUnbondingID(ctx)
	require.NoError(t, err)

	keepers := delegationUpgradeKeepers(b)
	keepers.CircuitKeeper = &b.CircuitBreakerKeeper
	run := v24.CreateUpgradeHandler(b.ModuleManager, b.Configurator(), keepers)
	_, err = run(ctx, upgradetypes.Plan{Name: v24.UpgradeName}, b.ModuleManager.GetVersionMap())
	require.NoError(t, err)
	_, err = k.GetValidatorByUnbondingID(ctx, oldID)
	require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)
	for _, want := range []stakingtypes.Validator{v, other} {
		addr, err := sdk.ValAddressFromBech32(want.OperatorAddress)
		require.NoError(t, err)
		got, err := k.GetValidator(ctx, addr)
		require.NoError(t, err)
		want.UnbondingIds = nil
		require.Equal(t, want, got)
	}
	require.NoError(t, v24.MigrateValidatorUnbondingIDs(ctx, k))
	_, err = b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime()})
	require.NoError(t, err)
	_, err = b.Commit()
	require.NoError(t, err)
	for _, mode := range []string{"preserved", "zero"} {
		t.Run(mode, func(t *testing.T) {
			export, err := b.ExportAppStateAndValidators(mode == "zero", nil, nil)
			require.NoError(t, err)
			restarted, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true,
				simtestutil.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, restarted.Close()) })
			now := ctx.BlockTime().Add(time.Second)
			_, err = restarted.InitChain(&abci.RequestInitChain{ChainId: jailGateChainID, Time: now,
				InitialHeight: export.Height, AppStateBytes: export.AppState, ConsensusParams: &export.ConsensusParams})
			require.NoError(t, err)
			height := max(int64(1), export.Height)
			_, err = restarted.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Time: now})
			require.NoError(t, err)
			_, err = restarted.Commit()
			require.NoError(t, err)
			c := restarted.NewContextLegacy(true, cmtproto.Header{ChainID: jailGateChainID, Time: now, Height: height})
			_, err = restarted.StakingKeeper.GetValidatorByUnbondingID(c, oldID)
			require.ErrorIs(t, err, stakingtypes.ErrNoValidatorFound)
			next, err := restarted.StakingKeeper.IncrementUnbondingID(c)
			require.NoError(t, err)
			require.Equal(t, last+1, next)
		})
	}
}

func TestV24RetiredValidatorIDsPreserveOtherOperations(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 4)
	k := b.StakingKeeper
	vals, err := k.GetAllValidators(ctx)
	require.NoError(t, err)
	stale, held, pending, future := vals[0], vals[1], vals[2], vals[3]
	mature := ctx.BlockTime().Add(-time.Second)
	later := ctx.BlockTime().Add(time.Hour)
	del := sdk.AccAddress([]byte("fixture-delegator-01"))
	src, err := sdk.ValAddressFromBech32(vals[0].OperatorAddress)
	require.NoError(t, err)
	dst, err := sdk.ValAddressFromBech32(vals[1].OperatorAddress)
	require.NoError(t, err)
	ubd, err := k.SetUnbondingDelegationEntry(ctx, del, src, 1, later, math.NewInt(33))
	require.NoError(t, err)
	uid := ubd.Entries[0].UnbondingId
	red, err := k.SetRedelegationEntry(ctx, del, src, dst, 1, later, math.NewInt(21), math.LegacyOneDec(), math.LegacyOneDec())
	require.NoError(t, err)
	rid := red.Entries[0].UnbondingId
	for _, id := range []uint64{uid, rid} {
		require.NoError(t, k.PutUnbondingOnHold(ctx, id))
	}
	held.UnbondingOnHoldRefCount = 1
	held.UnbondingTime = mature
	pending.Status = stakingtypes.Unbonding
	pending.UnbondingTime = mature // still in the queue on the maturity block
	future.UnbondingTime = later
	stale.UnbondingTime = mature
	stale.UnbondingIds = []uint64{uid, rid}
	for _, v := range []*stakingtypes.Validator{&held, &pending, &future} {
		id, err := k.IncrementUnbondingID(ctx)
		require.NoError(t, err)
		v.UnbondingIds = []uint64{id}
		stale.UnbondingIds = append(stale.UnbondingIds, id)
		require.NoError(t, k.SetValidator(ctx, *v))
	}
	require.NoError(t, k.SetValidator(ctx, stale))
	// A lost or overwritten lookup must still resolve the live primary
	// operation after migration. Leave the redelegation's index intact.
	for _, id := range stale.UnbondingIds {
		if id != rid {
			require.NoError(t, k.SetValidatorByUnbondingID(ctx, stale, id))
		}
	}
	require.NoError(t, v24.MigrateValidatorUnbondingIDs(ctx, k))
	after, err := k.GetValidator(ctx, src)
	require.NoError(t, err)
	require.Empty(t, after.UnbondingIds)
	for _, v := range []stakingtypes.Validator{held, pending, future} {
		got, err := k.GetValidatorByUnbondingID(ctx, v.UnbondingIds[0])
		require.NoError(t, err)
		require.Equal(t, v, got)
	}
	for _, id := range []uint64{uid, rid, held.UnbondingIds[0]} {
		require.NoError(t, k.UnbondingCanComplete(ctx, id))
	}
	gotUBD, err := k.GetUnbondingDelegationByUnbondingID(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, ubd, gotUBD)
	gotRed, err := k.GetRedelegationByUnbondingID(ctx, rid)
	require.NoError(t, err)
	require.Equal(t, red, gotRed)
}

func TestV24RetiredValidatorIDsRejectAmbiguousLiveOwners(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 3)
	k := b.StakingKeeper
	vals, err := k.GetAllValidators(ctx)
	require.NoError(t, err)
	for i := range vals {
		vals[i].UnbondingIds = []uint64{5}
		if i > 0 {
			vals[i].UnbondingOnHoldRefCount = 1
		}
		require.NoError(t, k.SetValidator(ctx, vals[i]))
	}
	require.ErrorContains(t, v24.MigrateValidatorUnbondingIDs(ctx, k), "multiple live staking operations claim ID 5")
	got, err := k.GetAllValidators(ctx)
	require.NoError(t, err)
	require.Equal(t, vals, got)
}
