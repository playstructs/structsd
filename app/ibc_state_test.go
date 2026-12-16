package app_test

import (
	"encoding/json"
	"testing"
	"time"

	"cosmossdk.io/log"
	circuittypes "cosmossdk.io/x/circuit/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// fundLegacyPool seeds pre-policy balances before the pool is indexed.
// Restore the index before exercising any handler, keeping bank hooks intact.
func fundLegacyPool(t *testing.T, a *app.App, ctx sdk.Context, pool sdk.AccAddress, coins sdk.Coins) {
	t.Helper()
	k := a.StructsKeeper
	id, kind, ok := k.GetProviderPoolAddress(ctx, pool.String())
	require.True(t, ok)
	k.RemoveProviderPoolAddress(ctx, pool.String())
	defer k.SetProviderPoolAddress(ctx, pool.String(), id, kind)
	fundRedelegationAccount(t, a, ctx, pool, coins)
}

func newIBCImportApp(t *testing.T) *app.App {
	t.Helper()
	a, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, sim.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
	require.NoError(t, err)
	return a
}

func TestIBCCircuitImport(t *testing.T) {
	for _, tc := range []struct {
		g      circuittypes.GenesisState
		reason string
	}{
		{circuittypes.GenesisState{AccountPermissions: []*circuittypes.GenesisAccountPermissions{{Permissions: &circuittypes.Permissions{Level: circuittypes.Permissions_LEVEL_SUPER_ADMIN}}}}, "circuit permissions must be empty"},
		{circuittypes.GenesisState{DisabledTypeUrls: []string{sdk.MsgTypeURL(&channel.MsgTimeout{})}}, "invalid circuit pause"},
	} {
		a := newIBCImportApp(t)
		g := a.DefaultGenesis()
		g[circuittypes.ModuleName] = a.AppCodec().MustMarshalJSON(&tc.g)
		raw, err := json.Marshal(g)
		require.NoError(t, err)
		_, err = a.InitChain(&abci.RequestInitChain{ChainId: jailGateChainID, InitialHeight: 1, AppStateBytes: raw, ConsensusParams: sim.DefaultConsensusParams})
		require.ErrorContains(t, err, tc.reason)
	}
}

func TestIBCRecoveryRestart(t *testing.T) {
	a, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := a.StructsKeeper
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(id, p.Owner), types.PermProviderAll)
	pool := keeper.GetProviderCollateralPoolLocation(id)
	coins := junkVouchers(keeper.MaxSweepDenoms + 1)
	fundLegacyPool(t, a, ctx, pool, coins)
	_, err := keeper.NewMsgServerImpl(k).ProviderDelete(ctx, &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id})
	require.NoError(t, err)
	require.Equal(t, coins[:1], a.BankKeeper.GetAllBalances(ctx, pool))
	send := sdk.MsgTypeURL(&tr.MsgTransfer{})
	require.NoError(t, a.CircuitBreakerKeeper.DisableList.Set(ctx, send))
	_, err = a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime()})
	require.NoError(t, err)
	_, err = a.Commit()
	require.NoError(t, err)
	exported, err := a.ExportAppStateAndValidators(false, nil, nil)
	require.NoError(t, err)
	b := newIBCImportApp(t)
	when := ctx.BlockTime().Add(time.Second)
	_, err = b.InitChain(&abci.RequestInitChain{AppStateBytes: exported.AppState, ChainId: jailGateChainID, InitialHeight: exported.Height, Time: when, ConsensusParams: &exported.ConsensusParams})
	require.NoError(t, err)
	c := b.NewContextLegacy(false, cmtproto.Header{Height: exported.Height, ChainID: jailGateChainID, Time: when})
	disabled, err := b.CircuitBreakerKeeper.DisableList.Has(c, send)
	require.NoError(t, err)
	require.True(t, disabled)
	view, err := b.StructsKeeper.SweepPreview(c, &types.QuerySweepPreviewRequest{Address: pool.String()})
	require.NoError(t, err)
	require.Equal(t, id, view.ProviderId)
	require.Equal(t, p.Owner, view.OwnerId)
	require.Equal(t, coins[:1], view.Coins)
	require.False(t, view.Incomplete)
	vault, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	ms := keeper.NewMsgServerImpl(b.StructsKeeper)
	req := &types.MsgProviderRecoverBalance{Creator: p.Creator, ProviderId: id}
	b.BankKeeper.SetSendEnabled(c, coins[0].Denom, false)
	_, err = ms.ProviderRecoverBalance(c, req)
	require.ErrorContains(t, err, "send transactions are disabled")
	require.Equal(t, coins[:1], b.BankKeeper.GetAllBalances(c, pool))
	b.BankKeeper.SetSendEnabled(c, coins[0].Denom, true)
	resp, err := ms.ProviderRecoverBalance(c, req)
	require.NoError(t, err)
	require.False(t, resp.Incomplete)
	require.Equal(t, coins, b.BankKeeper.GetAllBalances(c, vault))
	require.Empty(t, b.StructsKeeper.GetAllProviderRecoveries(c))
}

