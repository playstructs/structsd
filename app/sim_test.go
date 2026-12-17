package app_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/store"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/feegrant"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/server"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	simulationtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	"github.com/cosmos/cosmos-sdk/x/simulation"
	simcli "github.com/cosmos/cosmos-sdk/x/simulation/client/cli"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/cmd/structsd/cmd"
	"structs/x/structs/types"
)

const (
	SimAppChainID = "structs-simapp"
)

var FlagEnableStreamingValue bool

// Get flags every time the simulator is run
func init() {
	// Initialize SDK config with correct bech32 prefix before any modules are initialized
	cmd.InitSDKConfig()
	simcli.GetSimulatorFlags()
	flag.BoolVar(&FlagEnableStreamingValue, "EnableStreaming", false, "Enable streaming service")
}

// The SDK convenience helper signs with the cosmos prefix. Use the chain
// codec for both account and validator signers.
func simulationOperations(a *app.App, config simulationtypes.Config) []simulationtypes.WeightedOperation {
	txConfig := authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes)
	// SDK parameter-change proposals are forbidden on Structs. Generate
	// signaling proposals (no executable messages) and retain votes/deposits.
	state := module.SimulationState{
		Cdc: a.AppCodec(), TxConfig: txConfig, BondDenom: sdk.DefaultBondDenom,
		AppParams: make(simulationtypes.AppParams),
		ProposalMsgs: []simulationtypes.WeightedProposalMsg{
			simulation.NewWeightedProposalMsg("op_weight_signal", 10,
				func(*rand.Rand, sdk.Context, []simulationtypes.Account) sdk.Msg { return nil }),
		},
	}
	if config.ParamsFile != "" {
		data, err := os.ReadFile(config.ParamsFile)
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(data, &state.AppParams); err != nil {
			panic(err)
		}
	}
	ops := a.SimulationManager().WeightedOperations(state)
	for i, weighted := range ops {
		run := weighted.Op()
		ops[i] = simulation.NewWeightedOperation(weighted.Weight(), func(r *rand.Rand, base *baseapp.BaseApp, ctx sdk.Context, accounts []simulationtypes.Account, id string) (simulationtypes.OperationMsg, []simulationtypes.FutureOperation, error) {
			msg, next, err := run(r, base, ctx, accounts, id)
			// SDK generators do not model the Structs stake cap. Keep the
			// rejected message visible and propagate every other error.
			if !msg.OK && msg.Route == stakingtypes.ModuleName && errors.Is(err, types.ErrReactorStakeCapExceeded) {
				msg.Comment = err.Error()
				return msg, nil, nil
			}
			return msg, next, err
		})
	}
	return ops
}

// fauxMerkleModeOpt returns a BaseApp option to use a dbStoreAdapter instead of
// an IAVLStore for faster simulation speed.
func fauxMerkleModeOpt(bapp *baseapp.BaseApp) {
	bapp.SetFauxMerkleMode()
}

// interBlockCacheOpt returns a BaseApp option function that sets the persistent
// inter-block write-through cache.
func interBlockCacheOpt() func(*baseapp.BaseApp) {
	return baseapp.SetInterBlockCache(store.NewCommitKVStoreCacheManager())
}

// BenchmarkSimulation run the chain simulation
// Running using starport command:
// `ignite chain simulate -v --numBlocks 200 --blockSize 50`
// Running as go benchmark test:
// `go test -benchmem -run=^$ -bench ^BenchmarkSimulation ./app -NumBlocks=200 -BlockSize 50 -Commit=true -Verbose=true -Enabled=true`
func BenchmarkSimulation(b *testing.B) {
	simcli.FlagSeedValue = time.Now().Unix()
	simcli.FlagVerboseValue = true
	simcli.FlagCommitValue = true
	simcli.FlagEnabledValue = true

	config := simcli.NewConfigFromFlags()
	config.ChainID = SimAppChainID

	db, dir, logger, skip, err := simtestutil.SetupSimulation(config, "leveldb-app-sim", "Simulation", simcli.FlagVerboseValue, simcli.FlagEnabledValue)
	if skip {
		b.Skip("skipping application simulation")
	}
	require.NoError(b, err, "simulation setup failed")

	defer func() {
		require.NoError(b, db.Close())
		require.NoError(b, os.RemoveAll(dir))
	}()

	appOptions := make(simtestutil.AppOptionsMap, 0)
	appOptions[flags.FlagHome] = app.DefaultNodeHome
	appOptions[server.FlagInvCheckPeriod] = simcli.FlagPeriodValue

	bApp, err := app.New(logger, db, nil, true, appOptions, fauxMerkleModeOpt, baseapp.SetChainID(SimAppChainID))
	require.NoError(b, err)
	require.Equal(b, app.Name, bApp.Name())

	// run randomized simulation
	_, simParams, simErr := simulation.SimulateFromSeed(
		b,
		os.Stdout,
		bApp.BaseApp,
		simtestutil.AppStateFn(bApp.AppCodec(), bApp.SimulationManager(), bApp.DefaultGenesis()),
		simulationtypes.RandomAccounts,
		simulationOperations(bApp, config),
		app.BlockedAddresses(),
		config,
		bApp.AppCodec(),
	)

	// export state and simParams before the simulation error is checked
	err = simtestutil.CheckExportSimulation(bApp, config, simParams)
	require.NoError(b, err)
	require.NoError(b, simErr)

	if config.Commit {
		simtestutil.PrintStats(db)
	}
}

