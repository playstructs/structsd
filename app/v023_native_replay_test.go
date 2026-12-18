package app_test

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"structs/app"
	keeperlib "structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Opt-in companion to tests/run_v023_upgrade_rehearsal.py. Replay the same
// stopped, pre-upgrade application DB twice with identical synthetic ABCI input.
// The source is copied, never opened. No consensus keys or network are needed.
// Native halt/restart is tested separately by the Python runner.
func TestV23NativeCheckpointDeterministicReplay(t *testing.T) {
	root := os.Getenv("STRUCTS_V023_REHEARSAL")
	if root == "" {
		t.Skip("set STRUCTS_V023_REHEARSAL to a completed fresh-chain rehearsal")
	}
	data, err := os.ReadFile(filepath.Join(root, "upgrade-headers.json"))
	require.NoError(t, err)
	var headers []struct {
		ChainID string    `json:"chain_id"`
		Time    time.Time `json:"time"`
	}
	require.NoError(t, json.Unmarshal(data, &headers))
	require.GreaterOrEqual(t, len(headers), 2)
	replayUpgrade(t, root, "v0.23.0", headers[0].ChainID, headers[0].Time, nil)
}

func TestV24NativeCheckpointDeterministicReplay(t *testing.T) {
	root := os.Getenv("STRUCTS_V024_REHEARSAL")
	if root == "" {
		t.Skip("set STRUCTS_V024_REHEARSAL to a completed fresh-chain rehearsal")
	}
	data, err := os.ReadFile(filepath.Join(root, "upgrade-block.json"))
	require.NoError(t, err)
	var block struct {
		ID struct {
			Hash string `json:"hash"`
		} `json:"block_id"`
		Block struct {
			Header struct {
				ChainID string    `json:"chain_id"`
				Time    time.Time `json:"time"`
			} `json:"header"`
		} `json:"block"`
	}
	require.NoError(t, json.Unmarshal(data, &block))
	hash, err := hex.DecodeString(block.ID.Hash)
	require.NoError(t, err)
	require.Len(t, hash, 32)
	header := block.Block.Header
	require.Equal(t, "structs-local-v024-rehearsal", header.ChainID)
	replayUpgrade(t, root, "v0.24.0", header.ChainID, header.Time.Add(-time.Second), hash)
}

func openReplayCopy(t *testing.T, home, chain string) *app.App {
	t.Helper()
	options := simtestutil.AppOptionsMap{flags.FlagHome: home}
	database, err := dbm.NewDB("application", dbm.GoLevelDBBackend, filepath.Join(home, "data"))
	require.NoError(t, err)
	instance, err := app.New(log.NewNopLogger(), database, nil, true, options, baseapp.SetChainID(chain))
	require.NoError(t, err)
	return instance
}

// The replay uses synthetic blocks. Check the actual settled, restarted chain
// separately, without opening its original DB or copying validator keys.
func TestV24NativeRestartInvariants(t *testing.T) {
	root := os.Getenv("STRUCTS_V024_REHEARSAL")
	if root == "" {
		t.Skip("set STRUCTS_V024_REHEARSAL to a completed fresh-chain rehearsal")
	}
	data, err := os.ReadFile(filepath.Join(root, "result.json"))
	require.NoError(t, err)
	var result struct {
		Upgrade int64 `json:"upgrade_height"`
		Final   int64 `json:"final_height"`
		Restart bool  `json:"restart_verified"`
	}
	require.NoError(t, json.Unmarshal(data, &result))
	require.True(t, result.Restart)
	require.Positive(t, result.Upgrade)
	require.Greater(t, result.Final, result.Upgrade)

	const chain = "structs-local-v024-rehearsal"
	home := t.TempDir()
	require.NoError(t, os.CopyFS(filepath.Join(home, "data", "application.db"),
		os.DirFS(filepath.Join(root, "chain", "data", "application.db"))))
	instance := openReplayCopy(t, home, chain)
	t.Cleanup(func() { require.NoError(t, instance.Close()) })
	// The node can commit another block between sampling the export height and stopping.
	height := instance.LastBlockHeight()
	require.GreaterOrEqual(t, height, result.Final)
	ctx := instance.NewUncachedContext(false, cmtproto.Header{ChainID: chain, Height: height})
	done, err := instance.UpgradeKeeper.GetDoneHeight(ctx, "v0.24.0")
	require.NoError(t, err)
	require.Equal(t, result.Upgrade, done)
	requireNativeAccounting(t, instance, ctx, "v0.24.0")
}

// Operators can check a stopped, migrated copy without running the local
// rehearsal or opening the source database. Only the application DB is needed.
func TestV24MigratedCopyInvariants(t *testing.T) {
	root := os.Getenv("STRUCTS_V024_MIGRATED_HOME")
	if root == "" {
		t.Skip("set STRUCTS_V024_MIGRATED_HOME to an isolated, stopped v0.24.0 node home")
	}
	chain := os.Getenv("STRUCTS_V024_CHAIN_ID")
	require.NotEmpty(t, chain, "set STRUCTS_V024_CHAIN_ID to the original chain ID")
	home := t.TempDir()
	require.NoError(t, os.CopyFS(filepath.Join(home, "data", "application.db"),
		os.DirFS(filepath.Join(root, "data", "application.db"))))
	instance := openReplayCopy(t, home, chain)
	t.Cleanup(func() { require.NoError(t, instance.Close()) })
	height := instance.LastBlockHeight()
	ctx := instance.NewUncachedContext(false, cmtproto.Header{ChainID: chain, Height: height})
	done, err := instance.UpgradeKeeper.GetDoneHeight(ctx, "v0.24.0")
	require.NoError(t, err)
	require.Positive(t, done, "the source has not applied v0.24.0")
	require.LessOrEqual(t, done, height)
	requireNativeAccounting(t, instance, ctx, "v0.24.0")
}

