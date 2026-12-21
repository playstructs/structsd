package structs_test

import (
	"testing"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"
	keepertest "structs/testutil/keeper"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

func vaultGenesisFixture() *types.GenesisState {
	state := types.DefaultGenesis()
	state.PlayerList = []types.Player{{Id: "1-1", Index: 1}, {Id: "1-2", Index: 2}}
	state.PlayerCount = 3
	guild := types.CreateEmptyGuild()
	guild.Id = "0-1"
	guild.Index = 1
	guild.Owner = "1-1"
	state.GuildList = []types.Guild{guild}
	state.GuildCount = 2
	state.VaultOwnerList = []string{"1-1", "0-1"}
	return state
}

func TestGenesisVaultsRoundTripAndPreserveAuthAccountNumbers(t *testing.T) {
	state := vaultGenesisFixture()
	require.NoError(t, state.ValidateVaultOwners())
	k, ctx := keepertest.StructsKeeper(t)
	address, err := types.VaultAddress("1-1")
	require.NoError(t, err)
	// Auth genesis precedes Structs genesis in the app. A restored account must
	// retain its original number rather than consume the sequence again.
	k.AccountKeeper().SetAccount(ctx, authtypes.NewBaseAccount(address, nil, 77, 0))
	structs.InitGenesis(ctx, k, *state)
	require.Equal(t, uint64(77), k.AccountKeeper().GetAccount(ctx, address).GetAccountNumber())
	for _, id := range state.VaultOwnerList {
		address, err := types.VaultAddress(id)
		require.NoError(t, err)
		owner, found := k.GetVaultOwner(ctx, address)
		require.True(t, found)
		require.Equal(t, id, owner)
		require.Zero(t, k.GetPlayerIndexFromAddress(ctx, address.String()))
	}
	inactive, err := types.VaultAddress("1-2")
	require.NoError(t, err)
	require.Nil(t, k.AccountKeeper().GetAccount(ctx, inactive), "unprovisioned owners stay unprovisioned")
	exported := structs.ExportGenesis(ctx, k)
	require.Equal(t, []string{"0-1", "1-1", "12-1"}, exported.VaultOwnerList)
	require.Equal(t, []types.FleetDepot{types.NewFleetDepot("0-1")}, exported.FleetDepotList)
	k2, ctx2 := keepertest.StructsKeeper(t)
	structs.InitGenesis(ctx2, k2, *exported)
	again := structs.ExportGenesis(ctx2, k2)
	require.Equal(t, exported.VaultOwnerList, again.VaultOwnerList)
	for _, id := range again.VaultOwnerList {
		address, err := types.VaultAddress(id)
		require.NoError(t, err)
		_, found := k2.GetVaultOwner(ctx2, address)
		require.True(t, found)
	}
}

func TestGenesisRejectsInvalidVaultOwnersBeforeImport(t *testing.T) {
	for _, ids := range [][]string{{"1-1", "1-1"}, {"1-999"}, {"0-999"}, {"3-1"}, {"1-01"}} {
		state := vaultGenesisFixture()
		state.VaultOwnerList = ids
		require.Error(t, state.ValidateVaultOwners())
		k, ctx := keepertest.StructsKeeper(t)
		require.Panics(t, func() { structs.InitGenesis(ctx, k, *state) })
		_, found := k.GetPlayer(ctx, "1-1")
		require.False(t, found)
	}
}

func TestGenesisVaultProvisioningOrderDoesNotDependOnInputOrder(t *testing.T) {
	for _, ids := range [][]string{{"1-1", "0-1"}, {"0-1", "1-1"}} {
		state := vaultGenesisFixture()
		state.VaultOwnerList = ids
		k, ctx := keepertest.StructsKeeper(t)
		structs.InitGenesis(ctx, k, *state)
		guild, _ := types.VaultAddress("0-1")
		player, _ := types.VaultAddress("1-1")
		require.Less(t, k.AccountKeeper().GetAccount(ctx, guild).GetAccountNumber(), k.AccountKeeper().GetAccount(ctx, player).GetAccountNumber())
	}
}

func TestFleetDepotExportResumesClosingStation(t *testing.T) {
	state := vaultGenesisFixture()
	state.SubstationList = []types.Substation{{Id: "4-1", Owner: "0-1", DeletionPending: true}}
	state.PlayerList[0].SubstationId = "4-1"
	d := types.NewFleetDepot("0-1")
	d.Listings[7].Stock = 2
	d.Listings[7].Maximum = 1
	d.Listings[7].Ask = 100
	d.SubstationId = "4-1"
	state.FleetDepotList = []types.FleetDepot{d}
	state.VaultOwnerList = append(state.VaultOwnerList, d.Id)
	state.PermissionList = []*types.PermissionRecord{{PermissionId: "12-1@1-2", Value: 16}}
	state.GuildRankPermissionList = []*types.GuildRankPermissionRecord{{ObjectId: "12-1", GuildId: "0-1", Permissions: 16, Rank: 5}}
	for pass := 0; pass < 2; pass++ {
		k, ctx := keepertest.StructsKeeper(t)
		structs.InitGenesis(ctx, k, *state)
		require.NoError(t, k.AuditFleetDepots(ctx))
		require.Equal(t, uint64(2), k.NewCurrentContext(ctx).GetSubstation("4-1").GetConnectionCount())
		view, err := k.FleetDepot(ctx, &types.QueryFleetDepotRequest{DepotId: d.Id})
		require.NoError(t, err)
		require.Equal(t, uint64(600000), view.View.Shortage)
		require.Zero(t, view.View.Supply)
		require.True(t, view.View.Closing)
		state = structs.ExportGenesis(ctx, k)
		require.Equal(t, []types.FleetDepot{d}, state.FleetDepotList)
		require.NoError(t, state.ValidateDepots())
		require.Len(t, state.GuildRankPermissionList, 1)
		require.Equal(t, uint64(5), state.GuildRankPermissionList[0].Rank)
		require.Equal(t, types.PermTokenTransfer, k.GetPermissionsByBytes(ctx, []byte("12-1@1-2")))
		cc := k.NewCurrentContext(ctx)
		cc.GridCascade()
		cc.CommitAll()
		view, err = k.FleetDepot(ctx, &types.QueryFleetDepotRequest{DepotId: d.Id})
		require.NoError(t, err)
		require.Empty(t, view.View.Depot.SubstationId)
		require.Equal(t, uint64(600000), view.View.Draw)
		require.NoError(t, k.AuditFleetDepots(ctx))
	}
}