// Run a small reproducible simulation in the ordinary suite. -Enabled
// selects the SDK flags for a larger campaign.
func simulationTestConfig() simulationtypes.Config {
	config := simcli.NewConfigFromFlags()
	if !simcli.FlagEnabledValue {
		config.Seed, config.NumBlocks, config.BlockSize, config.Commit = 120, 10, 5, true
	}
	return config
}

func TestAppImportExport(t *testing.T) {
	config := simulationTestConfig()
	config.ChainID = SimAppChainID

	db, dir, logger, skip, err := simtestutil.SetupSimulation(config, "leveldb-app-sim", "Simulation", simcli.FlagVerboseValue, true)
	if skip {
		t.Skip("skipping application import/export simulation")
	}
	require.NoError(t, err, "simulation setup failed")

	defer func() {
		require.NoError(t, db.Close())
		require.NoError(t, os.RemoveAll(dir))
	}()

	appOptions := make(simtestutil.AppOptionsMap, 0)
	appOptions[flags.FlagHome] = app.DefaultNodeHome
	appOptions[server.FlagInvCheckPeriod] = simcli.FlagPeriodValue

	bApp, err := app.New(logger, db, nil, true, appOptions, fauxMerkleModeOpt, baseapp.SetChainID(SimAppChainID))
	require.NoError(t, err)
	require.Equal(t, app.Name, bApp.Name())

	// Run randomized simulation
	_, simParams, simErr := simulation.SimulateFromSeed(
		t,
		os.Stdout,
		bApp.BaseApp,
		simtestutil.AppStateFn(bApp.AppCodec(), bApp.SimulationManager(), bApp.DefaultGenesis()),
		simulationtypes.RandomAccounts,
		simulationOperations(bApp, config),
		app.BlockedAddresses(),
		config,
		bApp.AppCodec(),
	)

	// export state and simParams before the simulation error is checked
	err = simtestutil.CheckExportSimulation(bApp, config, simParams)
	require.NoError(t, err)
	require.NoError(t, simErr)

	if config.Commit {
		simtestutil.PrintStats(db)
	}

	fmt.Printf("exporting genesis...\n")

	exported, err := bApp.ExportAppStateAndValidators(false, []string{}, []string{})
	require.NoError(t, err)

	fmt.Printf("importing genesis...\n")

	newDB, newDir, _, _, err := simtestutil.SetupSimulation(config, "leveldb-app-sim-2", "Simulation-2", simcli.FlagVerboseValue, true)
	require.NoError(t, err, "simulation setup failed")

	defer func() {
		require.NoError(t, newDB.Close())
		require.NoError(t, os.RemoveAll(newDir))
	}()

	newApp, err := app.New(log.NewNopLogger(), newDB, nil, true, appOptions, fauxMerkleModeOpt, baseapp.SetChainID(SimAppChainID))
	require.NoError(t, err)
	require.Equal(t, app.Name, newApp.Name())

	var genesisState app.GenesisState
	err = json.Unmarshal(exported.AppState, &genesisState)
	require.NoError(t, err)

	header := cmtproto.Header{ChainID: SimAppChainID, Height: bApp.LastBlockHeight(), Time: bApp.GetContextForCheckTx(nil).BlockTime()}
	ctxA := bApp.NewContextLegacy(true, header)
	ctxB := newApp.NewContextLegacy(true, header)
	_, err = newApp.ModuleManager.InitGenesis(ctxB, bApp.AppCodec(), genesisState)

	if err != nil {
		if strings.Contains(err.Error(), "validator set is empty after InitGenesis") {
			logger.Info("Skipping simulation as all validators have been unbonded")
			logger.Info("err", err, "stacktrace", string(debug.Stack()))
			return
		}
	}
	require.NoError(t, err)
	err = newApp.StoreConsensusParams(ctxB, exported.ConsensusParams)
	require.NoError(t, err)
	fmt.Printf("comparing stores...\n")

	// skip certain prefixes
	skipPrefixes := map[string][][]byte{
		// Import reconstructs the ordinal index from the infusion records,
		// resets completed queue cursors and schedules a commission snapshot.
		// The underlying infusions and queue contents must still match.
		types.StoreKey: {
			[]byte("Reactor/infusionOrder/"), []byte("Reactor/commissionRevision/"),
			[]byte("Reactor/commissionReplayPending"), []byte(types.ReactorSlashReconcilePosition),
			[]byte(types.GridCascadeQueueSequenceKey), []byte(types.GridCascadeQueue), []byte(types.GridCascadeQueueIndex),
		},
		stakingtypes.StoreKey: {
			stakingtypes.UnbondingQueueKey, stakingtypes.RedelegationQueueKey, stakingtypes.ValidatorQueueKey,
			stakingtypes.HistoricalInfoKey, stakingtypes.UnbondingIDKey, stakingtypes.UnbondingIndexKey,
			stakingtypes.UnbondingTypeKey, stakingtypes.ValidatorUpdatesKey,
		},
		authzkeeper.StoreKey:   {authzkeeper.GrantQueuePrefix},
		feegrant.StoreKey:      {feegrant.FeeAllowanceQueueKeyPrefix},
		slashingtypes.StoreKey: {slashingtypes.ValidatorMissedBlockBitmapKeyPrefix},
	}

	storeKeys := bApp.GetStoreKeys()
	require.NotEmpty(t, storeKeys)

	for _, appKeyA := range storeKeys {
		// only compare kvstores
		if _, ok := appKeyA.(*storetypes.KVStoreKey); !ok {
			continue
		}

		keyName := appKeyA.Name()
		appKeyB := newApp.GetKey(keyName)

		storeA := ctxA.KVStore(appKeyA)
		storeB := ctxB.KVStore(appKeyB)

		failedKVAs, failedKVBs := simtestutil.DiffKVStores(storeA, storeB, skipPrefixes[keyName])
		require.Equal(t, len(failedKVAs), len(failedKVBs), "unequal sets of key-values to compare %s", keyName)

		if keyName == types.StoreKey {
			require.Equal(t, simulationQueue(t, bApp, ctxA), simulationQueue(t, newApp, ctxB))
			requireSimulationInfusionIndexes(t, bApp, ctxA)
			requireSimulationInfusionIndexes(t, newApp, ctxB)
			require.Equal(t, []byte{1}, storeB.Get([]byte("Reactor/commissionReplayPending")))
			// Zero capacity and last-action fields can be sparse. No other
			// field or nonzero change can be discarded here.
			n := 0
			for i, pair := range failedKVAs {
				other := failedKVBs[i]
				key := string(pair.Key)
				if bytes.Equal(pair.Key, other.Key) && sparseGridDifference(key, pair.Value, other.Value) {
					continue
				}
				failedKVAs[n], failedKVBs[n] = pair, other
				n++
			}
			failedKVAs, failedKVBs = failedKVAs[:n], failedKVBs[:n]
		}
		fmt.Printf("compared %d different key/value pairs between %s and %s\n", len(failedKVAs), appKeyA, appKeyB)

		require.Equal(t, 0, len(failedKVAs), simtestutil.GetSimulationLog(keyName, bApp.SimulationManager().StoreDecoders, failedKVAs, failedKVBs))
	}
}

