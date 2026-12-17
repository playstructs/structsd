package app_test

import (
	"testing"
	"time"

	"cosmossdk.io/log"
	store "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestProviderRetirementGasAndSettlement(t *testing.T) {
	b, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := b.StructsKeeper
	server := keeper.NewMsgServerImpl(k)
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	const contracts = 500
	var vaults []sdk.AccAddress
	for i := 0; i < contracts; i++ {
		addr, _, owner := newTransferPlayer(t, b, ctx)
		v, err := k.NewCurrentContext(ctx).EnsureVaults(owner)
		require.NoError(t, err)
		duration := uint64(50 + i%40)
		fundRedelegationAccount(t, b, ctx, v[0], sdk.NewCoins(sdk.NewInt64Coin("ualpha", int64(3*duration))))
		_, err = server.AgreementOpen(ctx, &types.MsgAgreementOpen{Creator: addr.String(), ProviderId: id, Capacity: 1, Duration: duration})
		require.NoError(t, err)
		vaults = append(vaults, v[0])
	}
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 2)
	msg := &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id, BatchSize: keeper.ProviderDeleteBatchMax + 1}
	_, err := server.ProviderDelete(ctx, msg)
	require.Error(t, err)
	require.Len(t, k.GetAllAgreementIdByProviderIndex(ctx, id), contracts)
	msg.BatchSize = 0
	var peak uint64
	remaining := contracts
	for remaining > 0 {
		meter := store.NewGasMeter(ante.DefaultFreeGasCap)
		_, err = server.ProviderDelete(ctx.WithGasMeter(meter), msg)
		require.NoError(t, err)
		peak = max(peak, meter.GasConsumed())
		remaining = max(0, remaining-keeper.ProviderDeleteBatchMax)
		require.Len(t, k.GetAllAgreementIdByProviderIndex(ctx, id), remaining)
		row, exists := k.GetProvider(ctx, id)
		require.Equal(t, remaining > 0, exists)
		_, _, indexed := k.GetProviderPoolAddress(ctx, keeper.GetProviderCollateralPoolLocation(id).String())
		require.Equal(t, exists, indexed)
		if exists {
			require.True(t, row.Closing)
			require.Equal(t, uint64(remaining), k.NewCurrentContext(ctx).GetProvider(id).GetAgreementLoad())
			require.NoError(t, k.AuditProviderReserves(ctx, false))
		}
	}
	t.Logf("peak gas for %d agreements per message: %d", keeper.ProviderDeleteBatchMax, peak)
	require.Less(t, peak, ante.DefaultFreeGasCap/2)
	for i, v := range vaults {
		require.Equal(t, int64(3*(50+i%40)-4), b.BankKeeper.GetBalance(ctx, v, "ualpha").Amount.Int64())
	}
	owner, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, int64(contracts*4), b.BankKeeper.GetBalance(ctx, owner, "ualpha").Amount.Int64())
	require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderCollateralPoolLocation(id), "ualpha").IsZero())
	require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderEarningsPoolLocation(id), "ualpha").IsZero())
}

func TestProviderRetirementAndFractionSurviveLevelDBRestart(t *testing.T) {
	home := t.TempDir()
	open := func() dbm.DB {
		db, err := dbm.NewDB("application", dbm.GoLevelDBBackend, home)
		require.NoError(t, err)
		return db
	}
	b, ctx := setupReactorAppGenesisWithDB(t, 1, true, open())
	_, _, id, ids, vaults := setupFundedAgreementsOnApp(t, b, ctx, 3)
	p, ok := b.StructsKeeper.GetProvider(ctx, id)
	require.True(t, ok)
	block := func(h int64) {
		_, err := b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: h, Time: ctx.BlockTime().Add(time.Duration(h-1) * time.Second)})
		require.NoError(t, err)
	}
	commit := func() {
		_, err := b.Commit()
		require.NoError(t, err)
	}
	block(1)
	commit()
	// Stage the message on the application store before FinalizeBlock writes
	// its cache. Writes to a previous finalize branch would be discarded.
	current := b.NewUncachedContext(false, ctx.BlockHeader()).WithBlockHeight(2)
	msg := &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id, BatchSize: 1}
	_, err := keeper.NewMsgServerImpl(b.StructsKeeper).ProviderDelete(current, msg)
	require.NoError(t, err)
	block(2)
	commit()
	previous := b.LastCommitID()
	require.NoError(t, b.Close())
	b, err = app.New(log.NewNopLogger(), open(), nil, true, sim.AppOptionsMap{flags.FlagHome: home}, baseapp.SetChainID(jailGateChainID))
	require.NoError(t, err)
	defer b.Close()
	require.Equal(t, previous, b.LastCommitID())
	k := b.StructsKeeper
	current = b.NewUncachedContext(false, ctx.BlockHeader()).WithBlockHeight(3)
	server := keeper.NewMsgServerImpl(k)
	p, ok = k.GetProvider(current, id)
	require.True(t, ok)
	require.True(t, p.Closing)
	require.Equal(t, "38.400000000000000000", p.CollateralReserve)
	require.NoError(t, k.AuditProviderReserves(current, false))
	_, found := k.GetAgreement(current, ids[0])
	require.False(t, found)
	a, found := k.GetAgreement(current, ids[1])
	require.True(t, found)
	_, err = server.AgreementOpen(current, &types.MsgAgreementOpen{Creator: a.Creator, ProviderId: id, Capacity: 1, Duration: 7})
	require.ErrorContains(t, err, "provider_closing")
	_, err = server.AgreementDurationIncrease(current, &types.MsgAgreementDurationIncrease{Creator: a.Creator, AgreementId: a.Id, DurationIncrease: 1})
	require.ErrorContains(t, err, "provider_closing")
	_, err = server.AgreementCapacityIncrease(current, &types.MsgAgreementCapacityIncrease{Creator: a.Creator, AgreementId: a.Id, CapacityIncrease: 1})
	require.ErrorContains(t, err, "provider_closing")
	_, err = server.ProviderDelete(current, &types.MsgProviderDelete{Creator: a.Creator, ProviderId: id})
	require.Error(t, err)
	require.NoError(t, k.AuditProviderReserves(current, false))
	// An early consumer exit during retirement gets provider-cancellation terms.
	_, err = server.AgreementClose(current, &types.MsgAgreementClose{Creator: a.Creator, AgreementId: a.Id})
	require.NoError(t, err)
	_, err = server.ProviderDelete(current, msg)
	require.NoError(t, err)
	block(3)
	commit()
	current = b.NewContext(true).WithBlockHeight(3)
	_, found = k.GetProvider(current, id)
	require.False(t, found)
	for i, want := range []int64{19, 17, 17} {
		require.Equal(t, want, b.BankKeeper.GetBalance(current, vaults[i], "ualpha").Amount.Int64())
	}
	owner, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, int64(10), b.BankKeeper.GetBalance(current, owner, "ualpha").Amount.Int64())
}
