package structs_test

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	keepertest "structs/testutil/keeper"
	"structs/x/structs/keeper"
	structs "structs/x/structs/module"
	"structs/x/structs/types"
)

func TestProviderPricingGenesis(t *testing.T) {
	gs := types.DefaultGenesis()
	gs.PlayerList = []types.Player{{Id:"1-1", Index:1}}
	p := types.Provider{Owner:"1-1", Id: "10-5", Index: 5, Rate: sdk.NewInt64Coin("ualpha", 3),
		RateCapacity: 1000, CapacityMinimum: 3000, CapacityMaximum: 5000,
		DurationMinimum: 1, DurationMaximum: 100,
		ProviderCancellationPenalty: math.LegacyZeroDec(), ConsumerCancellationPenalty: math.LegacyZeroDec()}
	gs.ProviderList = []types.Provider{p}
	// The minimum may have risen since the agreement opened.
	a := types.Agreement{Owner:"1-1", Id: "11-1", ProviderId: p.Id, Capacity: 2000, StartBlock: 1, EndBlock: 21}
	gs.AgreementList = []types.Agreement{a}
	require.NoError(t, gs.Validate())
	fund := func(k keeper.Keeper, ctx sdk.Context, amount int64) {
		coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", amount))
		require.NoError(t, k.BankKeeper().MintCoins(ctx, types.ModuleName, coins))
		require.NoError(t, k.BankKeeper().SendCoinsFromModuleToAccount(ctx, types.ModuleName, keeper.GetProviderCollateralPoolLocation(p.Id), coins))
	}
	k, ctx := keepertest.StructsKeeper(t)
	fund(k, ctx, 120)
	ctx = ctx.WithBlockHeight(1)
	structs.InitGenesis(ctx, k, *gs)
	require.Equal(t, uint64(2000), k.NewCurrentContext(ctx).GetProvider(p.Id).GetAgreementLoad())
	require.Equal(t, "120", k.ProviderCollateralObligation(ctx, p).String())
	exported := structs.ExportGenesis(ctx, k)
	expected := p
	expected.CollateralReserve = "120.000000000000000000"
	require.Equal(t, []types.Provider{expected}, exported.ProviderList)
	require.Equal(t, gs.AgreementList, exported.AgreementList)
	k2, ctx2 := keepertest.StructsKeeper(t)
	fund(k2, ctx2, 120)
	structs.InitGenesis(ctx2.WithBlockHeight(1), k2, *exported)
	require.Equal(t, uint64(2000), k2.NewCurrentContext(ctx2).GetProvider(p.Id).GetAgreementLoad())

	for _, mutate := range []func(*types.GenesisState){
		func(g *types.GenesisState) { g.ProviderList[0].RateCapacity = 5001 },
		func(g *types.GenesisState) { g.AgreementList[0].Capacity = 1500 },
		func(g *types.GenesisState) { g.AgreementList[0].Capacity = 0 },
		func(g *types.GenesisState) { g.AgreementList[0].ProviderId = "10-99" },
		func(g *types.GenesisState) { g.ProviderList = append(g.ProviderList, p) },
	} {
		bad := types.DefaultGenesis()
		bad.ProviderList, bad.AgreementList = []types.Provider{p}, []types.Agreement{a}
		mutate(bad)
		require.Error(t, bad.Validate())
		badKeeper, badCtx := keepertest.StructsKeeper(t)
		require.Panics(t, func() { structs.InitGenesis(badCtx, badKeeper, *bad) })
	}

	gs.ProviderList[0].RateCapacity = 0
	gs.AgreementList[0].Capacity = 1501
	k3, ctx3 := keepertest.StructsKeeper(t)
	fund(k3, ctx3, 1501*3*20)
	structs.InitGenesis(ctx3.WithBlockHeight(1), k3, *gs)
	require.Equal(t, uint64(1), structs.ExportGenesis(ctx3, k3).ProviderList[0].RateCapacity)
}
