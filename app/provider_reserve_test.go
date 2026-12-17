package app_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keeperlib "structs/x/structs/keeper"
	structstypes "structs/x/structs/types"
)

func TestGuildConfiscationRefusesProviderPools(t *testing.T) {
	for _, guildOwned := range []bool{false, true} {
		name := "player provider"
		if guildOwned {
			name = "guild provider"
		}
		for _, tc := range []struct {
			unit       uint64
			rate       int64
			second     uint64
			advance    int64
			held, owed int64
		}{
			{25, 10, 200, 20, 6000, 4800},
			{0, 10, 200, 20, 150000, 120000},
			{100, 1, 100, 1, 99, 98},
		} {
			t.Run(fmt.Sprintf("%s/unit_%d", name, tc.unit), func(t *testing.T) {
				bApp, ctx := setupJailGateApp(t)
				ms := keeperlib.NewMsgServerImpl(bApp.StructsKeeper)
				first := appendAppPlayer(t, bApp.StructsKeeper, ctx, sdk.AccAddress(bytes.Repeat([]byte{0x71}, 20)))
				second := appendAppPlayer(t, bApp.StructsKeeper, ctx, sdk.AccAddress(bytes.Repeat([]byte{0x72}, 20)))
				owner := appendAppPlayer(t, bApp.StructsKeeper, ctx, sdk.AccAddress(bytes.Repeat([]byte{0x73}, 20)))
				guild := structstypes.CreateEmptyGuild()
				guild.Id, guild.Index, guild.Owner = "0-1900", 1900, owner.Id
				bApp.StructsKeeper.SetGuild(ctx, guild)
				ownerID := owner.Id
				if guildOwned {
					ownerID = guild.Id
				}
				denom := "uguild." + guild.Id
				station := structstypes.Substation{Id: keeperlib.GetObjectID(structstypes.ObjectType_substation, 1900), Owner: owner.Id, Creator: owner.Creator}
				bApp.StructsKeeper.SetSubstation(ctx, station)
				bApp.StructsKeeper.SetGridAttribute(ctx, keeperlib.GetGridAttributeIDByObjectId(structstypes.GridAttributeType_capacity, owner.Id), 1000)
				cc := bApp.StructsKeeper.NewCurrentContext(ctx)
				_, supplyErr := cc.NewAllocation(structstypes.AllocationType_automated, owner.Id, station.Id, owner.Creator, owner.Id, 0)
				require.NoError(t, supplyErr)
				provider := cc.NewProvider(structstypes.Provider{
					Owner: ownerID, Creator: owner.Creator, SubstationId: station.Id,
					Rate: sdk.NewInt64Coin(denom, tc.rate), RateCapacity: tc.unit, AccessPolicy: structstypes.ProviderAccessPolicy_openMarket,
					CapacityMinimum: 1, CapacityMaximum: 1000, DurationMinimum: 1, DurationMaximum: 1000,
					ProviderCancellationPenalty: math.LegacyNewDecWithPrec(5, 1), ConsumerCancellationPenalty: math.LegacyNewDecWithPrec(25, 2),
				})
				cc.CommitAll()
				k := bApp.StructsKeeper
				pool := provider.GetCollateralPoolLocation()
				earn := provider.GetEarningsPoolLocation()
				balance := func() int64 { return bApp.BankKeeper.GetBalance(ctx, pool, denom).Amount.Int64() }
				fund := func(to sdk.AccAddress, amount int64) {
					coins := sdk.NewCoins(sdk.NewInt64Coin(denom, amount))
					require.NoError(t, bApp.BankKeeper.MintCoins(ctx, structstypes.ModuleName, coins))
					require.NoError(t, bApp.BankKeeper.SendCoinsFromModuleToAccount(ctx, structstypes.ModuleName, to, coins))
				}
				for i, consumer := range []structstypes.Player{first, second} {
					vaults, err := k.NewCurrentContext(ctx).EnsureVaults(consumer.Id)
					require.NoError(t, err)
					capacity := []uint64{100, tc.second}[i]
					fund(vaults[0], int64(capacity/max(tc.unit, 1))*tc.rate*50)
					_, err = ms.AgreementOpen(ctx, &structstypes.MsgAgreementOpen{Creator: consumer.Creator, ProviderId: provider.ID(), Capacity: capacity, Duration: 50})
					require.NoError(t, err)
				}
				ctx = ctx.WithBlockHeight(ctx.BlockHeight() + tc.advance)
				burn := func(creator string, n uint64) error {
					_, err := ms.GuildBankConfiscateAndBurn(ctx, &structstypes.MsgGuildBankConfiscateAndBurn{Creator: creator, GuildId: guild.Id, Address: pool.String(), AmountToken: n})
					return err
				}
				withdraw := func() {
					_, err := ms.ProviderWithdrawBalance(ctx, &structstypes.MsgProviderWithdrawBalance{Creator: owner.Creator, ProviderId: provider.ID()})
					require.NoError(t, err)
				}
				if tc.unit == 100 {
					withdraw()
				}
				require.Equal(t, tc.held, balance())
				require.Equal(t, tc.owed, k.ProviderCollateralObligation(ctx, provider.GetProvider()).Int64())
				// Nothing in a provider pool is confiscatable, not even a donation.
				require.ErrorIs(t, burn(owner.Creator, uint64(tc.held-tc.owed)), structstypes.ErrGuildBankConfiscation)
				fund(pool, 7)
				require.Error(t, burn(first.Creator, 1))
				require.ErrorIs(t, burn(owner.Creator, 7), structstypes.ErrGuildBankConfiscation)
				require.Equal(t, tc.held+7, balance())
				if tc.unit == 100 {
					ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 1)
				}
				withdraw()
				require.Equal(t, tc.owed+7, balance(), "the donation stays in the pool until deletion")
				require.NoError(t, k.AuditProviderReserves(ctx, false))
				_, err := ms.ProviderDelete(ctx, &structstypes.MsgProviderDelete{Creator: owner.Creator, ProviderId: provider.ID()})
				require.NoError(t, err)
				require.Zero(t, balance())
				require.True(t, bApp.BankKeeper.GetBalance(ctx, earn, denom).IsZero())
				require.Empty(t, k.GetAllAgreementIdByProviderIndex(ctx, provider.ID()))
			})
		}
	}
}

