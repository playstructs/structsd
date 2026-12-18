package app_test

import (
	"encoding/json"
	"math/big"
	"testing"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/app"
	v24 "structs/app/upgrades/v0_24_0"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestV24IdleProviderRecoveryAfterMigration(t *testing.T) {
	a, ctx, id, _, _ := setupFundedAgreements(t, 0)
	k := a.StructsKeeper
	load := keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, id)
	clock := keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_checkpointBlock, id)
	k.SetGridAttribute(ctx, load, 9)
	k.SetGridAttribute(ctx, clock, uint64(ctx.BlockHeight()+1))
	collateral := keeper.GetProviderCollateralPoolLocation(id)
	earnings := keeper.GetProviderEarningsPoolLocation(id)
	coins := junkVouchers(keeper.MaxSweepDenoms + 1).Add(sdk.NewInt64Coin("ualpha", 11))
	fundLegacyPool(t, a, ctx, collateral, coins)
	k.MigrateProviderReserves(ctx)
	p, ok := k.GetProvider(ctx, id)
	require.True(t, ok)
	require.True(t, p.ReserveSetAside)
	require.Equal(t, "11.000000000000000000", p.CollateralReserve)
	require.Zero(t, k.GetGridAttribute(ctx, load))

	// No agreement will ever expire to trigger release. Delete must still
	// pay the owner, keeping the recovery link until both pools are empty.
	server := keeper.NewMsgServerImpl(k)
	del := &types.MsgProviderDelete{Creator: p.Creator, ProviderId: id}
	_, err := server.ProviderDelete(ctx, del)
	require.NoError(t, err)
	_, err = server.ProviderDelete(ctx, del)
	require.Error(t, err)
	recovery, ok := k.GetProviderRecovery(ctx, id)
	require.True(t, ok)
	require.Equal(t, p.Owner, recovery.OwnerId)
	for _, pool := range []sdk.AccAddress{collateral, earnings} {
		_, _, indexed := k.GetProviderPoolAddress(ctx, pool.String())
		require.True(t, indexed)
	}
	out, err := server.ProviderRecoverBalance(ctx, &types.MsgProviderRecoverBalance{Creator: p.Creator, ProviderId: id})
	require.NoError(t, err)
	require.False(t, out.Incomplete)
	_, ok = k.GetProviderRecovery(ctx, id)
	require.False(t, ok)
	for _, pool := range []sdk.AccAddress{collateral, earnings} {
		_, _, indexed := k.GetProviderPoolAddress(ctx, pool.String())
		require.False(t, indexed)
		require.Empty(t, a.BankKeeper.GetAllBalances(ctx, pool))
	}
	vault, err := types.VaultAddress(p.Owner)
	require.NoError(t, err)
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, vault))
}

