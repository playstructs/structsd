package app_test

import (
	"math/rand"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	bank "github.com/cosmos/cosmos-sdk/x/bank/types"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"github.com/stretchr/testify/require"

	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestFleetDepotBankBoundary(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	localTransferChannel(a, ctx)
	k := a.StructsKeeper
	actor := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	p := appendAppPlayer(t, k, ctx, actor)
	g := types.CreateEmptyGuild()
	g.Id = "0-42"
	g.Index = 42
	g.Owner = p.Id
	k.SetGuild(ctx, g)
	address, err := types.VaultAddress("12-42")
	require.NoError(t, err)
	fundRedelegationAccount(t, a, ctx, address, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 7)))
	account := a.AccountKeeper.GetAccount(ctx, address).GetAccountNumber()
	require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{g}, nil, true))
	require.Equal(t, account, a.AccountKeeper.GetAccount(ctx, address).GetAccountNumber())
	cc := k.NewCurrentContext(ctx)
	_, err = cc.GetVault("12-42")
	require.Error(t, err)
	_, err = cc.GetAssetOwnerByAddress(address)
	require.Error(t, err)
	_, err = cc.GetExistingAssetOwner("12-42")
	require.Error(t, err)
	treasury, err := cc.EnsureVaults(g.Id)
	require.NoError(t, err)
	denom := "uguild.0-42"
	money := sdk.NewCoins(sdk.NewInt64Coin(denom, 50))
	fundRedelegationAccount(t, a, ctx, treasury[0], money)
	fundRedelegationAccount(t, a, ctx, actor, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 9)))
	alpha := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))
	for _, pair := range [][2]sdk.AccAddress{{actor, address}, {address, actor}} {
		branch, _ := ctx.CacheContext()
		require.ErrorContains(t, a.BankKeeper.SendCoins(branch, pair[0], pair[1], alpha), "restricted_vault")
	}
	branch, _ := ctx.CacheContext()
	require.ErrorContains(t, a.BankKeeper.InputOutputCoins(branch, bank.NewInput(actor, alpha), []bank.Output{bank.NewOutput(address, alpha)}), "restricted_vault")
	branch, _ = ctx.CacheContext()
	require.ErrorContains(t, a.BankKeeper.SendCoins(branch, treasury[0], address, money), "restricted_vault")
	branch, _ = ctx.CacheContext()
	require.ErrorContains(t, a.TransferKeeper.OnRecvPacket(branch, tr.InternalTransferRepresentation{
		Token: tr.Token{Denom: tr.NewDenom("uosmo"), Amount: "12"}, Sender: "remote", Receiver: address.String(),
	}, tr.PortID, "channel-7", tr.PortID, "channel-0"), "restricted_vault")
	// Returning native Alpha takes the unescrow path, bypassing voucher mint.
	escrow := tr.GetEscrowAddress(tr.PortID, "channel-0")
	fundRedelegationAccount(t, a, ctx, escrow, alpha)
	a.TransferKeeper.SetTotalEscrowForDenom(ctx, alpha[0])
	branch, _ = ctx.CacheContext()
	require.ErrorContains(t, a.TransferKeeper.OnRecvPacket(branch, tr.InternalTransferRepresentation{
		Token:  tr.Token{Denom: tr.NewDenom("ualpha", tr.NewHop(tr.PortID, "channel-7")), Amount: "1"},
		Sender: "remote", Receiver: address.String(),
	}, tr.PortID, "channel-7", tr.PortID, "channel-0"), "restricted_vault")
	require.Equal(t, alpha[0], a.BankKeeper.GetBalance(ctx, escrow, "ualpha"))
	ms := keeper.NewMsgServerImpl(k)
	_, err = ms.VaultIBCTransfer(ctx, &types.MsgVaultIBCTransfer{Creator: actor.String(), OwnerId: "12-42", SourceChannel: "channel-0", Receiver: "remote", Amount: alpha[0]})
	require.Error(t, err)
	for _, invalid := range []sdk.Coins{alpha, money.Add(alpha...), nil} {
		_, err = ms.VaultSend(ctx, &types.MsgVaultSend{Creator: actor.String(), OwnerId: g.Id, RecipientOwnerId: "12-42", Amount: invalid})
		require.Error(t, err)
	}
	_, err = ms.VaultSend(ctx, &types.MsgVaultSend{Creator: actor.String(), OwnerId: g.Id, RecipientOwnerId: "12-42", Amount: money})
	require.NoError(t, err)
	_, err = ms.GuildBankConfiscateAndBurn(ctx, &types.MsgGuildBankConfiscateAndBurn{Creator: actor.String(), GuildId: g.Id, Address: address.String(), AmountToken: 10})
	require.NoError(t, err)
	require.Equal(t, int64(40), a.BankKeeper.GetBalance(ctx, address, denom).Amount.Int64())
	_, err = ms.VaultSend(ctx, &types.MsgVaultSend{Creator: actor.String(), OwnerId: "12-42", RecipientOwnerId: g.Id, Amount: sdk.NewCoins(sdk.NewInt64Coin(denom, 40))})
	require.NoError(t, err)
	require.Equal(t, int64(40), a.BankKeeper.GetBalance(ctx, treasury[0], denom).Amount.Int64())
	require.Equal(t, int64(7), a.BankKeeper.GetBalance(ctx, address, "ualpha").Amount.Int64())
	require.Zero(t, k.GetPlayerIndexFromAddress(ctx, address.String()))
}