func sparseGridDifference(key string, before, after []byte) bool {
	if !strings.HasPrefix(key, types.GridAttributeKey+"2-") && !strings.HasPrefix(key, types.GridAttributeKey+"11-") {
		return false
	}
	zero := make([]byte, 8)
	return (before == nil && bytes.Equal(after, zero)) || (after == nil && bytes.Equal(before, zero))
}

// Queue IDs are freshly allocated on import. Compare FIFO contents and
// require that every forward row has the matching reverse ordinal.
func simulationQueue(t *testing.T, a *app.App, ctx sdk.Context) []string {
	t.Helper()
	store := ctx.KVStore(a.GetKey(types.StoreKey))
	queue := a.StructsKeeper.GetGridCascadeQueueExport(ctx)
	for _, row := range a.StructsKeeper.GetGridCascadeQueueBatch(ctx, len(queue)) {
		require.Equal(t, binary.BigEndian.AppendUint64(nil, row.Sequence), store.Get([]byte(types.GridCascadeQueueIndex+row.ObjectId)))
	}
	return queue
}

func requireSimulationInfusionIndexes(t *testing.T, a *app.App, ctx sdk.Context) {
	t.Helper()
	k := a.StructsKeeper
	store := ctx.KVStore(a.GetKey(types.StoreKey))
	for _, reactor := range k.GetAllReactor(ctx) {
		_, err := k.GetReactorCommissionRevision(ctx, reactor.Id)
		require.NoError(t, err)
		rows := k.GetAllInfusionsByDestination(ctx, reactor.Id)
		entries, more, err := k.ReactorInfusionOrderBatch(ctx, reactor.Id, 0, k.ReactorInfusionOrderEnd(ctx, reactor.Id), len(rows)+1)
		require.NoError(t, err)
		require.False(t, more)
		want, got := make([]string, 0, len(rows)), make([]string, 0, len(entries))
		for _, row := range rows {
			want = append(want, row.Address)
		}
		for _, entry := range entries {
			got = append(got, entry.Address)
			reverse := store.Get([]byte("Reactor/infusionOrder/address/"+reactor.Id+"/"+entry.Address))
			require.Equal(t, binary.BigEndian.AppendUint64(nil, entry.Ordinal), reverse)
		}
		require.ElementsMatch(t, want, got, reactor.Id)
	}
}

