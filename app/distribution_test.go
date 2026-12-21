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
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	distrkeeper "github.com/cosmos/cosmos-sdk/x/distribution/keeper"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// A withdrawal preference is valid until the guild acquires its depot.
// Include a pre-existing balance so any change to custody is visible.
func provisionRewardDepot(t *testing.T, a *app.App, ctx sdk.Context, owner string, delegators ...sdk.AccAddress) sdk.AccAddress {
	t.Helper()
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-42", 42, owner
	depot, err := types.VaultAddress(types.DepotID(g.Id))
	require.NoError(t, err)
	fundRedelegationAccount(t, a, ctx, depot, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 7)))
	for _, d := range delegators {
		require.NoError(t, a.DistrKeeper.SetWithdrawAddr(ctx, d, depot))
		addr, err := a.DistrKeeper.GetDelegatorWithdrawAddr(ctx, d)
		require.NoError(t, err)
		require.Equal(t, depot, addr)
	}
	a.StructsKeeper.SetGuild(ctx, g)
	a.StructsKeeper.SetGuildCount(ctx, g.Index+1)
	require.NoError(t, a.StructsKeeper.InitFleetDepots(ctx, []types.Guild{g}, nil, true))
	return depot
}

func requireDepotBalance(t *testing.T, a *app.App, ctx sdk.Context, depot sdk.AccAddress) {
	t.Helper()
	require.Equal(t, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 7)), a.BankKeeper.GetAllBalances(ctx, depot))
}

func allocateDepotTestRewards(t *testing.T, a *app.App, ctx sdk.Context, val sdk.ValAddress, denom string) {
	t.Helper()
	rewards := sdk.NewCoins(sdk.NewInt64Coin(denom, 1_000_000))
	require.NoError(t, a.BankKeeper.MintCoins(ctx, types.ModuleName, rewards))
	require.NoError(t, a.BankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, distrtypes.ModuleName, rewards))
	validator, err := a.StakingKeeper.GetValidator(ctx, val)
	require.NoError(t, err)
	require.NoError(t, a.DistrKeeper.AllocateTokensToValidator(ctx, validator, sdk.NewDecCoinsFromCoins(rewards...)))
}

func previewDepotRewards(t *testing.T, a *app.App, ctx sdk.Context, owner sdk.AccAddress, val sdk.ValAddress) sdk.Coins {
	t.Helper()
	preview, _ := ctx.CacheContext()
	rewards, err := a.DistrKeeper.WithdrawDelegationRewards(preview, owner, val)
	require.NoError(t, err)
	require.True(t, rewards.IsAllPositive())
	return rewards
}

