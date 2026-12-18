package app_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"cosmossdk.io/log"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/types"
)

func TestSkippedFleetDepotSurvivesUpgradeAndRestart(t *testing.T) {
	for _, partial := range []bool{false, true} {
		for _, zero := range []bool{false, true} {
			t.Run(fmt.Sprintf("partial=%v/zero=%v", partial, zero), func(t *testing.T) {
				original, ctx := setupJailGateApp(t)
				k := original.StructsKeeper
				_, _, player := newTransferPlayer(t, original, ctx)
				vaults, err := k.NewCurrentContext(ctx).EnsureVaults(player)
				require.NoError(t, err)
				g := types.CreateEmptyGuild()
				g.Id, g.Index, g.Owner = "0-42", 42, player
				k.SetGuild(ctx, g)
				address, err := types.VaultAddress("12-42")
				require.NoError(t, err)
				coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 19))
				fundRedelegationAccount(t, original, ctx, address, coins)
				account := original.AccountKeeper.GetAccount(ctx, address)
				var expected []types.FleetDepot
				if partial {
					// A stray reverse index must not transfer ownership to the
					// guild or damage the player's real vault.
					ctx.KVStore(original.GetKey(types.StoreKey)).Set(append([]byte(types.VaultOwnerKey), address...), []byte(player))
					g.Id, g.Index = "0-43", 43
					k.SetGuild(ctx, g)
					expected = []types.FleetDepot{types.NewFleetDepot(g.Id)}
				} else {
					// Every guild is skipped. Legacy backfill would try to
					// provision this incompatible account again on import.
					require.NoError(t, account.SetSequence(1))
					original.AccountKeeper.SetAccount(ctx, account)
				}
				k.SetGuildCount(ctx, g.Index+1)
				keepers := delegationUpgradeKeepers(original)
				keepers.CircuitKeeper = &original.CircuitBreakerKeeper
				handler := v24.CreateUpgradeHandler(original.ModuleManager, original.Configurator(), keepers)
				_, err = handler(ctx, upgradetypes.Plan{Name: v24.UpgradeName}, original.ModuleManager.GetVersionMap())
				require.NoError(t, err)
				require.Equal(t, []string{"0-42"}, k.GetSkippedFleetDepotGuilds(ctx))
				require.ErrorContains(t, k.AuditFleetDepots(ctx), "guild 0-42: fleet depot skipped")
				_, err = original.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime()})
				require.NoError(t, err)
				_, err = original.Commit()
				require.NoError(t, err)
				exported, err := original.ExportAppStateAndValidators(zero, nil, nil)
				require.NoError(t, err)
				var state map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(exported.AppState, &state))
				var gs types.GenesisState
				original.AppCodec().MustUnmarshalJSON(state[types.ModuleName], &gs)
				require.NoError(t, gs.Validate())
				require.Equal(t, []string{"0-42"}, gs.SkippedFleetDepotGuilds)
				require.NotContains(t, gs.VaultOwnerList, "12-42")

				restarted, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, sim.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
				require.NoError(t, err)
				now := ctx.BlockTime().Add(time.Second)
				_, err = restarted.InitChain(&abci.RequestInitChain{AppStateBytes: exported.AppState, ChainId: jailGateChainID, InitialHeight: exported.Height, Time: now, ConsensusParams: &exported.ConsensusParams})
				require.NoError(t, err)
				_, err = restarted.FinalizeBlock(&abci.RequestFinalizeBlock{Height: max(int64(1), exported.Height), Time: now})
				require.NoError(t, err)
				_, err = restarted.Commit()
				require.NoError(t, err)
				current := restarted.NewContext(true)
				k = restarted.StructsKeeper
				require.Equal(t, []string{"0-42"}, k.GetSkippedFleetDepotGuilds(current))
				require.Equal(t, expected, k.GetAllFleetDepots(current))
				require.ErrorContains(t, k.AuditFleetDepots(current), "guild 0-42: fleet depot skipped")
				_, err = k.NewCurrentContext(current).GetExistingFleetDepot("12-42")
				require.Error(t, err)
				_, found := k.GetVaultOwner(current, address)
				require.False(t, found)
				owner, found := k.GetVaultOwner(current, vaults[0])
				require.True(t, found)
				require.Equal(t, player, owner)
				restored := restarted.AccountKeeper.GetAccount(current, address)
				require.Equal(t, account.GetAccountNumber(), restored.GetAccountNumber())
				require.Equal(t, account.GetSequence(), restored.GetSequence())
				require.Equal(t, coins, restarted.BankKeeper.GetAllBalances(current, address))
			})
		}
	}
}

func TestFleetDepotMigrationKeepsUnresolvedVaultCorruptionVisible(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	_, _, player := newTransferPlayer(t, a, ctx)
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-42", 42, player
	k.SetGuild(ctx, g)
	address, err := types.VaultAddress("12-42")
	require.NoError(t, err)
	key := append([]byte(types.VaultOwnerKey), address...)
	store := ctx.KVStore(a.GetKey(types.StoreKey))
	store.Set(key, []byte("invalid-owner"))
	k.MigrateFleetDepots(ctx)
	require.Equal(t, []byte("invalid-owner"), store.Get(key))
	_, err = k.GetVaultOwnersForExport(ctx)
	require.Error(t, err)
	require.Error(t, k.InitFleetDepots(ctx, []types.Guild{g}, nil, true))
	require.Equal(t, []string{g.Id}, k.GetSkippedFleetDepotGuilds(ctx))

	// Simulate a coordinated repair of the bad key at this empty address.
	store.Delete(key)
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, nil, true))
	require.Empty(t, k.GetSkippedFleetDepotGuilds(ctx))
	require.NoError(t, k.AuditFleetDepots(ctx))
}