// All messages execute against one real SDK tx cache and the free gas ceiling.
// A failed last message must unwind the earlier stock, events and bank write.
func TestFleetDepotSignedAtomicImport(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{true: "rollback", false: "commit"}[rollback], func(t *testing.T) {
			a, ctx := setupJailGateApp(t)
			k := a.StructsKeeper
			key := secp256k1.GenPrivKey()
			addr := sdk.AccAddress(key.PubKey().Address())
			p := appendAppPlayer(t, k, ctx, addr)
			first, second := types.CreateEmptyGuild(), types.CreateEmptyGuild()
			first.Id, first.Index, first.Owner = "0-71", 71, p.Id
			second.Id, second.Index, second.Owner = "0-72", 72, p.Id
			k.SetGuild(ctx, first)
			k.SetGuild(ctx, second)
			k.SetSubstation(ctx, types.Substation{Id: "4-1", Owner: p.Id})
			k.SetGridAttribute(ctx, keeper.GetGridAttributeIDByObjectId(types.GridAttributeType_capacity, "4-1"), 2000000)
			src, dst := types.NewFleetDepot(first.Id), types.NewFleetDepot(second.Id)
			src.Listings[7].Stock = 2
			src.Listings[7].Ask = 110
			src.SubstationId = "4-1"
			dst.SubstationId = "4-1"
			require.NoError(t, k.InitFleetDepots(ctx, []types.Guild{second, first}, []types.FleetDepot{dst, src}, true))
			v, err := k.NewCurrentContext(ctx).EnsureVaults(second.Id)
			require.NoError(t, err)
			money := sdk.NewCoins(sdk.NewInt64Coin("uguild.0-71", 220))
			fundRedelegationAccount(t, a, ctx, v[0], money)
			msgs := []sdk.Msg{
				&types.MsgVaultSend{Creator: p.Creator, OwnerId: second.Id, RecipientOwnerId: dst.Id, Amount: money},
				&types.MsgFleetDepotUpdateListing{Creator: p.Creator, DepotId: dst.Id, TypeId: 9, Maximum: 2},
				&types.MsgFleetDepotBuy{Creator: p.Creator, DepotId: src.Id, RecipientDepotId: dst.Id, DeliveryMode: "depot", Quantity: 2, TypeId: 9, MaximumTotal: 220, Denom: money[0].Denom},
			}
			if rollback {
				msgs = append(msgs, &types.MsgFleetDepotSabotage{Creator: p.Creator, DepotId: dst.Id, TypeId: 9})
			}
			cfg := authtx.NewTxConfig(a.AppCodec(), authtx.DefaultSignModes)
			signer := a.AccountKeeper.GetAccount(ctx, addr)
			tx, err := sim.GenSignedMockTx(rand.New(rand.NewSource(5)), cfg, msgs, nil, ante.DefaultFreeGasCap, jailGateChainID, []uint64{signer.GetAccountNumber()}, []uint64{signer.GetSequence()}, key)
			require.NoError(t, err)
			wire, err := cfg.TxEncoder()(tx)
			require.NoError(t, err)
			block, err := a.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: ctx.BlockTime(), Txs: [][]byte{wire}})
			require.NoError(t, err)
			res := block.TxResults[0]
			final := a.NewContext(false).WithBlockTime(ctx.BlockTime())
			source, _ := types.VaultAddress(src.Id)
			view, err := k.FleetDepot(final, &types.QueryFleetDepotRequest{DepotId: dst.Id})
			require.NoError(t, err)
			var imports int
			for _, event := range res.Events {
				if event.Type == "structs.structs.EventFleetDepotImport" {
					imports++
				}
			}
			if rollback {
				require.NotZero(t, res.Code)
				require.Contains(t, res.Log, "no_exposure")
				require.Zero(t, imports)
				require.Zero(t, view.View.Draw)
				require.Equal(t, money[0], a.BankKeeper.GetBalance(final, v[0], money[0].Denom))
			} else {
				require.Zero(t, res.Code, res.Log)
				require.Equal(t, 1, imports)
				require.Equal(t, uint64(600000), view.View.Draw)
				require.Equal(t, money[0], a.BankKeeper.GetBalance(final, source, money[0].Denom))
				t.Logf("signed funding, listing and two-ship import: %d gas", res.GasUsed)
			}
		})
	}
}

func TestFleetDepotCustodyConsistency(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	p := appendAppPlayer(t, k, ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
	g := types.CreateEmptyGuild()
	g.Id, g.Index, g.Owner = "0-42", 42, p.Id
	k.SetGuild(ctx, g)
	address, err := types.VaultAddress("12-42")
	require.NoError(t, err)
	key := append([]byte(types.VaultOwnerKey), address...)
	branch, _ := ctx.CacheContext()
	branch.KVStore(a.GetKey(types.StoreKey)).Set(key, []byte(p.Id))
	k.MigrateFleetDepots(branch)
	require.Empty(t, k.GetAllFleetDepots(branch), "a conflicting vault leaves the guild without a depot")
	require.Error(t, k.AuditFleetDepots(branch))
	require.Error(t, k.AuditFleetDepots(ctx))
	k.MigrateFleetDepots(ctx)
	require.NoError(t, k.AuditFleetDepots(ctx))
	for _, badKey := range [][]byte{key, []byte(types.FleetDepotPrefix + "12-42")} {
		branch, _ := ctx.CacheContext()
		branch.KVStore(a.GetKey(types.StoreKey)).Delete(badKey)
		require.Error(t, k.AuditFleetDepots(branch))
		_, err = k.FleetDepot(branch, &types.QueryFleetDepotRequest{DepotId: "12-42"})
		require.Error(t, err)
	}
	branch, _ = ctx.CacheContext()
	branch.KVStore(a.GetKey(types.StoreKey)).Set([]byte(types.FleetDepotStationPrefix+"4-99/12-42"), []byte{1})
	require.Error(t, k.AuditFleetDepots(branch))
	require.NoError(t, k.AuditFleetDepots(ctx))
}
