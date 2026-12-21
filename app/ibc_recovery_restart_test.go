package app_test

import (
	"encoding/json"
	"testing"
	"time"

	"cosmossdk.io/log"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/app/ibcpolicy"
)

type restartChain func(*ibctesting.TestChain, ...ibcpolicy.ClientRecovery) ibcTestApp

// Keep the validators and relayer in the coordinator. Each restart closes the
// application's database and loads the last commit into a new app and keepers.
func diskRecoveryCoordinator(t *testing.T) (*ibctesting.Coordinator, restartChain) {
	t.Helper()
	homes := make(map[*app.App]string)
	open := func(home string, opts ...func(*baseapp.BaseApp)) ibcTestApp {
		t.Helper()
		db, err := dbm.NewDB("application", dbm.GoLevelDBBackend, home)
		require.NoError(t, err)
		instance, err := app.New(log.NewNopLogger(), db, nil, true, sim.AppOptionsMap{flags.FlagHome: home}, opts...)
		require.NoError(t, err)
		homes[instance] = home
		return ibcTestApp{instance}
	}
	coord := ibctesting.NewCustomAppCoordinator(t, 2, func() (ibctesting.TestingApp, map[string]json.RawMessage) {
		a := open(t.TempDir())
		return a, a.DefaultGenesis()
	})
	t.Cleanup(func() {
		for a := range homes {
			if err := a.Close(); err != nil {
				t.Errorf("closing recovery app: %v", err)
			}
		}
	})
	restart := func(chain *ibctesting.TestChain, reviews ...ibcpolicy.ClientRecovery) ibcTestApp {
		t.Helper()
		old := chain.App.(ibcTestApp)
		home := homes[old.App]
		require.NotEmpty(t, home)
		commit := old.LastCommitID()
		require.NoError(t, old.Close())
		delete(homes, old.App)
		fresh := open(home, baseapp.SetChainID(chain.ChainID))
		require.Equal(t, commit, fresh.LastCommitID())
		if len(reviews) > 0 {
			// The restarted binary still knows its completed upgrade.
			registerRecoveryHandler(t, fresh, reviews...)
		}
		chain.App = fresh
		chain.Codec = fresh.AppCodec()
		chain.TxConfig = fresh.GetTxConfig()
		return fresh
	}
	return coord, restart
}

// Recovery can be refused after ibc-go has allocated the substitute. Only the
// completed upgrade should survive a restart in that case.
func TestIBCClientRecoveryRefusalAfterRestart(t *testing.T) {
	coord, restart := diskRecoveryCoordinator(t)
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
	coord.CommitBlock(local, remote)
	review := reviewed(local, remote, path.EndpointA.ClientID)
	k := local.App.(ibcTestApp).IBCKeeper.ClientKeeper
	ctx := local.GetContext()
	review.Height.RevisionHeight = k.GetClientLatestHeight(ctx, review.Subject).GetRevisionHeight()
	clients, states, seq := k.GetAllGenesisClients(ctx), k.GetAllConsensusStates(ctx), k.GetNextClientSequence(ctx)
	height := ctx.BlockHeight() + 1
	upgradeWith(t, local, review)
	a := restart(local, review)
	local.NextBlock()
	ctx = local.GetContext()
	done, err := a.UpgradeKeeper.GetDoneHeight(ctx, recoveryUpgradeName)
	require.NoError(t, err)
	require.Equal(t, height, done)
	k = a.IBCKeeper.ClientKeeper
	require.Equal(t, exported.Expired, k.GetClientStatus(ctx, review.Subject))
	require.Equal(t, clients, k.GetAllGenesisClients(ctx))
	require.Equal(t, states, k.GetAllConsensusStates(ctx))
	require.Equal(t, seq, k.GetNextClientSequence(ctx))
}
