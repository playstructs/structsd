package app_test

import (
	"encoding/hex"
	"fmt"
	"testing"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"github.com/stretchr/testify/require"

	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// expectedSweep is what a bounded sweep moves out of coins: Alpha, then the last
// MaxSweepDenoms denominations in store order, where native assets sort after
// every ibc/ voucher.
func expectedSweep(coins sdk.Coins) sdk.Coins {
	moved := sdk.NewCoins(sdk.NewCoin("ualpha", coins.AmountOf("ualpha")))
	for i := len(coins) - 1; i >= 0 && len(moved) <= keeper.MaxSweepDenoms; i-- {
		coin := coins[i]
		if coin.Denom != "ualpha" {
			moved = moved.Add(coin)
		}
	}
	return moved
}

func junkVouchers(n int) sdk.Coins {
	var coins sdk.Coins
	for i := 0; i < n; i++ {
		d := tr.NewDenom(fmt.Sprintf("foreign%d", i), tr.NewHop(tr.PortID, "channel-9"))
		coins = append(coins, sdk.NewInt64Coin(d.IBCDenom(), 1))
	}
	return coins.Sort()
}

// Anyone can send an address any number of vouchers. Registration, rotation and
// above all revocation must stay affordable, must still rescue native assets, and
// must leave the excess where it was.
func TestIBCAddressManagementIsBounded(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	primary := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, k, ctx, primary)
	key := secp256k1.GenPrivKey()
	other := sdk.AccAddress(key.PubKey().Address())
	proof := types.AddressRegisterProofInput(ctx.ChainID(), player.Id, other.String(), 0)
	signature, err := key.Sign([]byte(proof))
	require.NoError(t, err)
	vault, err := types.VaultAddress(player.Id)
	require.NoError(t, err)
	for _, op := range []string{"register", "rotate", "revoke"} {
		var gas []uint64
		for _, n := range []int{200, 5000} {
			coins := junkVouchers(n).Add(sdk.NewInt64Coin("ualpha", 7))
			if op != "register" {
				// Only a registered address may hold a guild token.
				coins = coins.Add(sdk.NewInt64Coin("uguild.0-1", 5))
			}
			t.Run(fmt.Sprintf("%s/%d", op, n), func(t *testing.T) {
				branch, _ := ctx.CacheContext()
				source := other
				if op == "rotate" {
					source = primary
				}
				if op != "register" {
					require.NoError(t, k.SetPlayerIndexForAddress(branch, other.String(), player.Index))
					k.SetPermissionsByBytes(branch, keeper.GetAddressPermissionIDBytes(other.String()), types.PermAll)
				}
				fundRedelegationAccount(t, a, branch, source, coins)
				metered := branch.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
				preview, err := k.SweepPreview(branch, &types.QuerySweepPreviewRequest{Address: source.String()})
				require.NoError(t, err)
				require.True(t, preview.Incomplete)
				require.Equal(t, expectedSweep(coins), preview.Coins)
				switch op {
				case "register":
					_, err = ms.AddressRegister(metered, &types.MsgAddressRegister{Creator: primary.String(), PlayerId: player.Id, Address: other.String(), Permissions: uint64(types.PermAll), ProofPubKey: hex.EncodeToString(key.PubKey().Bytes()), ProofSignature: hex.EncodeToString(signature)})
				case "rotate":
					_, err = ms.PlayerUpdatePrimaryAddress(metered, &types.MsgPlayerUpdatePrimaryAddress{Creator: primary.String(), PrimaryAddress: other.String()})
				case "revoke":
					_, err = ms.AddressRevoke(metered, &types.MsgAddressRevoke{Creator: primary.String(), Address: other.String()})
					require.Zero(t, k.GetPlayerIndexFromAddress(branch, other.String()))
					require.Zero(t, k.GetPermissionsByBytes(branch, keeper.GetAddressPermissionIDBytes(other.String())))
				}
				require.NoError(t, err)
				require.Len(t, incompleteEvents(t, metered), 1)
				moved := expectedSweep(coins)
				require.Equal(t, sdk.NewInt64Coin("ualpha", 7), sdk.NewCoin("ualpha", moved.AmountOf("ualpha")))
				require.Equal(t, moved, a.BankKeeper.GetAllBalances(branch, vault))
				require.Equal(t, coins.Sub(moved...), a.BankKeeper.GetAllBalances(branch, source))
				require.Equal(t, coins.AmountOf("uguild.0-1"), moved.AmountOf("uguild.0-1"), "junk must not crowd out guild tokens")
				gas = append(gas, metered.GasMeter().GasConsumed())
			})
		}
		require.Len(t, gas, 2)
		t.Logf("%s used %d gas with 200 junk vouchers and %d with 5000", op, gas[0], gas[1])
		require.InDelta(t, gas[0], gas[1], float64(gas[0])/20, "cost must not follow the number of vouchers")
	}
}

