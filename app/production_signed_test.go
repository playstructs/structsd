package app_test

import (
	"context"
	"cosmossdk.io/math"
	"errors"
	"fmt"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"math/rand"
	keeperlib "structs/x/structs/keeper"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/stretchr/testify/require"
	"structs/app/ante"
	"structs/x/structs/types"
)

func TestSignedProductionRollbackRetry(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 2)
	k := b.StructsKeeper
	key := secp256k1.GenPrivKey()
	addr := sdk.AccAddress(key.PubKey().Address())
	now := time.Unix(20000*86400, 0).UTC()
	ctx = ctx.WithBlockTime(now).WithHeaderHash(make([]byte, 32))
	cc := k.NewCurrentContext(ctx)
	owner := cc.UpsertPlayer(addr.String())
	require.Equal(t, "1-4", owner.ID())
	k.SetPlanetCount(ctx, 901)
	k.SetStructCount(ctx, 901)
	require.NoError(t, owner.AttemptPlanetExplore())
	cc.CommitAll()
	// Exercise the largest indexed portfolio admitted by the power gate.
	validators, err := b.StakingKeeper.GetLastValidators(ctx)
	require.NoError(t, err)
	denom, err := b.StakingKeeper.BondDenom(ctx)
	require.NoError(t, err)
	staking := stakingkeeper.NewMsgServerImpl(b.StakingKeeper)
	for i := 0; i < keeperlib.OwnerSupplyReadBudget; i++ {
		who, amount := addr, int64(10000000)
		if i > 0 {
			who = sdk.AccAddress([]byte(fmt.Sprintf("%020d", i)))
			require.NoError(t, k.SetPlayerIndexForAddress(ctx, who.String(), owner.GetIndex()))
			amount = 100
		}
		val, err := sdk.ValAddressFromBech32(validators[i%2].OperatorAddress)
		require.NoError(t, err)
		delegate(t, b, ctx, staking, denom, who, val, math.NewInt(amount))
	}
	_, _, n := k.GetInfusionOwnerEntriesUpTo(ctx, owner.ID(), keeperlib.OwnerSupplyReadBudget)
	require.Equal(t, keeperlib.OwnerSupplyReadBudget, n)
	cc = k.NewCurrentContext(ctx)
	owner = cc.GetPlayer(owner.ID())
	owner.GetFleet().MigrateToNewPlanet(owner.GetPlanet())
	t15, ok := cc.GetStructType(15)
	require.True(t, ok)
	u, err := cc.InitiateStruct(addr.String(), owner, t15, types.Ambit_land, 0)
	require.NoError(t, err)
	owner.StructsLoadDecrement(t15.StructType.BuildDraw)
	u.StatusAddBuilt()
	owner.StoredOreIncrement(1)
	cc.CommitAll()
	require.Equal(t, "5-902", u.ID())
	row := &types.ProductionOwner{PlayerId: owner.ID(), Mine: &types.ProductionSlot{}, Refine: &types.ProductionSlot{StructId: u.ID(), PlanetId: "2-901", Attempt: 5, Progress: 5, HasSolved: true, SolvedDay: 19999}}
	require.NoError(t, k.InitProduction(ctx, types.GenesisState{ProductionVersion: 1, ProductionClock: &types.ProductionClock{Version: 1, ChainId: ctx.ChainID(), Day: 20000}, ProductionOwners: []*types.ProductionOwner{row}}))
	config := authtx.NewTxConfig(b.AppCodec(), authtx.DefaultSignModes)
	block := func(height int64, wantErr string, msgs ...sdk.Msg) {
		t.Helper()
		request := &abci.RequestFinalizeBlock{Height: height, Time: now.Add(time.Duration(height) * time.Second), Hash: make([]byte, 32)}
		if len(msgs) > 0 {
			signer := b.AccountKeeper.GetAccount(ctx, addr)
			tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), config, msgs, nil, ante.DefaultFreeGasCap, jailGateChainID, []uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := config.TxEncoder()(tx)
			require.NoError(t, err)
			request.Txs = [][]byte{wire}
		}
		res, err := b.FinalizeBlock(request)
		require.NoError(t, err)
		if len(msgs) > 0 {
			require.Len(t, res.TxResults, 1)
			r := res.TxResults[0]
			if wantErr == "" {
				require.Zero(t, r.Code, r.Log)
			} else {
				require.NotZero(t, r.Code)
				require.Contains(t, r.Log, wantErr)
				for _, e := range r.Events {
					require.NotContains(t, e.Type, "EventProduction")
					require.NotContains(t, e.Type, "EventAlphaRefine")
				}
			}
			require.Less(t, r.GasUsed, int64(ante.DefaultFreeGasCap))
			t.Logf("block %d gas %d", height, r.GasUsed)
		}
		_, err = b.Commit()
		require.NoError(t, err)
		ctx = b.NewContext(true).WithBlockHeight(height).WithBlockTime(request.Time)
	}
	block(1, "")
	block(2, "", &types.MsgStructActivate{Creator: addr.String(), StructId: u.ID()})
	read := func() *types.ProductionView {
		v, err := k.Production(ctx, &types.QueryProductionRequest{StructId: u.ID()})
		require.NoError(t, err)
		return v.Production
	}
	before := read()
	require.True(t, before.Online)
	require.Equal(t, uint32(6), before.Job.Step)
	proof := &types.MsgStructOreRefineryComplete{Creator: addr.String(), StructId: u.ID(), Proof: "000000028872a3dfac99d0c5f8a442888419e2f9f886ab626d545a5df8fbd2e2", Nonce: "493188258"}
	vault, err := types.VaultAddress(owner.ID())
	require.NoError(t, err)
	supply := b.BankKeeper.GetSupply(ctx, "ualpha")
	_, provisioned := k.GetVaultOwner(ctx, vault)
	block(3, "offline", proof, &types.MsgStructDeactivate{Creator: addr.String(), StructId: u.ID()})
	require.Equal(t, "activation_block", before.SubmissionBlocker)
	before.SubmissionBlocker = ""
	require.Equal(t, before, read())
	_, found := k.GetVaultOwner(ctx, vault)
	require.Equal(t, provisioned, found)
	require.Equal(t, supply, b.BankKeeper.GetSupply(ctx, "ualpha"))
	require.Equal(t, uint64(1), k.GetGridAttribute(ctx, "0-1-4"))
	window, err := k.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
	require.NoError(t, err)
	require.Equal(t, types.ProductionWork, window.Window.Work)
	reject := true
	b.BankKeeper.AppendSendRestriction(func(_ context.Context, _, to sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
		if reject && to.Equals(vault) {
			return nil, errors.New("forced vault failure")
		}
		return to, nil
	})
	block(4, "forced vault failure", proof)
	require.Equal(t, before, read())
	require.Equal(t, supply, b.BankKeeper.GetSupply(ctx, "ualpha"))
	require.Equal(t, uint64(1), k.GetGridAttribute(ctx, "0-1-4"))
	reject = false
	block(5, "", proof)
	require.True(t, read().SolvedToday)
	require.False(t, read().Online)
	require.Zero(t, k.GetGridAttribute(ctx, "0-1-4"))
	require.Equal(t, int64(1000000), b.BankKeeper.GetBalance(ctx, vault, "ualpha").Amount.Int64())
	require.Equal(t, supply.Amount.AddRaw(1000000), b.BankKeeper.GetSupply(ctx, "ualpha").Amount)
	window, err = k.ProductionWindow(ctx, &types.QueryProductionWindowRequest{})
	require.NoError(t, err)
	require.Equal(t, types.ProductionWork, window.Window.Work)
	block(6, "offline", proof)
}
