package app_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Give the player real staking positions so the live power check pays for
// delegation and validator reads as well as the owner index.
func powerBudgetPlayer(t *testing.T, b *app.App, ctx sdk.Context, positions int) (*secp256k1.PrivKey, *keeper.PlayerCache) {
	t.Helper()
	k := b.StructsKeeper
	key := secp256k1.GenPrivKey()
	addr := sdk.AccAddress(key.PubKey().Address())
	cc := k.NewCurrentContext(ctx)
	p := cc.UpsertPlayer(addr.String())
	require.NoError(t, p.AttemptPlanetExplore())
	require.NoError(t, cc.CommitAll())

	validators, err := b.StakingKeeper.GetLastValidators(ctx)
	require.NoError(t, err)
	denom, err := b.StakingKeeper.BondDenom(ctx)
	require.NoError(t, err)
	staking := stakingkeeper.NewMsgServerImpl(b.StakingKeeper)
	for i := 0; i < positions; i++ {
		who, amount := addr, int64(10_000_000)
		if i > 0 {
			who = sdk.AccAddress([]byte(fmt.Sprintf("%010d%010d", p.GetIndex(), i)))
			require.NoError(t, k.SetPlayerIndexForAddress(ctx, who.String(), p.GetIndex()))
			amount = 100
		}
		val, err := sdk.ValAddressFromBech32(validators[i%len(validators)].OperatorAddress)
		require.NoError(t, err)
		delegate(t, b, ctx, staking, denom, who, val, math.NewInt(amount))
	}
	_, more, n := k.GetInfusionOwnerEntriesUpTo(ctx, p.ID(), keeper.OwnerSupplyReadBudget)
	require.False(t, more)
	require.Equal(t, positions, n)
	cc = k.NewCurrentContext(ctx)
	p = cc.GetPlayer(p.ID())
	p.GetFleet().MigrateToNewPlanet(p.GetPlanet())
	require.True(t, p.GetFleet().GetCommandStruct().IsOnline())
	require.NoError(t, cc.CommitAll())
	return key, p
}