// Exercise the two distinct recovery paths. A zero-height export settles on
// the old clock before import rebuilds load, so checking load alone misses a
// transfer out of the exported collateral pool.
func TestV24ProviderRecoveryAcrossRestart(t *testing.T) {
	for _, fault := range []string{"healthy", "low load", "high load", "deficit", "negative rate", "invalid denom", "penalty", "overflow", "long free term"} {
		t.Run(fault, func(t *testing.T) {
			b, ctx, id, ids, _ := setupFundedAgreements(t, 2)
			k := b.StructsKeeper
			p, ok := k.GetProvider(ctx, id)
			require.True(t, ok)
			p.CollateralReserve = ""
			attr := keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_load, id)
			pool := keeper.GetProviderCollateralPoolLocation(id)
			earnings := keeper.GetProviderEarningsPoolLocation(id)
			setAside := true
			switch fault {
			case "healthy", "low load", "high load":
				setAside = false
				if fault != "healthy" {
					load := uint64(1)
					if fault == "high load" {
						load = 3
					}
					k.SetGridAttribute(ctx, attr, load)
				}
			case "deficit":
				require.NoError(t, b.BankKeeper.SendCoinsFromAccountToModule(ctx, pool, types.ModuleName, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))))
			case "negative rate":
				p.Rate.Amount = math.NewInt(-1)
			case "invalid denom":
				p.Rate.Denom = "x"
			case "penalty":
				p.ProviderCancellationPenalty = math.LegacyNewDec(2)
			case "overflow":
				p.Rate.Amount = math.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 255))
			case "long free term":
				p.Rate.Amount = math.ZeroInt()
				a, found := k.GetAgreement(ctx, ids[0])
				require.True(t, found)
				k.RemoveAgreementExpirationIndex(ctx, a.EndBlock, a.Id)
				a.EndBlock = 1 << 63
				k.SetAgreement(ctx, a)
				k.SetAgreementExpirationIndex(ctx, a.EndBlock, a.Id)
			}
			_, err := k.SetProvider(ctx, p)
			require.NoError(t, err)
			held := b.BankKeeper.GetBalance(ctx, pool, "ualpha").Amount
			keepers := delegationUpgradeKeepers(b)
			keepers.CircuitKeeper = &b.CircuitBreakerKeeper
			handler := v24.CreateUpgradeHandler(b.ModuleManager, b.Configurator(), keepers)
			_, err = handler(ctx, upgradetypes.Plan{Name: v24.UpgradeName}, b.ModuleManager.GetVersionMap())
			require.NoError(t, err)
			for height := int64(1); height <= 2; height++ {
				_, err = b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Time: ctx.BlockTime().Add(time.Duration(height) * time.Second)})
				require.NoError(t, err)
				_, err = b.Commit()
				require.NoError(t, err)
			}

			for _, zero := range []bool{false, true} {
				name := "preserve"
				if zero {
					name = "zero"
				}
				t.Run(name, func(t *testing.T) {
					exported, err := b.ExportAppStateAndValidators(zero, nil, nil)
					require.NoError(t, err)
					var modules map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(exported.AppState, &modules))
					var gs types.GenesisState
					b.AppCodec().MustUnmarshalJSON(modules[types.ModuleName], &gs)
					require.NoError(t, gs.Validate())
					require.Len(t, gs.ProviderList, 1)
					require.Equal(t, setAside, gs.ProviderList[0].ReserveSetAside)

					restarted, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true,
						sim.AppOptionsMap{flags.FlagHome: t.TempDir()}, baseapp.SetChainID(jailGateChainID))
					require.NoError(t, err)
					t.Cleanup(func() { require.NoError(t, restarted.Close()) })
					now := ctx.BlockTime().Add(3 * time.Second)
					_, err = restarted.InitChain(&abci.RequestInitChain{AppStateBytes: exported.AppState, ChainId: jailGateChainID,
						InitialHeight: exported.Height, Time: now, ConsensusParams: &exported.ConsensusParams})
					require.NoError(t, err)
					height := max(int64(1), exported.Height)
					_, err = restarted.FinalizeBlock(&abci.RequestFinalizeBlock{Height: height, Time: now})
					require.NoError(t, err)
					_, err = restarted.Commit()
					require.NoError(t, err)
					c := restarted.NewContextLegacy(true, cmtproto.Header{ChainID: jailGateChainID, Height: height, Time: now})
					rk := restarted.StructsKeeper
					require.Equal(t, uint64(2), rk.GetGridAttribute(c, attr))
					require.ElementsMatch(t, ids, rk.GetAllAgreementIdByProviderIndex(c, id))
					after, ok := rk.GetProvider(c, id)
					require.True(t, ok)
					require.Equal(t, setAside, after.ReserveSetAside)
					left := restarted.BankKeeper.GetBalance(c, pool, "ualpha").Amount
					paid := restarted.BankKeeper.GetBalance(c, earnings, "ualpha").Amount
					require.Equal(t, held, left.Add(paid))
					if setAside || !zero {
						require.Equal(t, held, left)
					} else {
						require.Equal(t, "36", left.String(), "only accrued service may move at export")
					}
					message, broken := keeper.ProviderCollateralSolvencyInvariant(rk)(c)
					require.Equal(t, setAside, broken, message)
					if !setAside {
						require.True(t, left.GTE(rk.ProviderCollateralObligation(c, after)))
					}
				})
			}
		})
	}
}