// Leftovers of a rotation stay movable, and a crowded vault spends normally.
func TestIBCCrowdedAddress(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	actor := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	other := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, k, ctx, actor)
	require.NoError(t, k.SetPlayerIndexForAddress(ctx, other.String(), player.Index))
	k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(other.String()), types.PermAll)
	vault, err := types.VaultAddress(player.Id)
	require.NoError(t, err)
	coins := junkVouchers(600).Add(sdk.NewInt64Coin("ualpha", 7))
	fundRedelegationAccount(t, a, ctx, actor, coins)
	_, err = ms.PlayerUpdatePrimaryAddress(ctx, &types.MsgPlayerUpdatePrimaryAddress{Creator: actor.String(), PrimaryAddress: other.String()})
	require.NoError(t, err)
	for remaining := a.BankKeeper.GetAllBalances(ctx, actor); !remaining.IsZero(); remaining = a.BankKeeper.GetAllBalances(ctx, actor) {
		metered := ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err = ms.PlayerSend(metered, &types.MsgPlayerSend{Creator: other.String(), FromAddress: actor.String(), ToAddress: vault.String(), Amount: remaining[:min(256, len(remaining))]})
		require.NoError(t, err)
	}
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, vault))

	localTransferChannel(a, ctx)
	metered := ctx.WithGasMeter(storetypes.NewGasMeter(500000))
	_, err = ms.VaultIBCTransfer(metered, &types.MsgVaultIBCTransfer{Creator: other.String(), OwnerId: player.Id, SourceChannel: "channel-0", Amount: sdk.NewInt64Coin("ualpha", 7), Receiver: "remote", TimeoutTimestamp: 1 << 63})
	require.NoError(t, err)
	t.Logf("single vault send with %d balances uses %d gas", len(coins), metered.GasMeter().GasConsumed())
}