func TestFleetDepotWithdrawalDuringRevocationAndDowntime(t *testing.T) {
	a, ctx := setupJailGateAppWithValidators(t, 2)
	validators, err := a.StakingKeeper.GetLastValidators(ctx)
	require.NoError(t, err)
	src, err := sdk.ValAddressFromBech32(validators[0].OperatorAddress)
	require.NoError(t, err)
	dst, err := sdk.ValAddressFromBech32(validators[1].OperatorAddress)
	require.NoError(t, err)
	denom, err := a.StakingKeeper.BondDenom(ctx)
	require.NoError(t, err)
	primary, secondary, owner := newTransferPlayer(t, a, ctx)
	server := stakingkeeper.NewMsgServerImpl(a.StakingKeeper)
	delegate(t, a, ctx, server, denom, secondary, src, math.NewInt(2_000_000))
	delegate(t, a, ctx, server, denom, primary, src, math.NewInt(2_000_000))
	historical, err := a.StakingKeeper.GetValidator(ctx, src)
	require.NoError(t, err)
	consensus, err := historical.GetConsAddr()
	require.NoError(t, err)
	power := historical.GetConsensusPower(a.StakingKeeper.PowerReduction(ctx))
	_, err = server.BeginRedelegate(ctx, stakingtypes.NewMsgBeginRedelegate(primary.String(), src.String(), dst.String(), sdk.NewInt64Coin(denom, 1_000_000)))
	require.NoError(t, err)
	depot := provisionRewardDepot(t, a, ctx, owner, primary, secondary)
	allocateDepotTestRewards(t, a, ctx, src, denom)
	allocateDepotTestRewards(t, a, ctx, dst, denom)
	height := ctx.BlockHeight()
	ctx = ctx.WithBlockHeight(height + 1)

	t.Run("explicit withdrawal", func(t *testing.T) {
		for _, recipient := range []sdk.AccAddress{secondary, primary} {
			c, _ := ctx.CacheContext()
			// First use the fallback. Then replace the stale preference
			// with an ordinary destination and pay that address instead.
			if !recipient.Equals(secondary) {
				require.NoError(t, a.DistrKeeper.SetWithdrawAddr(c, secondary, recipient))
			}
			before := a.BankKeeper.GetAllBalances(c, recipient)
			rewards, err := a.DistrKeeper.WithdrawDelegationRewards(c, secondary, src)
			require.NoError(t, err)
			require.True(t, rewards.IsAllPositive())
			require.Equal(t, before.Add(rewards...), a.BankKeeper.GetAllBalances(c, recipient))
			requireDepotBalance(t, a, c, depot)
		}
	})
	t.Run("revoke", func(t *testing.T) {
		c, _ := ctx.CacheContext()
		vault, err := types.VaultAddress(owner)
		require.NoError(t, err)
		want := a.BankKeeper.GetAllBalances(c, vault).Add(previewDepotRewards(t, a, c, secondary, src)...)
		_, err = keeper.NewMsgServerImpl(a.StructsKeeper).AddressRevoke(c, &types.MsgAddressRevoke{
			Creator: primary.String(), Address: secondary.String(),
		})
		require.NoError(t, err)
		require.Equal(t, want, a.BankKeeper.GetAllBalances(c, vault))
		require.Empty(t, a.BankKeeper.GetAllBalances(c, secondary))
		require.Zero(t, a.StructsKeeper.GetPlayerIndexFromAddress(c, secondary.String()))
		require.Zero(t, a.StructsKeeper.GetPermissionsByBytes(c, keeper.GetAddressPermissionIDBytes(secondary.String())))
		requireDepotBalance(t, a, c, depot)
		requireStakingAndDistributionHealthy(t, a, c)
	})
	t.Run("downtime", func(t *testing.T) {
		c, _ := ctx.CacheContext()
		want := a.BankKeeper.GetAllBalances(c, primary).Add(previewDepotRewards(t, a, c, primary, dst)...)
		supply := a.BankKeeper.GetSupply(c, denom).Amount
		fraction := math.LegacyNewDecWithPrec(1, 1)
		err := a.SlashingKeeper.SlashWithInfractionReason(c, consensus, fraction, power, height, stakingtypes.Infraction_INFRACTION_DOWNTIME)
		require.NoError(t, err)
		require.Equal(t, want, a.BankKeeper.GetAllBalances(c, primary))
		burned := supply.Sub(a.BankKeeper.GetSupply(c, denom).Amount)
		require.Equal(t, fraction.MulInt(a.StakingKeeper.TokensFromConsensusPower(c, power)).TruncateInt(), burned)
		requireDepotBalance(t, a, c, depot)
		requireStakingAndDistributionHealthy(t, a, c)
	})
}

func TestFleetDepotWithdrawalPreferenceSurvivesRestart(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	primary, secondary, owner := newTransferPlayer(t, a, ctx)
	depot := provisionRewardDepot(t, a, ctx, owner, primary)
	require.NoError(t, a.DistrKeeper.SetWithdrawAddr(ctx, secondary, primary))
	server := distrkeeper.NewMsgServerImpl(a.DistrKeeper)
	_, err := server.SetWithdrawAddress(ctx, &distrtypes.MsgSetWithdrawAddress{
		DelegatorAddress: secondary.String(), WithdrawAddress: depot.String(),
	})
	require.ErrorIs(t, err, sdkerrors.ErrUnauthorized)
	check := func(t *testing.T, a *app.App, ctx sdk.Context) {
		t.Helper()
		for _, delegator := range []sdk.AccAddress{primary, secondary} {
			addr, err := a.DistrKeeper.GetDelegatorWithdrawAddr(ctx, delegator)
			require.NoError(t, err)
			require.Equal(t, primary, addr)
		}
		// The old preference is retained for export. Its effective address
		// follows the depot index, including after re-import.
		require.Equal(t, depot.Bytes(), ctx.KVStore(a.GetKey(distrtypes.StoreKey)).Get(distrtypes.GetDelegatorWithdrawAddrKey(primary)))
		requireDepotBalance(t, a, ctx, depot)
		require.ErrorIs(t, a.DistrKeeper.SetWithdrawAddr(ctx, secondary, depot), sdkerrors.ErrUnauthorized)
		c, _ := ctx.CacheContext()
		require.ErrorContains(t, a.BankKeeper.SendCoins(c, depot, primary, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))), "restricted_vault")
	}
	check(t, a, ctx)
	_, err = a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime()})
	require.NoError(t, err)
	_, err = a.Commit()
	require.NoError(t, err)
	for _, zero := range []bool{false, true} {
		t.Run(map[bool]string{false: "preserved", true: "zero"}[zero], func(t *testing.T) {
			exported, err := a.ExportAppStateAndValidators(zero, nil, nil)
			require.NoError(t, err)
			b, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, sim.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
			require.NoError(t, err)
			defer b.Close()
			now := ctx.BlockTime().Add(time.Second)
			_, err = b.InitChain(&abci.RequestInitChain{AppStateBytes: exported.AppState, ChainId: jailGateChainID, InitialHeight: exported.Height, Time: now, ConsensusParams: &exported.ConsensusParams})
			require.NoError(t, err)
			check(t, b, b.NewContext(false))
		})
	}
}