func TestAppSimulationAfterImport(t *testing.T) {
	config := simulationTestConfig()
	config.ChainID = SimAppChainID

	db, dir, logger, skip, err := simtestutil.SetupSimulation(config, "leveldb-app-sim", "Simulation", simcli.FlagVerboseValue, true)
	if skip {
		t.Skip("skipping application simulation after import")
	}
	require.NoError(t, err, "simulation setup failed")

	defer func() {
		require.NoError(t, db.Close())
		require.NoError(t, os.RemoveAll(dir))
	}()

	appOptions := make(simtestutil.AppOptionsMap, 0)
	appOptions[flags.FlagHome] = app.DefaultNodeHome
	appOptions[server.FlagInvCheckPeriod] = simcli.FlagPeriodValue

	bApp, err := app.New(logger, db, nil, true, appOptions, fauxMerkleModeOpt, baseapp.SetChainID(SimAppChainID))
	require.NoError(t, err)
	require.Equal(t, app.Name, bApp.Name())

	// Run randomized simulation
	// Preserve the original signers. SimulateFromSeed always calls InitChain,
	// so the second invocation must consume the export as its genesis.
	generate := simtestutil.AppStateFn(bApp.AppCodec(), bApp.SimulationManager(), bApp.DefaultGenesis())
	var signers []simulationtypes.Account
	initial := func(r *rand.Rand, accounts []simulationtypes.Account, cfg simulationtypes.Config) (json.RawMessage, []simulationtypes.Account, string, time.Time) {
		data, accs, id, timestamp := generate(r, accounts, cfg)
		signers = append(signers, accs...)
		return data, accs, id, timestamp
	}
	stopEarly, simParams, simErr := simulation.SimulateFromSeed(
		t,
		os.Stdout,
		bApp.BaseApp,
		initial,
		simulationtypes.RandomAccounts,
		simulationOperations(bApp, config),
		app.BlockedAddresses(),
		config,
		bApp.AppCodec(),
	)

	// export state and simParams before the simulation error is checked
	err = simtestutil.CheckExportSimulation(bApp, config, simParams)
	require.NoError(t, err)
	require.NoError(t, simErr)

	if config.Commit {
		simtestutil.PrintStats(db)
	}

	if stopEarly {
		fmt.Println("can't export or import a zero-validator genesis, exiting test...")
		return
	}

	fmt.Printf("exporting genesis...\n")

	exported, err := bApp.ExportAppStateAndValidators(true, []string{}, []string{})
	require.NoError(t, err)

	fmt.Printf("importing genesis...\n")

	newDB, newDir, _, _, err := simtestutil.SetupSimulation(config, "leveldb-app-sim-2", "Simulation-2", simcli.FlagVerboseValue, true)
	require.NoError(t, err, "simulation setup failed")

	defer func() {
		require.NoError(t, newDB.Close())
		require.NoError(t, os.RemoveAll(newDir))
	}()

	newApp, err := app.New(log.NewNopLogger(), newDB, nil, true, appOptions, fauxMerkleModeOpt, baseapp.SetChainID(SimAppChainID))
	require.NoError(t, err)
	require.Equal(t, app.Name, newApp.Name())

	resumeTime := bApp.GetContextForCheckTx(nil).BlockTime()
	require.False(t, resumeTime.IsZero())
	_, _, err = simulation.SimulateFromSeed(
		t,
		os.Stdout,
		newApp.BaseApp,
		func(*rand.Rand, []simulationtypes.Account, simulationtypes.Config) (json.RawMessage, []simulationtypes.Account, string, time.Time) {
			return exported.AppState, signers, SimAppChainID, resumeTime
		},
		simulationtypes.RandomAccounts,
		simulationOperations(newApp, config),
		app.BlockedAddresses(),
		config,
		bApp.AppCodec(),
	)
	require.NoError(t, err)
}