func TestProviderUnpaidRevenueRetry(t *testing.T) {
	b, ctx, id, ids, vaults := setupFundedAgreements(t, 2)
	k := b.StructsKeeper
	earn := keeperlib.GetProviderEarningsPoolLocation(id)
	pool := keeperlib.GetProviderCollateralPoolLocation(id)
	blocked := true
	b.BankKeeper.AppendSendRestriction(func(_ context.Context, from, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
		if blocked && from.Equals(pool) && to.Equals(earn) {
			return to, errors.New("earnings temporarily unavailable")
		}
		return to, nil
	})
	ctx = ctx.WithBlockHeight(ctx.BlockHeight() + 2)
	cc := k.NewCurrentContext(ctx)
	require.NoError(t, cc.GetAgreement(ids[0]).PrematureCloseByProvider())
	cc.CommitAll()
	// Each contract served 6 coins, of which the holdback is 2.4.
	// One customer gets 15+2. Protect ceil(15+2.4) for the second.
	require.Equal(t, int64(17), b.BankKeeper.GetBalance(ctx, vaults[0], "ualpha").Amount.Int64())
	check := func(pending string, held, paid int64) {
		p, ok := k.GetProvider(ctx, id)
		require.True(t, ok)
		require.Equal(t, pending, p.PendingEarnings)
		require.Equal(t, "17.400000000000000000", p.CollateralReserve)
		require.Equal(t, held, b.BankKeeper.GetBalance(ctx, pool, "ualpha").Amount.Int64())
		require.Equal(t, paid, b.BankKeeper.GetBalance(ctx, earn, "ualpha").Amount.Int64())
		require.NoError(t, k.AuditProviderReserves(ctx, false))
	}
	check("7", 25, 0)
	blocked = false
	for i := 0; i < 2; i++ {
		cc = k.NewCurrentContext(ctx)
		require.NoError(t, cc.GetProvider(id).Checkpoint())
		cc.CommitAll()
		check("", 18, 7)
	}
	cc = k.NewCurrentContext(ctx)
	require.NoError(t, cc.GetAgreement(ids[1]).PrematureCloseByProvider())
	cc.CommitAll()
	require.Equal(t, int64(17), b.BankKeeper.GetBalance(ctx, vaults[1], "ualpha").Amount.Int64())
	require.Equal(t, int64(8), b.BankKeeper.GetBalance(ctx, earn, "ualpha").Amount.Int64())
	require.True(t, b.BankKeeper.GetBalance(ctx, pool, "ualpha").IsZero())
}
