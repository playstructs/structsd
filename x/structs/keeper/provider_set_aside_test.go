package keeper_test

import (
	"math/big"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Exercise settlement independently of any repairs performed by the upgrade.
func markReserveSetAside(t *testing.T, f *teardownFixture) types.Provider {
	t.Helper()
	p, ok := f.k.GetProvider(f.ctx, f.provider.Id)
	require.True(t, ok)
	p.ReserveSetAside = true
	_, err := f.k.SetProvider(f.ctx, p)
	require.NoError(t, err)
	return p
}

func TestSetAsideExpiryRequiresEmptyIndexAndZeroLoad(t *testing.T) {
	for _, tc := range []struct {
		name string
		load uint64
	}{
		{"low", 1}, {"exact", 2}, {"high", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupTeardownFixture(t, 1, "0.5", "0")
			first, _ := f.openAgreement(t, 1, 5)
			second, _ := f.openAgreement(t, 1, 20)
			p := markReserveSetAside(t, f)
			loadKey := keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, p.Id)
			f.k.SetGridAttribute(f.ctx, loadKey, tc.load)

			advanceBlocks(f, 5)
			cc := f.k.NewCurrentContext(f.ctx)
			cc.AgreementExpirations()
			require.NoError(t, cc.CommitAll())
			f.requireSettledOnce(t, first)
			require.Equal(t, []string{second.Id}, f.k.GetAllAgreementIdByProviderIndex(f.ctx, p.Id))
			require.Equal(t, tc.load-1, f.agreementLoad())
			require.Equal(t, int64(25), f.balance(f.collateralAcc).Int64())
			require.True(t, f.balance(f.earningsAcc).IsZero())
			stored, _ := f.k.GetProvider(f.ctx, p.Id)
			require.True(t, stored.ReserveSetAside)

			cc = f.k.NewCurrentContext(f.ctx)
			require.NoError(t, cc.GetAgreement(second.Id).PrematureCloseByProvider())
			require.NoError(t, cc.CommitAll())
			f.requireSettledOnce(t, second)
			// Fifteen unserved blocks and the whole coins of a 2.5 holdback.
			require.Equal(t, int64(17), f.balance(f.consumerAcc).Int64())
			stored, _ = f.k.GetProvider(f.ctx, p.Id)
			if tc.load > 2 {
				require.True(t, stored.ReserveSetAside)
				require.Equal(t, int64(8), f.balance(f.collateralAcc).Int64())
				require.True(t, f.balance(f.earningsAcc).IsZero())
				_, err := f.ms.ProviderDelete(f.ctx, &types.MsgProviderDelete{Creator: p.Creator, ProviderId: p.Id})
				require.ErrorContains(t, err, "unsettled_collateral")
				return
			}
			require.False(t, stored.ReserveSetAside)
			require.Empty(t, stored.CollateralReserve)
			require.True(t, f.balance(f.collateralAcc).IsZero())
			require.Equal(t, int64(8), f.balance(f.earningsAcc).Int64())
		})
	}
}

func TestReserveDecreaseIsNotFinalSettlement(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 2, 20)
	f.k.SetGridAttribute(f.ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, f.provider.Id), 1)
	require.NoError(t, decreaseCapacity(f, a.Id, 1))
	require.Zero(t, f.agreementLoad())
	require.Equal(t, int64(40), f.balance(f.collateralAcc).Int64())
	require.True(t, f.balance(f.earningsAcc).IsZero())
}

func TestSetAsideRefusesChangesBeforeTakingDeposits(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	a, _ := f.openAgreement(t, 2, 20)
	p := markReserveSetAside(t, f)
	f.fund(t, f.consumerAcc, 100)
	advanceBlocks(f, 3)
	before := snapshotPools(t, f, a.Id)
	_, err := f.ms.AgreementOpen(f.ctx, &types.MsgAgreementOpen{
		Creator: f.consumer.Creator, ProviderId: p.Id, Capacity: 1, Duration: 100,
	})
	require.ErrorContains(t, err, "reserve_set_aside")
	_, err = f.ms.AgreementDurationIncrease(f.ctx, &types.MsgAgreementDurationIncrease{
		Creator: f.consumer.Creator, AgreementId: a.Id, DurationIncrease: 1,
	})
	require.ErrorContains(t, err, "reserve_set_aside")
	require.ErrorContains(t, increaseCapacity(f, a.Id, 1), "reserve_set_aside")
	require.ErrorContains(t, decreaseCapacity(f, a.Id, 1), "reserve_set_aside")
	requireUntouched(t, f, a.Id, before)
	stored, _ := f.k.GetAgreement(f.ctx, a.Id)
	require.Equal(t, a, stored)
	require.Equal(t, int64(100), f.balance(f.consumerAcc).Int64())
}

