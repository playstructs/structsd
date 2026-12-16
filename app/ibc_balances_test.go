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
	for _, coin := range coins[len(coins)-keeper.MaxSweepDenoms:] {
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
				var err error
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
			a.BankKeeper.ClearSendRestriction()
			for _, pool := range []sdk.AccAddress{earnings, collateral} {
				fundRedelegationAccount(t, a, ctx, pool, junkVouchers(3000).Add(sdk.NewInt64Coin("ualpha", 11)))
			}
			a.BankKeeper.AppendSendRestriction(k.GuildBankDenomSendRestriction)
			a.BankKeeper.AppendSendRestriction(k.VoucherSendRestriction)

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
