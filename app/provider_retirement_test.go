package app_test

import (
	"encoding/binary"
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
	require.Empty(t, k.GetPermissionCleanupQueue(ctx), "ordinary grants fit the inline pass")
	for i, v := range vaults {
		require.Equal(t, int64(3*(50+i%40)-4), b.BankKeeper.GetBalance(ctx, v, "ualpha").Amount.Int64())
	}
	owner, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, int64(contracts*4), b.BankKeeper.GetBalance(ctx, owner, "ualpha").Amount.Int64())
	require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderCollateralPoolLocation(id), "ualpha").IsZero())
	require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderEarningsPoolLocation(id), "ualpha").IsZero())
}

func TestProviderRetirementDenseGrants(t *testing.T) {
	b, ctx, id, ids, vaults := setupFundedAgreements(t, keeper.ProviderDeleteBatchMax)
	k := b.StructsKeeper
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	var objects []string
	for _, agreementID := range ids {
		a, found := k.GetAgreement(ctx, agreementID)
		require.True(t, found)
		objects = append(objects, a.Id, a.AllocationId)
	}
	// Each object already has its consumer's grant. Give the rest to real
	// players, including an administrator who sorts after the inline pass.
	const grants = 256
	const rights = types.PermAdmin | types.PermUpdate
	var delegate types.Player
	for i := 1; i < grants; i++ {
		address := make(sdk.AccAddress, 20)
		address[0] = 0x73
		binary.BigEndian.PutUint64(address[12:], uint64(i))
		player := appendAppPlayer(t, k, ctx, address)
		if player.Id > delegate.Id {
			delegate = player
		}
		for _, object := range objects {
			k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(object, player.Id), rights)
		}
	}
	for _, object := range objects {
		require.Len(t, k.GetPermissionsByObject(ctx, object), grants)
	}
	k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(id, delegate.Id), types.PermDelete)
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 2)
	server := keeper.NewMsgServerImpl(k)
	meter := store.NewGasMeter(ante.DefaultFreeGasCap)
	_, err := server.ProviderDelete(ctx.WithGasMeter(meter), &types.MsgProviderDelete{Creator: delegate.Creator, ProviderId: id})
	require.NoError(t, err)
	t.Logf("gas to settle %d agreements with %d grants per object: %d", len(ids), grants, meter.GasConsumed())
	require.Less(t, meter.GasConsumed(), ante.DefaultFreeGasCap)
	_, found := k.GetProvider(ctx, id)
	require.False(t, found)
	require.Empty(t, k.GetPermissionsByObject(ctx, id))
	require.Empty(t, k.GetAllAgreementIdByProviderIndex(ctx, id))
	require.ElementsMatch(t, objects, k.GetPermissionCleanupQueue(ctx))
	owner, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	checkBalances := func() {
		t.Helper()
		for _, vault := range vaults {
			// Five unserved blocks at three coins, plus the two-coin holdback.
			require.Equal(t, int64(17), b.BankKeeper.GetBalance(ctx, vault, "ualpha").Amount.Int64())
		}
		require.Equal(t, int64(4*len(ids)), b.BankKeeper.GetBalance(ctx, owner, "ualpha").Amount.Int64())
		require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderCollateralPoolLocation(id), "ualpha").IsZero())
		require.True(t, b.BankKeeper.GetBalance(ctx, keeper.GetProviderEarningsPoolLocation(id), "ualpha").IsZero())
	}
	checkBalances()
	for _, object := range objects[:2] {
		require.Equal(t, rights, k.GetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(object, delegate.Id)))
		_, err := server.PermissionGrantOnObject(ctx, &types.MsgPermissionGrantOnObject{
			Creator: delegate.Creator, ObjectId: object, PlayerId: p.Owner, Permissions: uint64(types.PermUpdate),
		})
		require.Error(t, err, "a queued admin grant cannot authorize another grant")
	}
	_, err = server.AgreementClose(ctx, &types.MsgAgreementClose{Creator: delegate.Creator, AgreementId: ids[0]})
	require.ErrorContains(t, err, "not found")
	_, err = server.AllocationTransfer(ctx, &types.MsgAllocationTransfer{Creator: delegate.Creator, AllocationId: objects[1], Controller: p.Owner})
	require.ErrorContains(t, err, "not found")

	for pass := 0; len(k.GetPermissionCleanupQueue(ctx)) != 0; pass++ {
		require.Less(t, pass, 2*len(objects))
		ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 1).WithEventManager(sdk.NewEventManager())
		k.ProcessPermissionCleanupQueue(ctx)
		require.LessOrEqual(t, len(ctx.EventManager().Events()), types.PermissionCleanupBudget)
	}
	for _, object := range objects {
		require.Empty(t, k.GetPermissionsByObject(ctx, object))
	}
	checkBalances()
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
