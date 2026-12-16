package keeper_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func pricedProvider(t *testing.T, rate int64) *teardownFixture {
	t.Helper()
	f := setupTeardownFixture(t, rate, "0.5", "0.25")
	f.provider.RateCapacity = 1000
	_, err := f.k.SetProvider(f.ctx, f.provider)
	require.NoError(t, err)
	return f
}

func TestRateCapacityResizeExtendAndProviderClose(t *testing.T) {
	f := pricedProvider(t, 3)
	a, _ := f.openAgreement(t, 2000, 60)
	require.Equal(t, int64(360), f.balance(f.collateralAcc).Int64())
	require.True(t, f.balance(f.consumerAcc).IsZero())

	check := func(capacity, blocks uint64, earned, held int64) {
		t.Helper()
		cc := f.k.NewCurrentContext(f.ctx)
		agreement := cc.GetAgreement(a.Id)
		require.Equal(t, blocks, agreement.GetDurationRemaining())
		require.Equal(t, capacity, agreement.GetCapacity())
		require.Equal(t, capacity, f.agreementLoad())
		allocation, found := agreement.GetAllocation()
		require.True(t, found)
		require.Equal(t, capacity, allocation.GetPower())
		require.Equal(t, earned, f.balance(f.earningsAcc).Int64())
		require.Equal(t, held, f.balance(f.collateralAcc).Int64())
		require.Equal(t, held, agreement.GetRemainingCollateral().Int64())
		require.Equal(t, held, agreement.GetOriginalCollateral().Int64())
		require.Equal(t, held, f.k.ProviderCollateralObligation(f.ctx, f.provider).Int64())
		msg, broken := keeper.ProviderCollateralSolvencyInvariant(f.k)(sdk.UnwrapSDKContext(f.ctx))
		require.False(t, broken, msg)
	}
	check(2000, 60, 0, 360)
	advanceBlocks(f, 10)
	before := snapshotPools(t, f, a.Id)
	for _, resize := range []func(*teardownFixture, string, uint64) error{increaseCapacity, decreaseCapacity} {
		require.ErrorContains(t, resize(f, a.Id, 1), "not_rate_capacity_multiple")
		requireUntouched(t, f, a.Id, before)
	}

	_, err := f.ms.AgreementCapacityIncrease(f.ctx, &types.MsgAgreementCapacityIncrease{
		Creator: f.consumer.Creator, AgreementId: a.Id, CapacityIncrease: 3000,
	})
	require.NoError(t, err)
	check(5000, 20, 60, 300)
	extend := &types.MsgAgreementDurationIncrease{Creator: f.consumer.Creator, AgreementId: a.Id, DurationIncrease: 5}
	f.fund(t, f.consumerAcc, 74)
	_, err = f.ms.AgreementDurationIncrease(f.ctx, extend)
	// MockBankKeeper.HasBalance always succeeds. SendCoins enforces funds.
	require.ErrorContains(t, err, "insufficient funds")
	check(5000, 20, 60, 300)
	f.fund(t, f.consumerAcc, 1)
	_, err = f.ms.AgreementDurationIncrease(f.ctx, extend)
	require.NoError(t, err)
	require.True(t, f.balance(f.consumerAcc).IsZero())
	check(5000, 25, 60, 375)
	advanceBlocks(f, 4)
	_, err = f.ms.AgreementCapacityDecrease(f.ctx, &types.MsgAgreementCapacityDecrease{
		Creator: f.consumer.Creator, AgreementId: a.Id, CapacityDecrease: 2000,
	})
	require.NoError(t, err)
	check(3000, 35, 120, 315)

	advanceBlocks(f, 6)
	// The consumer gets 29 remaining blocks plus half of the six served.
	require.Equal(t, int64(288), f.k.ProviderCollateralObligation(f.ctx, f.provider).Int64())
	cc := f.k.NewCurrentContext(f.ctx)
	require.NoError(t, cc.GetAgreement(a.Id).PrematureCloseByProvider())
	cc.CommitAll()
	require.Equal(t, int64(288), f.balance(f.consumerAcc).Int64())
	require.Equal(t, int64(147), f.balance(f.earningsAcc).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
	require.Zero(t, f.agreementLoad())
	f.requireSettledOnce(t, a)
}

func TestRateCapacitySharedCollateralAndExpiry(t *testing.T) {
	f := pricedProvider(t, 6)
	first, _ := f.openAgreement(t, 2000, 30)
	second, _ := f.openAgreement(t, 1000, 10)
	require.Equal(t, int64(420), f.balance(f.collateralAcc).Int64())
	advanceBlocks(f, 5)
	_, err := f.ms.AgreementClose(f.ctx, &types.MsgAgreementClose{Creator: f.consumer.Creator, AgreementId: first.Id})
	require.NoError(t, err)
	f.requireSettledOnce(t, first)
	// Refund 75% of the first contract's 300 unearned ualpha. The other
	// contract still needs 30 unearned plus 15 of provider holdback.
	require.Equal(t, int64(225), f.balance(f.consumerAcc).Int64())
	require.Equal(t, int64(150), f.balance(f.earningsAcc).Int64())
	require.Equal(t, int64(45), f.balance(f.collateralAcc).Int64())
	require.Equal(t, int64(45), f.k.ProviderCollateralObligation(f.ctx, f.provider).Int64())
	require.Equal(t, uint64(1000), f.agreementLoad())

	advanceBlocks(f, 5)
	cc := f.k.NewCurrentContext(f.ctx)
	cc.AgreementExpirations()
	cc.CommitAll()
	f.requireSettledOnce(t, second)
	require.Zero(t, f.agreementLoad())
	require.Equal(t, int64(195), f.balance(f.earningsAcc).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
}

func TestRateCapacityFreeProvider(t *testing.T) {
	f := pricedProvider(t, 0)
	_, err := f.ms.AgreementOpen(f.ctx, &types.MsgAgreementOpen{
		Creator: f.consumer.Creator, ProviderId: f.provider.Id, Capacity: 1500, Duration: 10,
	})
	require.ErrorContains(t, err, "not_rate_capacity_multiple")
	a, _ := f.openAgreement(t, 1000, 5)
	_, err = f.ms.AgreementDurationIncrease(f.ctx, &types.MsgAgreementDurationIncrease{
		Creator: f.consumer.Creator, AgreementId: a.Id, DurationIncrease: 5,
	})
	require.NoError(t, err)
	advanceBlocks(f, 3)
	cc := f.k.NewCurrentContext(f.ctx)
	cc.DestroyMultipleAllocations([]string{a.AllocationId})
	cc.CommitAll()
	f.requireSettledOnce(t, a)
	require.True(t, f.balance(f.collateralAcc).IsZero())
	require.True(t, f.balance(f.earningsAcc).IsZero())
	require.Zero(t, f.agreementLoad())
}

func TestRateCapacityQueriesAndBoundUpdates(t *testing.T) {
	f := pricedProvider(t, 3)
	limit := &types.MsgProviderUpdateCapacityMaximum{Creator: f.provider.Creator, ProviderId: f.provider.Id, NewMaximumCapacity: 1999}
	_, err := f.ms.ProviderUpdateCapacityMaximum(f.ctx, limit)
	require.NoError(t, err)
	_, err = f.ms.ProviderUpdateCapacityMinimum(f.ctx, &types.MsgProviderUpdateCapacityMinimum{
		Creator: f.provider.Creator, ProviderId: f.provider.Id, NewMinimumCapacity: 1001,
	})
	require.ErrorContains(t, err, "no_whole_increment_in_range")
	limit.NewMaximumCapacity = 999
	_, err = f.ms.ProviderUpdateCapacityMaximum(f.ctx, limit)
	require.ErrorContains(t, err, "no_whole_increment_in_range")
	single, err := f.k.Provider(f.ctx, &types.QueryGetProviderRequest{Id: f.provider.Id})
	require.NoError(t, err)
	require.Equal(t, uint64(1000), single.Provider.RateCapacity)
	require.Equal(t, uint64(1), single.Provider.CapacityMinimum)
	require.Equal(t, uint64(1999), single.Provider.CapacityMaximum)
	list, err := f.k.ProviderAll(f.ctx, &types.QueryAllProviderRequest{})
	require.NoError(t, err)
	require.Equal(t, []types.Provider{single.Provider}, list.Provider)
}

func TestRateCapacitySingleCoinRoundingAndDeletion(t *testing.T) {
	f := pricedProvider(t, 1)
	first, _ := f.openAgreement(t, 1000, 5)
	second, _ := f.openAgreement(t, 2000, 5)
	advanceBlocks(f, 1)
	// Three ualpha served. Aggregate earnings truncate to one. The two
	// individual holdbacks truncate to zero and one. One coin stays in
	// collateral until deletion, just as for a legacy rate.
	owner, err := types.VaultAddress(f.provider.Owner)
	require.NoError(t, err)
	_, err = f.ms.ProviderWithdrawBalance(f.ctx, &types.MsgProviderWithdrawBalance{
		Creator: f.provider.Creator, ProviderId: f.provider.Id,
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), f.balance(owner).Int64())
	require.Equal(t, int64(14), f.balance(f.collateralAcc).Int64())
	require.Equal(t, int64(13), f.k.ProviderCollateralObligation(f.ctx, f.provider).Int64())
	_, err = f.ms.ProviderDelete(f.ctx, &types.MsgProviderDelete{
		Creator: f.provider.Creator, ProviderId: f.provider.Id,
	})
	require.NoError(t, err)
	f.requireSettledOnce(t, first)
	f.requireSettledOnce(t, second)
	require.Equal(t, int64(13), f.balance(f.consumerAcc).Int64())
	require.Equal(t, int64(2), f.balance(owner).Int64())
	require.True(t, f.balance(f.collateralAcc).IsZero())
	require.True(t, f.balance(f.earningsAcc).IsZero())
}
