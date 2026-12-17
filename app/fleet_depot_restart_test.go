package app_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"cosmossdk.io/log"
	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/types"
)

func TestFleetDepotReferenceAndInventorySurviveLevelDBRestart(t *testing.T) {
	home := t.TempDir()
	open := func() dbm.DB {
		db, err := dbm.NewDB("application", dbm.GoLevelDBBackend, home)
		require.NoError(t, err)
		return db
	}
	a, ctx := setupReactorAppGenesisWithDB(t, 1, true, open())
	k := a.StructsKeeper
	actor := appendAppPlayer(t, k, ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-42", 42, actor.Id
	k.SetGuild(ctx, g)
	row := types.NewFleetDepot(g.Id)
	row.Listings[7].Stock = 3
	row.Listings[7].Bid = 91
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, []types.FleetDepot{row}, false))
	ship := types.Struct{Id: "5-123", Index: 123, Type: 9, Owner: actor.Id, LocationType: types.ObjectType_fleet}
	k.SetStruct(ctx, ship)
	k.SetStructCount(ctx, 124)
	k.SetStructAttribute(ctx, "1-5-123", 1)
	r := &types.QueryFleetDepotSellWorkRequest{StructId: ship.Id, ReferenceHeight: 1}
	_, err := k.FleetDepotSellWork(ctx.WithBlockHeight(1), r)
	require.Error(t, err)
	header := bytes.Repeat([]byte{0xab}, 32)
	_, err = a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Hash: header})
	require.NoError(t, err)
	_, err = a.Commit()
	require.NoError(t, err)
	current := a.NewUncachedContext(false, ctx.BlockHeader()).WithBlockHeight(1)
	work, err := k.FleetDepotSellWork(current, r)
	require.NoError(t, err)
	require.Equal(t, hex.EncodeToString(header), work.Header)
	require.Equal(t, types.FleetDepotProofVersion, work.Version)
	require.NotEmpty(t, work.BlockedReason, "an unfinished ship can hash but cannot sell")
	commit := a.LastCommitID()
	require.NoError(t, a.Close())
	b, err := app.New(log.NewNopLogger(), open(), nil, true, sim.AppOptionsMap{flags.FlagHome: home}, baseapp.SetChainID(jailGateChainID))
	require.NoError(t, err)
	defer b.Close()
	require.Equal(t, commit, b.LastCommitID())
	current = b.NewUncachedContext(false, ctx.BlockHeader()).WithBlockHeight(1)
	again, err := b.StructsKeeper.FleetDepotSellWork(current, r)
	require.NoError(t, err)
	require.Equal(t, work, again)
	view, err := b.StructsKeeper.FleetDepot(current, &types.QueryFleetDepotRequest{DepotId: row.Id})
	require.NoError(t, err)
	require.Equal(t, row, *view.View.Depot)
	require.Equal(t, uint64(900000), view.View.Shortage)
	require.NoError(t, b.StructsKeeper.AuditFleetDepots(current))
}