func TestIBCPoolCurrencies(t *testing.T) {
	a, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := a.StructsKeeper
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	p.Rate = sdk.NewInt64Coin("uguild.0-1", 3)
	_, err := k.SetProvider(ctx, p)
	require.NoError(t, err)
	other := "10-999"
	k.IndexProviderPoolAddresses(ctx, other)
	p.Id = other
	p.Rate = sdk.NewInt64Coin("ualpha", 1)
	_, err = k.SetProvider(ctx, p)
	require.NoError(t, err)
	from, _, _ := newTransferPlayer(t, a, ctx)
	alpha := sdk.NewInt64Coin("ualpha", 1)
	guild := sdk.NewInt64Coin("uguild.0-1", 1)
	wrong := sdk.NewInt64Coin("uguild.0-2", 1)
	fundRedelegationAccount(t, a, ctx, from, sdk.NewCoins(alpha, guild, wrong))
	collateral, earnings := keeper.GetProviderCollateralPoolLocation(id), keeper.GetProviderEarningsPoolLocation(id)
	for _, pool := range []sdk.AccAddress{collateral, earnings} {
		c, _ := ctx.CacheContext()
		require.ErrorContains(t, a.BankKeeper.SendCoins(c, from, pool, sdk.NewCoins(alpha, guild, wrong)), "provider_currency_not_accepted")
		require.Empty(t, a.BankKeeper.GetAllBalances(c, pool))
	}
	require.NoError(t, a.BankKeeper.SendCoins(ctx, from, collateral, sdk.NewCoins(alpha, guild)))
	require.NoError(t, a.BankKeeper.SendCoins(ctx, collateral, earnings, sdk.NewCoins(guild)))
	c, _ := ctx.CacheContext()
	require.ErrorContains(t, a.BankKeeper.SendCoins(c, earnings, keeper.GetProviderCollateralPoolLocation(other), sdk.NewCoins(guild)), "provider_currency_not_accepted")
	_, err = k.VoucherSendRestriction(ctx, earnings, keeper.GetProviderEarningsPoolLocation(other), junkVouchers(1))
	require.ErrorContains(t, err, "voucher_not_accepted")
}

// A provider's former operator need not retain standing on a guild. Ownership
// changes must not redirect the payout or leave old signers able to trigger it.
func TestIBCGuildRecoveryUsesLiveAuthority(t *testing.T) {
	a, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := a.StructsKeeper
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	guild := types.CreateEmptyGuild()
	guild.Id, guild.Index, guild.Owner, guild.Creator = "0-991", 991, p.Owner, p.Creator
	k.SetGuild(ctx, guild)
	k.SetPermissionsByBytes(ctx, keeper.GetObjectPermissionIDBytes(id, p.Owner), types.PermProviderAll)
	p.Owner = guild.Id
	_, err := k.SetProvider(ctx, p)
	require.NoError(t, err)
	coins := junkVouchers(keeper.MaxSweepDenoms + 1)
	pool := keeper.GetProviderEarningsPoolLocation(id)
	fundLegacyPool(t, a, ctx, pool, coins)
	server := keeper.NewMsgServerImpl(k)
	request := &types.MsgProviderRecoverBalance{Creator: p.Creator, ProviderId: id}
	_, err = server.ProviderRecoverBalance(ctx, request)
	require.Error(t, err)
	_, err = server.ProviderDelete(ctx, &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id})
	require.NoError(t, err)
	next, _, owner := newTransferPlayer(t, a, ctx)
	guild.Owner = owner
	k.SetGuild(ctx, guild)
	_, err = server.ProviderRecoverBalance(ctx, request)
	require.Error(t, err)
	request.Creator = next.String()
	_, err = server.ProviderRecoverBalance(ctx, request)
	require.NoError(t, err)
	vault, err := types.VaultAddress(guild.Id)
	require.NoError(t, err)
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, vault))
	require.Empty(t, a.BankKeeper.GetAllBalances(ctx, pool))
	require.Empty(t, a.BankKeeper.GetAllBalances(ctx, next))
}

func TestIBCRecoveryGenesisValidation(t *testing.T) {
	r := types.ProviderRecovery{OwnerId: "1-2", ProviderId: "10-1", RateDenom: "ualpha"}
	g := types.GenesisState{ProviderCount: 2, PlayerList: []types.Player{{Id: r.OwnerId, Index: 2}}, ProviderRecoveries: []types.ProviderRecovery{r}}
	require.NoError(t, g.ValidateVaultOwners())
	for _, id := range []string{"", "1-1", "10-0", "10-01", "10-2", "10-1-2"} {
		g.ProviderRecoveries[0].ProviderId = id
		require.Error(t, g.ValidateVaultOwners())
	}
	g.ProviderRecoveries[0] = r
	g.ProviderRecoveries[0].OwnerId = "1-3"
	require.Error(t, g.ValidateVaultOwners())
	g.ProviderRecoveries = []types.ProviderRecovery{r, r}
	require.Error(t, g.ValidateVaultOwners())
	g.ProviderRecoveries = []types.ProviderRecovery{r}
	g.ProviderList = []types.Provider{{Id: r.ProviderId, Index: 1}}
	require.Error(t, g.ValidateVaultOwners())
}