func TestPowerBudgetDepartedDefenders(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 2)
	k := b.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	ctx = ctx.WithBlockTime(time.Unix(20000*86400, 0).UTC()).WithBlockHeight(500).WithHeaderHash(make([]byte, 32))
	require.NoError(t, k.AdvanceProduction(ctx))
	_, owner := powerBudgetPlayer(t, b, ctx, 1)
	cc := k.NewCurrentContext(ctx)
	owner, err := cc.GetSigningPlayer(owner.GetPrimaryAddress())
	require.NoError(t, err)
	extractor, ok := cc.GetStructType(14)
	require.True(t, ok)
	target, err := cc.InitiateStruct(owner.GetPrimaryAddress(), owner, extractor, types.Ambit_land, 0)
	require.NoError(t, err)
	owner.StructsLoadDecrement(extractor.StructType.BuildDraw)
	target.StatusAddBuilt()
	require.NoError(t, cc.CommitAll())

	move := func(p *keeper.PlayerCache, planet string) {
		t.Helper()
		metered := ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err := ms.FleetMove(metered, &types.MsgFleetMove{
			Creator: p.GetPrimaryAddress(), FleetId: p.GetFleetId(), DestinationLocationId: planet,
		})
		require.NoError(t, err)
	}
	defenders := make(map[string]*keeper.PlayerCache)
	for i := 0; i < 3; i++ {
		_, p := powerBudgetPlayer(t, b, ctx, keeper.OwnerSupplyReadBudget)
		move(p, owner.GetPlanetId())
		metered := ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err := ms.StructDefenseSet(metered, &types.MsgStructDefenseSet{
			Creator: p.GetPrimaryAddress(), DefenderStructId: p.GetFleet().GetCommandStructId(), ProtectedStructId: target.ID(),
		})
		require.NoError(t, err)
		move(p, p.GetPlanetId())
		defenders[p.GetFleet().GetCommandStructId()] = p
	}
	ids := k.GetAllStructDefender(ctx, target.ID())
	require.Len(t, ids, 3)
	_, attacker := powerBudgetPlayer(t, b, ctx, 1)
	move(attacker, owner.GetPlanetId())
	cmd := attacker.GetFleet().GetCommandStruct()
	attack := func() (uint64, *keeper.CurrentContext) {
		t.Helper()
		branch, _ := ctx.CacheContext()
		branch = branch.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err := ms.StructAttack(branch, &types.MsgStructAttack{
			Creator: attacker.GetPrimaryAddress(), OperatingStructId: cmd.ID(),
			TargetStructId: []string{target.ID()}, WeaponSystem: "primaryWeapon",
		})
		require.NoError(t, err)
		gas := branch.GasMeter().GasConsumed()
		t.Logf("attack used %d gas", gas)
		return gas, k.NewCurrentContext(branch)
	}
	gas, result := attack()
	require.Less(t, gas, uint64(ante.DefaultFreeGasCap/10), "even one departed portfolio would exceed this budget")
	require.Less(t, result.GetStruct(target.ID()).GetHealth(), target.GetHealth())
	require.Equal(t, cmd.GetHealth(), result.GetStruct(cmd.ID()).GetHealth())

	// Return in reverse registration order. The first defender by index
	// blocks and the last counters from its position next to the attacker.
	// The middle fleet can do neither. Pricing all three exceeds the cap.
	planet, found := k.GetPlanet(ctx, owner.GetPlanetId())
	require.True(t, found)
	planet.LocationListExtra = 3
	k.SetPlanet(ctx, planet)
	for i := len(ids) - 1; i >= 0; i-- {
		move(defenders[ids[i]], owner.GetPlanetId())
	}
	_, result = attack()
	require.Equal(t, target.GetHealth(), result.GetStruct(target.ID()).GetHealth())
	require.Less(t, result.GetStruct(cmd.ID()).GetHealth(), cmd.GetHealth())
	require.Less(t, result.GetStruct(ids[0]).GetHealth(), cmd.GetHealth())
	require.Equal(t, cmd.GetHealth(), result.GetStruct(ids[1]).GetHealth())
	require.Equal(t, cmd.GetHealth(), result.GetStruct(ids[2]).GetHealth())

	// Older registrations can sort ahead of every defender on the board.
	// Crossing the small-list threshold must not truncate combat. Thousands
	// more stale registrations must cost no more than the first full page.
	var pageGas uint64
	for i := 0; i < 2048; i++ {
		id := fmt.Sprintf("5-%d", 100000+i)
		require.Less(t, id, ids[0])
		k.SetStructDefender(ctx, target.ID(), target.GetStruct().Index, id)
		if i+1 != types.FleetDepotDefenseLimit && i+1 != 2048 {
			continue
		}
		gas, result = attack()
		require.Equal(t, target.GetHealth(), result.GetStruct(target.ID()).GetHealth())
		require.Less(t, result.GetStruct(cmd.ID()).GetHealth(), cmd.GetHealth())
		require.Less(t, result.GetStruct(ids[0]).GetHealth(), cmd.GetHealth())
		require.Equal(t, cmd.GetHealth(), result.GetStruct(ids[1]).GetHealth())
		if pageGas == 0 {
			pageGas = gas
		} else {
			require.Equal(t, pageGas, gas)
		}
	}
}