// A provider pool has no key to clean it, so strangers may not fill it, and what
// is already there may not stop the owner from being paid or leaving.
func TestIBCProviderPools(t *testing.T) {
	rate := tr.NewDenom("uosmo", tr.NewHop(tr.PortID, "channel-0")).IBCDenom()
	for _, currency := range []string{"ualpha", rate} {
		t.Run(currency, func(t *testing.T) {
			a, ctx := setupJailGateApp(t)
			localTransferChannel(a, ctx)
			k := a.StructsKeeper
			ms := keeper.NewMsgServerImpl(k)
			addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
			player := appendAppPlayer(t, k, ctx, addr)
			vault, err := types.VaultAddress(player.Id)
			require.NoError(t, err)
			k.SetSubstation(ctx, types.Substation{Id: "4-910", Owner: player.Id, Creator: player.Creator})
			cc := k.NewCurrentContext(ctx)
			provider := cc.NewProvider(types.Provider{Owner: player.Id, Creator: player.Creator, SubstationId: "4-910", Rate: sdk.NewInt64Coin(currency, 10),
				AccessPolicy: types.ProviderAccessPolicy_openMarket, CapacityMinimum: 1, CapacityMaximum: 10, DurationMinimum: 1, DurationMaximum: 10,
				ProviderCancellationPenalty: math.LegacyZeroDec(), ConsumerCancellationPenalty: math.LegacyZeroDec()}).ID()
			cc.CommitAll()
			k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(provider, player.Id), types.PermProviderAll)
			earnings, collateral := keeper.GetProviderEarningsPoolLocation(provider), keeper.GetProviderCollateralPoolLocation(provider)

			receive := func(to sdk.AccAddress, denom string) error {
				branch, write := ctx.CacheContext()
				err := a.TransferKeeper.OnRecvPacket(branch, tr.InternalTransferRepresentation{
					Token: tr.Token{Denom: tr.NewDenom(denom), Amount: "3"}, Sender: "remote", Receiver: to.String(),
				}, tr.PortID, "channel-7", tr.PortID, "channel-0")
				if err == nil {
					write()
				}
				return err
			}
			for _, pool := range []sdk.AccAddress{earnings, collateral} {
				require.ErrorContains(t, receive(pool, "ujunk"), "voucher_not_accepted")
				err = receive(pool, "uosmo")
				if currency == rate {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, "voucher_not_accepted")
				}
			}
			require.NoError(t, receive(addr, "ujunk"), "ordinary addresses still receive any voucher")

			// Recreate junk delivered before the restriction existed.
			for _, pool := range []sdk.AccAddress{earnings, collateral} {
				fundLegacyPool(t, a, ctx, pool, junkVouchers(3000).Add(sdk.NewInt64Coin("ualpha", 11)))
			}

			metered := func() sdk.Context { return ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap)) }
			c := metered()
			_, err = ms.ProviderWithdrawBalance(c, &types.MsgProviderWithdrawBalance{Creator: player.Creator, ProviderId: provider})
			require.NoError(t, err)
			withdraw := c.GasMeter().GasConsumed()
			require.Equal(t, int64(11), a.BankKeeper.GetBalance(ctx, vault, "ualpha").Amount.Int64())
			c = metered()
			_, err = ms.ProviderDelete(c, &types.MsgProviderDelete{Creator: player.Creator, ProviderId: provider})
			require.NoError(t, err)
			t.Logf("withdraw used %d gas and delete %d", withdraw, c.GasMeter().GasConsumed())
			require.Equal(t, int64(22), a.BankKeeper.GetBalance(ctx, vault, "ualpha").Amount.Int64())
			if currency == rate {
				require.Equal(t, int64(6), a.BankKeeper.GetBalance(ctx, vault, rate).Amount.Int64(), "the price currency is always paid")
			}
			_, found := k.GetProvider(ctx, provider)
			require.False(t, found)
			require.Len(t, incompleteEvents(t, c), 3)
			recovery, err := k.ProviderRecovery(ctx, &types.QueryProviderRecoveryRequest{ProviderId: provider})
			require.NoError(t, err)
			require.Equal(t, player.Id, recovery.Recovery.OwnerId)
			require.Equal(t, currency, recovery.Recovery.RateDenom)
			require.Equal(t, collateral.String(), recovery.CollateralAddress)
			require.Equal(t, earnings.String(), recovery.EarningsAddress)
			require.Error(t, receive(collateral, "uosmo"))
			outsider, _, _ := newTransferPlayer(t, a, ctx)
			request := &types.MsgProviderRecoverBalance{ProviderId: provider, Creator: outsider.String()}
			_, err = ms.ProviderRecoverBalance(metered(), request)
			require.Error(t, err)
			request.Creator = player.Creator
			k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(player.Creator), types.PermProviderAll)
			_, err = ms.ProviderRecoverBalance(metered(), request)
			require.Error(t, err, "old provider permissions are insufficient")
			k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(player.Creator), types.PermAll)

			for batch := 1; batch <= 29; batch++ {
				c = metered().WithEventManager(sdk.NewEventManager())
				resp, err := ms.ProviderRecoverBalance(c, request)
				require.NoError(t, err)
				require.Equal(t, batch < 29, resp.Incomplete)
				_, pending := k.GetProviderRecovery(ctx, provider)
				require.Equal(t, resp.Incomplete, pending)
				for _, pool := range []sdk.AccAddress{collateral, earnings} {
					_, _, indexed := k.GetProviderPoolAddress(ctx, pool.String())
					require.Equal(t, pending, indexed)
				}
				require.Equal(t, pending, len(incompleteEvents(t, c)) > 0)
			}
			_, err = ms.ProviderRecoverBalance(metered(), request)
			require.Error(t, err)
			for _, pool := range []sdk.AccAddress{collateral, earnings} {
				require.Empty(t, a.BankKeeper.GetAllBalances(ctx, pool))
			}
			want := junkVouchers(3000).Add(junkVouchers(3000)...).Add(sdk.NewInt64Coin("ualpha", 22))
			if currency == rate {
				want = want.Add(sdk.NewInt64Coin(rate, 6))
			}
			require.Equal(t, want, a.BankKeeper.GetAllBalances(ctx, vault))
		})
	}
}