func TestAppStateDeterminism(t *testing.T) {
	config := simulationTestConfig()
	config.InitialBlockHeight = 1
	config.ExportParamsPath = ""
	config.OnOperation = true
	config.AllInvariants = true

	numSeeds := 3
	numTimesToRunPerSeed := 3 // This used to be set to 5, but we've temporarily reduced it to 3 for the sake of faster CI.
	appHashList := make([]json.RawMessage, numTimesToRunPerSeed)

	// We will be overriding the random seed and just run a single simulation on the provided seed value
	if config.Seed != simcli.DefaultSeedValue {
		numSeeds = 1
	}

	appOptions := viper.New()
	if FlagEnableStreamingValue {
		m := make(map[string]interface{})
		m["streaming.abci.keys"] = []string{"*"}
		m["streaming.abci.plugin"] = "abci_v1"
		m["streaming.abci.stop-node-on-err"] = true
		for key, value := range m {
			appOptions.SetDefault(key, value)
		}
	}
	appOptions.SetDefault(flags.FlagHome, app.DefaultNodeHome)
	appOptions.SetDefault(server.FlagInvCheckPeriod, simcli.FlagPeriodValue)
	if simcli.FlagVerboseValue {
		appOptions.SetDefault(flags.FlagLogLevel, "debug")
	}

	for i := 0; i < numSeeds; i++ {
		if numSeeds > 1 {
			config.Seed = rand.Int63()
		}
		fmt.Println("config.Seed: ", config.Seed)

		for j := 0; j < numTimesToRunPerSeed; j++ {
			var logger log.Logger
			if simcli.FlagVerboseValue {
				logger = log.NewTestLogger(t)
			} else {
				logger = log.NewNopLogger()
			}
			chainID := fmt.Sprintf("chain-id-%d", i)
			config.ChainID = chainID

			db := dbm.NewMemDB()
			bApp, err := app.New(
				logger,
				db,
				nil,
				true,
				appOptions,
				interBlockCacheOpt(),
				baseapp.SetChainID(chainID),
			)
			require.NoError(t, err)

			fmt.Printf(
				"running non-determinism simulation; seed %d: %d/%d, attempt: %d/%d\n",
				config.Seed, i+1, numSeeds, j+1, numTimesToRunPerSeed,
			)

			_, _, err = simulation.SimulateFromSeed(
				t,
				os.Stdout,
				bApp.BaseApp,
				simtestutil.AppStateFn(
					bApp.AppCodec(),
					bApp.SimulationManager(),
					bApp.DefaultGenesis(),
				),
				simulationtypes.RandomAccounts,
				simulationOperations(bApp, config),
				app.BlockedAddresses(),
				config,
				bApp.AppCodec(),
			)
			require.NoError(t, err)

			if config.Commit {
				simtestutil.PrintStats(db)
			}

			appHash := bApp.LastCommitID().Hash
			require.NotEmpty(t, appHash)
			appHashList[j] = appHash

			if j != 0 {
				require.Equal(
					t, string(appHashList[0]), string(appHashList[j]),
					"non-determinism in seed %d: %d/%d, attempt: %d/%d\n", config.Seed, i+1, numSeeds, j+1, numTimesToRunPerSeed,
				)
			}
		}
	}
}