func requireNativeAccounting(t *testing.T, instance *app.App, ctx sdk.Context, version string) {
	t.Helper()
	// These two invariants tolerate absent initialization on legacy chains.
	require.True(t, instance.StructsKeeper.ReactorDiversityReady(ctx))
	if version == "v0.24.0" {
		_, err := instance.StructsKeeper.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
		require.NoError(t, err)
	}
	// SDK v0.53 leaves the crisis registry empty. Populate only the test app.
	keeperlib.RegisterInvariants(instance.CrisisKeeper, instance.StructsKeeper)
	var checked []string
	for _, route := range instance.CrisisKeeper.Routes() {
		if route.ModuleName != types.ModuleName {
			continue
		}
		if version == "v0.23.0" {
			switch route.Route {
			case "fleet-defense-consistency", "fleet-depot-consistency", "production-accounting":
				continue
			case "provider-collateral-solvency":
				// v0.23.0 checks immediate claims. The checkpoint reserve
				// ledger is only initialized by the v0.24.0 migration.
				for _, p := range instance.StructsKeeper.GetAllProvider(ctx) {
					owed := instance.StructsKeeper.ProviderCollateralObligation(ctx, p)
					if owed.IsPositive() {
						pool := keeperlib.GetProviderCollateralPoolLocation(p.Id)
						held := instance.BankKeeper.SpendableCoin(ctx, pool, p.Rate.Denom).Amount
						require.Truef(t, held.GTE(owed), "provider %s holds %s but owes %s", p.Id, held, owed)
					}
				}
				checked = append(checked, route.Route)
				continue
			}
		}
		message, broken := route.Invar(ctx)
		if broken {
			t.Errorf("%s at height %d: %s", route.Route, ctx.BlockHeight(), message)
		}
		checked = append(checked, route.Route)
	}
	expected := []string{"reactor-diversity-consistency", "provider-collateral-solvency", "agreement-expiry-liveness", "vault-ownership-consistency"}
	if version == "v0.24.0" {
		expected = append(expected, "fleet-defense-consistency", "fleet-depot-consistency", "production-accounting")
	}
	require.ElementsMatch(t, expected, checked)
	requireStakingAndDistributionHealthy(t, instance, ctx)
	t.Logf("height %d checked %v, staking and distribution", ctx.BlockHeight(), checked)
}

func replayUpgrade(t *testing.T, root, version, chain string, start time.Time, upgradeHash []byte) {
	t.Helper()
	var outputs [][]byte
	for _, name := range []string{"deterministic-replay-1", "deterministic-replay-2"} {
		home := filepath.Join(root, name)
		require.NoError(t, os.Mkdir(home, 0700), "refuse to overwrite an earlier replay")
		target := filepath.Join(home, "data", "application.db")
		require.NoError(t, os.CopyFS(target, os.DirFS(filepath.Join(root, "checkpoint", "data", "application.db"))))
		instance := openReplayCopy(t, home, chain)
		height := instance.LastBlockHeight()
		ctx := instance.NewUncachedContext(false, cmtproto.Header{ChainID: chain, Height: height, Time: start})
		plan, err := instance.UpgradeKeeper.GetUpgradePlan(ctx)
		require.NoError(t, err)
		require.Equal(t, version, plan.Name)
		require.Equal(t, height+1, plan.Height)
		before := instance.StructsKeeper.GetAllPlanet(ctx)
		require.NotEmpty(t, before)
		var results []*abci.ResponseFinalizeBlock
		for i := int64(1); i <= 4; i++ {
			if i == 4 {
				require.NoError(t, instance.Close())
				instance = openReplayCopy(t, home, chain)
			}
			request := &abci.RequestFinalizeBlock{Height: height + i, Time: start.Add(time.Duration(i) * time.Second)}
			if i == 1 {
				request.Hash = upgradeHash
			}
			result, err := instance.FinalizeBlock(request)
			require.NoError(t, err)
			results = append(results, result)
			_, err = instance.Commit()
			require.NoError(t, err)
		}
		ctx = instance.NewUncachedContext(false, cmtproto.Header{ChainID: chain, Height: height + 4, Time: start.Add(4 * time.Second)})
		done, err := instance.UpgradeKeeper.GetDoneHeight(ctx, version)
		require.NoError(t, err)
		require.Equal(t, height+1, done)
		after := instance.StructsKeeper.GetAllPlanet(ctx)
		require.Len(t, after, len(before))
		for i := range before {
			require.True(t, types.IsPlanetSector(after[i].Sector))
			if version == "v0.23.0" {
				before[i].Sector = after[i].Sector
			} else if after[i].RaidOpening != nil {
				require.Equal(t, upgradeHash, after[i].RaidOpening.Header)
				before[i].RaidOpening = after[i].RaidOpening
			}
			require.Equal(t, before[i], after[i])
		}
		requireNativeAccounting(t, instance, ctx, version)
		exported, err := instance.ExportAppStateAndValidators(false, nil, nil)
		require.NoError(t, err)
		output, err := json.Marshal(struct {
			Blocks []*abci.ResponseFinalizeBlock `json:"blocks"`
			State  json.RawMessage               `json:"app_state"`
		}{results, json.RawMessage(exported.AppState)})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(home, "result.json"), output, 0600))
		outputs = append(outputs, output)
		require.NoError(t, instance.Close())
	}
	require.Equal(t, string(outputs[0]), string(outputs[1]), "identical input must produce identical hashes, events and exports")
}