// Rewards are settled per denomination for every delegator, so a stranger may not
// add denominations to them, directly or by paying fees.
func TestIBCVouchersStayOutOfRewards(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	validators, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	stranger := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	junk, alpha := junkVouchers(1), sdk.NewCoins(sdk.NewInt64Coin("ualpha", 5))
	fundRedelegationAccount(t, a, ctx, stranger, junk.Add(alpha...).Add(alpha...))
	deposit := func(coins sdk.Coins) error {
		_, err := distrkeeper.NewMsgServerImpl(a.DistrKeeper).DepositValidatorRewardsPool(ctx, &distrtypes.MsgDepositValidatorRewardsPool{
			Depositor: stranger.String(), ValidatorAddress: validators[0].OperatorAddress, Amount: coins,
		})
		return err
	}
	require.ErrorContains(t, deposit(junk), "voucher_not_accepted")
	require.ErrorContains(t, deposit(junk.Add(alpha...)), "voucher_not_accepted", "nor alongside Alpha")
	require.NoError(t, deposit(alpha))
	require.ErrorContains(t, a.DistrKeeper.FundCommunityPool(ctx, junk, stranger), "voucher_not_accepted")
	pay := func(coins sdk.Coins) error {
		return a.BankKeeper.SendCoinsFromAccountToModule(ctx, stranger, authtypes.FeeCollectorName, coins)
	}
	require.ErrorContains(t, pay(junk), "voucher_not_accepted")
	require.NoError(t, pay(alpha))

	// A fee collected before the upgrade must still be allocated in BeginBlock.
	a.BankKeeper.ClearSendRestriction()
	require.NoError(t, pay(junk))
	a.BankKeeper.AppendSendRestriction(a.StructsKeeper.GuildBankDenomSendRestriction)
	a.BankKeeper.AppendSendRestriction(a.StructsKeeper.VoucherSendRestriction)
	require.NoError(t, a.DistrKeeper.AllocateTokens(ctx, 0, nil))
	require.True(t, a.BankKeeper.GetAllBalances(ctx, authtypes.NewModuleAddress(authtypes.FeeCollectorName)).IsZero())
}

func incompleteEvents(t *testing.T, ctx sdk.Context) (out []*types.EventSweepIncomplete) {
	t.Helper()
	for _, event := range ctx.EventManager().ABCIEvents() {
		if event.Type == "structs.structs.EventSweepIncomplete" {
			msg, err := sdk.ParseTypedEvent(event)
			require.NoError(t, err)
			out = append(out, msg.(*types.EventSweepIncomplete))
		}
	}
	return out
}

func TestIBCRevokePriorities(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	primary, compromised, owner := newTransferPlayer(t, a, ctx)
	vault, err := types.VaultAddress(owner)
	require.NoError(t, err)
	coins := junkVouchers(5000).Add(sdk.NewInt64Coin("ualpha", 9), sdk.NewInt64Coin("uguild.0-1", 6))
	fundRedelegationAccount(t, a, ctx, compromised, coins)
	req := &types.MsgAddressRevoke{Creator: primary.String(), Address: compromised.String()}
	preview := func(c sdk.Context) (*types.QuerySweepPreviewResponse, error) {
		return k.SweepPreview(c, &types.QuerySweepPreviewRequest{Address: req.Address, PriorityDenoms: req.PriorityDenoms})
	}
	for _, invalid := range [][]string{{""}, {"$bad"}, {"ualpha", "ualpha"}, make([]string, keeper.MaxSweepDenoms+1)} {
		req.PriorityDenoms = invalid
		_, err = preview(ctx)
		require.Error(t, err)
		_, err = ms.AddressRevoke(ctx, req)
		require.Error(t, err)
		require.NotZero(t, k.GetPlayerIndexFromAddress(ctx, req.Address))
	}
	for _, count := range []int{1, keeper.MaxSweepDenoms} {
		c, _ := ctx.CacheContext()
		req.PriorityDenoms = nil
		for _, coin := range coins[:count] {
			req.PriorityDenoms = append(req.PriorityDenoms, coin.Denom)
		}
		if count == 1 {
			req.PriorityDenoms = append(req.PriorityDenoms, "ualpha", "umissing")
		}
		before, err := preview(c)
		require.NoError(t, err)
		require.True(t, before.Incomplete)
		require.Equal(t, owner, before.OwnerId)
		require.Len(t, before.Coins, keeper.MaxSweepDenoms+1)
		require.Equal(t, coins.AmountOf("ualpha"), before.Coins.AmountOf("ualpha"))
		for _, coin := range coins[:count] {
			require.Equal(t, coin.Amount, before.Coins.AmountOf(coin.Denom))
		}
		require.Equal(t, count == 1, before.Coins.AmountOf("uguild.0-1").IsPositive())
		require.Empty(t, a.BankKeeper.GetAllBalances(c, vault))
		metered := c.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err = ms.AddressRevoke(metered, req)
		require.NoError(t, err)
		require.Zero(t, k.GetPlayerIndexFromAddress(c, req.Address))
		require.Equal(t, before.Coins, a.BankKeeper.GetAllBalances(c, vault))
		require.Equal(t, coins.Sub(before.Coins...), a.BankKeeper.GetAllBalances(c, compromised))
		require.Equal(t, []*types.EventSweepIncomplete{{Operation: "revoke", Source: req.Address, Destination: vault.String()}}, incompleteEvents(t, c))
	}
}

