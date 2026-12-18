package app_test

import (
	"math/rand"
	"testing"

	"cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	"github.com/stretchr/testify/require"

	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// Ten resizes discard 998 of the original 1,000 coins before the close.
// All messages run in one transaction, so no service has elapsed.
func TestSignedAgreementResizeCancellationFees(t *testing.T) {
	for _, tc := range []struct {
		penalty string
		earned  int64
	}{
		{"0", 0},
		{"0.25", 254}, // Round up each discarded portion and the final two coins.
		{"1", 1000},
	} {
		t.Run(tc.penalty, func(t *testing.T) {
			b, ctx, id, _, _ := setupFundedAgreements(t, 0)
			k := b.StructsKeeper
			p, found := k.GetProvider(ctx, id)
			require.True(t, found)
			p.Rate = sdk.NewInt64Coin("ualpha", 1)
			p.ConsumerCancellationPenalty = math.LegacyMustNewDecFromStr(tc.penalty)
			_, err := k.SetProvider(ctx, p)
			require.NoError(t, err)
			key := secp256k1.GenPrivKey()
			address := sdk.AccAddress(key.PubKey().Address())
			buyer := appendAppPlayer(t, k, ctx, address)
			vault, err := types.VaultAddress(buyer.Id)
			require.NoError(t, err)
			fundRedelegationAccount(t, b, ctx, vault, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1000)))

			index := k.GetAllocationCount(ctx)
			agreementID := keeper.GetObjectID(types.ObjectType_agreement, index)
			messages := []sdk.Msg{
				&types.MsgAgreementOpen{Creator: buyer.Creator, ProviderId: id, Capacity: 10, Duration: 100},
				&types.MsgAgreementCapacityIncrease{Creator: buyer.Creator, AgreementId: agreementID, CapacityIncrease: 491},
			}
			capacity := uint64(501)
			for _, next := range []uint64{251, 126, 64, 33, 17, 9, 5, 3, 2} {
				messages = append(messages, &types.MsgAgreementCapacityDecrease{
					Creator: buyer.Creator, AgreementId: agreementID, CapacityDecrease: capacity - next,
				})
				capacity = next
			}
			messages = append(messages, &types.MsgAgreementClose{Creator: buyer.Creator, AgreementId: agreementID})
			signer := b.AccountKeeper.GetAccount(ctx, address)
			cfg := authtx.NewTxConfig(b.AppCodec(), authtx.DefaultSignModes)
			tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), cfg, messages, nil,
				ante.DefaultFreeGasCap, jailGateChainID, []uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := cfg.TxEncoder()(tx)
			require.NoError(t, err)
			block, err := b.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Txs: [][]byte{wire}})
			require.NoError(t, err)
			require.Len(t, block.TxResults, 1)
			result := block.TxResults[0]
			require.Zero(t, result.Code, result.Log)
			require.Less(t, result.GasUsed, int64(ante.DefaultFreeGasCap))
			t.Logf("signed open, ten resizes and close used %d gas", result.GasUsed)

			current := b.NewContext(false).WithBlockHeight(1)
			require.Equal(t, 1000-tc.earned, b.BankKeeper.GetBalance(current, vault, "ualpha").Amount.Int64())
			require.Equal(t, tc.earned, b.BankKeeper.GetBalance(current, keeper.GetProviderEarningsPoolLocation(id), "ualpha").Amount.Int64())
			require.True(t, b.BankKeeper.GetBalance(current, keeper.GetProviderCollateralPoolLocation(id), "ualpha").IsZero())
			require.Empty(t, k.GetAllAgreementIdByProviderIndex(current, id))
			_, found = k.GetAllocation(current, keeper.GetObjectID(types.ObjectType_allocation, index))
			require.False(t, found)
			require.Zero(t, k.NewCurrentContext(current).GetProvider(id).GetAgreementLoad())
			p, found = k.GetProvider(current, id)
			require.True(t, found)
			require.Empty(t, p.CollateralReserve)
			require.Empty(t, p.PendingEarnings)
			require.NoError(t, k.AuditProviderReserves(current, false))
		})
	}
}
