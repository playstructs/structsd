package app_test

import (
	"math/rand"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	crisis "github.com/cosmos/cosmos-sdk/x/crisis/types"
	"github.com/stretchr/testify/require"

	"structs/app/ante"
)

// GO-2023-1881 and GO-2023-1821. The message server remains wired in
// SDK 0.53, but module.Manager.RegisterInvariants does nothing. Exercise
// BaseApp's transaction cache and panic recovery, not just the keeper.
func TestCrisisReleaseBehavior(t *testing.T) {
	for _, mode := range []string{"shipped", "healthy", "broken"} {
		t.Run(mode, func(t *testing.T) {
			b, ctx := setupReactorAppGenesis(t, 1, true)
			require.Empty(t, b.CrisisKeeper.Routes(), "review the advisories before exposing any invariant route")
			called := false
			if mode != "shipped" {
				b.CrisisKeeper.RegisterRoute("structs", "production-accounting", func(sdk.Context) (string, bool) {
					called = true
					return "broken test invariant", mode == "broken"
				})
			}
			key := secp256k1.GenPrivKey()
			addr := sdk.AccAddress(key.PubKey().Address())
			fee, err := b.CrisisKeeper.ConstantFee.Get(ctx)
			require.NoError(t, err)
			require.True(t, fee.IsPositive())
			fundRedelegationAccount(t, b, ctx, addr, sdk.NewCoins(fee))
			account := b.AccountKeeper.GetAccount(ctx, addr)
			cfg := authtx.NewTxConfig(b.AppCodec(), authtx.DefaultSignModes)
			msg := crisis.NewMsgVerifyInvariant(addr, "structs", "production-accounting")
			tx, err := sim.GenSignedMockTx(rand.New(rand.NewSource(1)), cfg, []sdk.Msg{msg}, nil,
				ante.DefaultFreeGasCap, jailGateChainID, []uint64{account.GetAccountNumber()}, []uint64{account.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := cfg.TxEncoder()(tx)
			require.NoError(t, err)
			block, err := b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Txs: [][]byte{wire}})
			require.NoError(t, err)
			require.Len(t, block.TxResults, 1)
			result := block.TxResults[0]
			_, err = b.Commit()
			require.NoError(t, err)
			balance := b.BankKeeper.GetBalance(b.NewUncachedContext(false, ctx.BlockHeader()), addr, fee.Denom)
			require.Equal(t, mode != "shipped", called, result.Log)
			if mode == "healthy" {
				require.Zero(t, result.Code, result.Log)
				require.True(t, balance.IsZero())
			} else {
				require.NotZero(t, result.Code)
				require.Equal(t, fee, balance)
				if mode == "broken" {
					require.Contains(t, result.Log, "broken test invariant")
				} else {
					require.Equal(t, crisis.ErrUnknownInvariant.Codespace(), result.Codespace, result.Log)
					require.Equal(t, crisis.ErrUnknownInvariant.ABCICode(), result.Code)
				}
			}
		})
	}
}