func TestIBCSweepExactLimit(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	primary, old, _ := newTransferPlayer(t, a, ctx)
	coins := junkVouchers(keeper.MaxSweepDenoms).Add(sdk.NewInt64Coin("ualpha", 9))
	fundRedelegationAccount(t, a, ctx, old, coins)
	view, err := a.StructsKeeper.SweepPreview(ctx, &types.QuerySweepPreviewRequest{Address: old.String()})
	require.NoError(t, err)
	require.False(t, view.Incomplete)
	require.Equal(t, coins, view.Coins)
	_, err = keeper.NewMsgServerImpl(a.StructsKeeper).AddressRevoke(ctx, &types.MsgAddressRevoke{Creator: primary.String(), Address: old.String()})
	require.NoError(t, err)
	require.Empty(t, incompleteEvents(t, ctx))
	require.Empty(t, a.BankKeeper.GetAllBalances(ctx, old))
}

// Consumer collateral is settled before a recovery row is created. What is
// left is owed to the provider's owner, so a guild cannot claw it back: the
// recovery pays its own tokens out with the rest.
func TestIBCRecoveryPaysGuildTokensToOwner(t *testing.T) {
	a, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := a.StructsKeeper
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	guild := types.CreateEmptyGuild()
	guild.Id, guild.Index, guild.Owner = "0-1000", 1000, p.Owner
	k.SetGuild(ctx, guild)
	pool := keeper.GetProviderCollateralPoolLocation(id)
	coins := sdk.Coins{}
	for i := 0; i <= keeper.MaxSweepDenoms; i++ {
		coins = append(coins, sdk.NewInt64Coin(fmt.Sprintf("uguild.0-%d", 1000+i), 1))
	}
	// Pre-upgrade, a registered provider pool was eligible for every guild
	// currency. Keep the guild restriction enabled for this fixture.
	a.BankKeeper.ClearSendRestriction()
	a.BankKeeper.AppendSendRestriction(k.GuildBankDenomSendRestriction)
	fundRedelegationAccount(t, a, ctx, pool, coins)
	a.BankKeeper.AppendSendRestriction(k.VoucherSendRestriction)
	ms := keeper.NewMsgServerImpl(k)
	_, err := ms.ProviderDelete(ctx, &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id})
	require.NoError(t, err)
	require.Equal(t, coins[:1], a.BankKeeper.GetAllBalances(ctx, pool))
	cc := k.NewCurrentContext(ctx)
	require.ErrorContains(t, cc.GetGuild(guild.Id).BankConfiscateAndBurn(math.OneInt(), pool.String()), "provider_pool")
	require.Equal(t, coins[:1], a.BankKeeper.GetAllBalances(ctx, pool))
	resp, err := ms.ProviderRecoverBalance(ctx, &types.MsgProviderRecoverBalance{Creator: p.Creator, ProviderId: id})
	require.NoError(t, err)
	require.False(t, resp.Incomplete)
	_, _, indexed := k.GetProviderPoolAddress(ctx, pool.String())
	require.False(t, indexed)
	vault, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, vault))
}