func TestSetAsideDefersPendingAndPenaltiesUntilLastExit(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0.5", "0.25")
	first, _ := f.openAgreement(t, 1, 10)
	second, _ := f.openAgreement(t, 1, 20)
	p := markReserveSetAside(t, f)
	p.PendingEarnings = "3"
	_, err := f.k.SetProvider(f.ctx, p)
	require.NoError(t, err)
	f.fund(t, f.collateralAcc, 3)
	cc := f.k.NewCurrentContext(f.ctx)
	require.NoError(t, cc.GetProvider(p.Id).Checkpoint())
	require.NoError(t, cc.CommitAll())
	require.True(t, f.balance(f.earningsAcc).IsZero(), "same-block retry must wait")

	advanceBlocks(f, 2)
	_, err = f.ms.AgreementClose(f.ctx, &types.MsgAgreementClose{Creator: f.consumer.Creator, AgreementId: first.Id})
	require.NoError(t, err)
	require.Equal(t, int64(6), f.balance(f.consumerAcc).Int64())
	require.True(t, f.balance(f.earningsAcc).IsZero())
	stored, _ := f.k.GetProvider(f.ctx, p.Id)
	require.Equal(t, "3", stored.PendingEarnings)
	require.Equal(t, "24.000000000000000000", stored.CollateralReserve)

	cc = f.k.NewCurrentContext(f.ctx)
	require.NoError(t, cc.GetAgreement(second.Id).PrematureCloseByProvider())
	require.NoError(t, cc.CommitAll())
	require.Equal(t, int64(25), f.balance(f.consumerAcc).Int64())
	require.Equal(t, int64(8), f.balance(f.earningsAcc).Int64())
	stored, _ = f.k.GetProvider(f.ctx, p.Id)
	require.Empty(t, stored.PendingEarnings)
	require.False(t, stored.ReserveSetAside)
}

func TestSetAsideIdleProviderCanRetire(t *testing.T) {
	f := setupTeardownFixture(t, 1, "0", "0")
	f.fund(t, f.collateralAcc, 11)
	p := markReserveSetAside(t, f)
	p.CollateralReserve = "11.000000000000000000"
	_, err := f.k.SetProvider(f.ctx, p)
	require.NoError(t, err)
	_, err = f.ms.ProviderDelete(f.ctx, &types.MsgProviderDelete{Creator: p.Creator, ProviderId: p.Id})
	require.NoError(t, err)
	_, found := f.k.GetProvider(f.ctx, p.Id)
	require.False(t, found)
	vault, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, int64(11), f.balance(vault).Int64())
}

func TestSetAsideUnpriceableAgreement(t *testing.T) {
	for _, problem := range []string{"invalid denomination", "negative rate", "invalid penalty", "overflow"} {
		t.Run(problem, func(t *testing.T) {
			f := setupTeardownFixture(t, 1, "0.5", "0")
			a, _ := f.openAgreement(t, 1, 20)
			p := markReserveSetAside(t, f)
			switch problem {
			case "invalid denomination":
				p.Rate.Denom = "!"
			case "negative rate":
				p.Rate.Amount = math.NewInt(-1)
			case "invalid penalty":
				p.ProviderCancellationPenalty = math.LegacyNewDec(2)
			case "overflow":
				p.Rate.Amount = math.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 255))
			}
			_, err := f.k.SetProvider(f.ctx, p)
			require.NoError(t, err)
			advanceBlocks(f, 5)
			view, err := f.k.Provider(f.ctx, &types.QueryGetProviderRequest{Id: p.Id})
			require.NoError(t, err)
			require.True(t, view.Provider.ReserveSetAside)
			preview, err := f.k.SweepPreview(f.ctx, &types.QuerySweepPreviewRequest{Address: f.collateralAcc.String()})
			require.NoError(t, err)
			require.Equal(t, int64(20), preview.Coins.AmountOf(teardownDenom).Int64())
			require.ErrorContains(t, increaseCapacity(f, a.Id, 1), "reserve_set_aside")
			_, err = f.ms.AgreementClose(f.ctx, &types.MsgAgreementClose{Creator: f.consumer.Creator, AgreementId: a.Id})
			require.Error(t, err)
			del := &types.MsgProviderDelete{Creator: p.Creator, ProviderId: p.Id}
			_, err = f.ms.ProviderDelete(f.ctx, del)
			require.Error(t, err)
			_, found := f.k.GetAllocation(f.ctx, a.AllocationId)
			require.True(t, found)

			cc := f.k.NewCurrentContext(f.ctx)
			require.NoError(t, cc.RebaseAgreementsForZeroHeightGenesis())
			require.NoError(t, cc.CommitAll())
			require.True(t, f.balance(f.earningsAcc).IsZero())
			require.Equal(t, int64(20), f.balance(f.collateralAcc).Int64())

			f.ctx = sdk.UnwrapSDKContext(f.ctx).WithBlockHeight(15)
			cc = f.k.NewCurrentContext(f.ctx)
			cc.AgreementExpirations()
			require.NoError(t, cc.CommitAll())
			f.requireSettledOnce(t, a)
			if problem != "overflow" {
				stored, _ := f.k.GetProvider(f.ctx, p.Id)
				require.True(t, stored.ReserveSetAside)
				require.Equal(t, int64(20), f.balance(f.collateralAcc).Int64())
			}
			_, err = f.ms.ProviderDelete(f.ctx, del)
			require.NoError(t, err)
			vault, err := types.VaultAddress(p.Owner)
			require.NoError(t, err)
			require.Equal(t, int64(20), f.balance(vault).Int64())
		})
	}
}
