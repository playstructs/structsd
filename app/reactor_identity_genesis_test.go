package app_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"cosmossdk.io/log"
	abci "github.com/cometbft/cometbft/abci/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

func TestInvalidReactorRejectedBeforeInitialization(t *testing.T) {
	a, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true,
		simtestutil.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, a.Close()) })
	raw := bytes.Repeat([]byte{42}, 20)
	row := types.CreateEmptyReactor()
	row.Id, row.RawAddress, row.Validator = "3-1", raw, sdk.AccAddress(raw).String()
	state := types.DefaultGenesis()
	state.ReactorList = []types.Reactor{row}
	genesis := a.DefaultGenesis()
	genesis[types.ModuleName] = a.AppCodec().MustMarshalJSON(state)
	// Exercise the CLI validator and BaseApp independently. A node can
	// receive a genesis file that never went through the CLI.
	basic := structs.AppModuleBasic{}
	require.ErrorIs(t, basic.ValidateGenesis(a.AppCodec(), nil, genesis[types.ModuleName]), types.ErrAddressValidation)
	data, err := json.Marshal(genesis)
	require.NoError(t, err)
	_, err = a.InitChain(&abci.RequestInitChain{ChainId: jailGateChainID, Time: time.Unix(1, 0), AppStateBytes: data})
	require.ErrorContains(t, err, "invalid_reactor_validator")
	state.ReactorList[0].Validator = sdk.ValAddress(raw).String()
	require.NoError(t, basic.ValidateGenesis(a.AppCodec(), nil, a.AppCodec().MustMarshalJSON(state)))
}