func TestPowerBudgetSignedFleetDeliveryAndBuild(t *testing.T) {
	b, ctx := setupJailGateAppWithValidators(t, 100)
	k := b.StructsKeeper
	now := time.Unix(20000*86400, 0).UTC()
	ctx = ctx.WithBlockTime(now).WithHeaderHash(make([]byte, 32))
	key, owner := powerBudgetPlayer(t, b, ctx, keeper.OwnerSupplyReadBudget)
	addr := sdk.AccAddress(key.PubKey().Address())
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-71", 71, owner.ID()
	k.SetGuild(ctx, g)
	k.SetSubstation(ctx, types.Substation{Id: "4-1", Owner: owner.ID()})
	k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, "4-1"), 2_000_000)
	src := types.NewFleetDepot(g.Id)
	src.Listings[7].Stock, src.Listings[7].Ask = 2, 110
	src.SubstationId = "4-1"
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, []types.FleetDepot{src}, true))
	v, err := k.NewCurrentContext(ctx).EnsureVaults(owner.ID())
	require.NoError(t, err)
	money := sdk.NewCoins(sdk.NewInt64Coin("uguild.0-71", 220))
	fundRedelegationAccount(t, b, ctx, v[0], money)

	// Large, SDK-valid validator rows make a second power check exceed the
	// actual free transaction cap even with the cached owner index.
	validators, err := b.StakingKeeper.GetLastValidators(ctx)
	require.NoError(t, err)
	require.Len(t, validators, 100)
	for _, val := range validators {
		val.Description.Identity = strings.Repeat("x", 3000)
		_, err := val.Description.EnsureLength()
		require.NoError(t, err)
		require.NoError(t, b.StakingKeeper.SetValidator(ctx, val))
	}

	// Leave exactly enough power for one delivered Tank and one extractor
	// build. A new validation must see the load left by each previous block.
	cc := k.NewCurrentContext(ctx)
	tank, ok := cc.GetStructType(9)
	require.True(t, ok)
	extractor, ok := cc.GetStructType(14)
	require.True(t, ok)
	p := cc.GetPlayer(owner.ID())
	needed := tank.StructType.PassiveDraw + extractor.StructType.BuildDraw
	available := p.GetAvailableCapacity()
	require.Greater(t, available, needed)
	p.StructsLoadIncrement(available - needed)
	require.NoError(t, cc.CommitAll())

	config := authtx.NewTxConfig(b.AppCodec(), authtx.DefaultSignModes)
	block := func(height int64, msg sdk.Msg, wantErr string) {
		t.Helper()
		request := &abci.RequestFinalizeBlock{Height: height, Time: now.Add(time.Duration(height) * time.Second), Hash: make([]byte, 32)}
		if msg != nil {
			signer := b.AccountKeeper.GetAccount(ctx, addr)
			tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), config, []sdk.Msg{msg}, nil,
				ante.DefaultFreeGasCap, jailGateChainID, []uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := config.TxEncoder()(tx)
			require.NoError(t, err)
			request.Txs = [][]byte{wire}
		}
		res, err := b.FinalizeBlock(request)
		require.NoError(t, err)
		if msg != nil {
			require.Len(t, res.TxResults, 1)
			r := res.TxResults[0]
			if wantErr == "" {
				require.Zero(t, r.Code, r.Log)
			} else {
				require.NotZero(t, r.Code)
				require.Contains(t, r.Log, wantErr)
			}
			require.Less(t, r.GasUsed, int64(ante.DefaultFreeGasCap))
			t.Logf("block %d %T used %d gas", height, msg, r.GasUsed)
		}
		_, err = b.Commit()
		require.NoError(t, err)
		ctx = b.NewContext(true).WithBlockHeight(height).WithBlockTime(request.Time)
	}
	buy := &types.MsgFleetDepotBuy{Creator: addr.String(), DepotId: src.Id, DeliveryMode: "fleet", Quantity: 1,
		TypeId: 9, MaximumTotal: 110, Denom: money[0].Denom, OperatingAmbit: types.Ambit_land}
	quote := func() *types.QueryFleetDepotQuoteResponse {
		t.Helper()
		metered := ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		q, err := k.FleetDepotQuote(metered, &types.QueryFleetDepotQuoteRequest{
			DepotId: src.Id, TypeId: buy.TypeId, PlayerId: owner.ID(), OperatingAmbit: buy.OperatingAmbit, Slot: buy.Slot,
		})
		require.NoError(t, err)
		return q
	}
	build := &types.MsgStructBuildInitiate{Creator: addr.String(), PlayerId: owner.ID(), StructTypeId: 14, OperatingAmbit: types.Ambit_land}
	block(1, nil, "")
	q := quote()
	require.Empty(t, q.BlockedReason)
	require.Equal(t, buy.MaximumTotal, q.Total)
	require.Equal(t, tank.StructType.PassiveDraw, q.RequiredPower)
	block(2, buy, "")
	require.Equal(t, uint64(1), k.NewCurrentContext(ctx).GetPlayer(owner.ID()).GetBuiltQuantity(buy.TypeId))
	block(3, build, "")
	require.Zero(t, k.NewCurrentContext(ctx).GetPlayer(owner.ID()).GetAvailableCapacity())

	buy.Slot = 1
	require.Contains(t, quote().BlockedReason, "ship_capacity")
	block(4, buy, "ship_capacity")
	build.StructTypeId, build.Slot = buy.TypeId, buy.Slot
	block(5, build, fmt.Sprintf("required: %d, available: 0", tank.StructType.BuildDraw))
	require.Equal(t, uint64(1), k.NewCurrentContext(ctx).GetPlayer(owner.ID()).GetBuiltQuantity(buy.TypeId))
	require.Equal(t, int64(110), b.BankKeeper.GetBalance(ctx, v[0], money[0].Denom).Amount.Int64())
}
