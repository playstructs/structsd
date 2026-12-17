package app_test

import (
	"context"
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

func TestPlayerSendRejectsPlayerIDAsBankRecipient(t *testing.T) {
	b, ctx := setupJailGateApp(t)
	from, _, _ := newTransferPlayer(t, b, ctx)
	// The historical sends used the player ID in the address field.
	b.StructsKeeper.SetPlayerCount(ctx, 471)
	target := appendAppPlayer(t, b.StructsKeeper, ctx, sdk.AccAddress(ed25519.GenPrivKey().PubKey().Address()))
	require.Equal(t, "1-471", target.Id)
	vaults, err := b.StructsKeeper.NewCurrentContext(ctx).EnsureVaults(target.Id)
	require.NoError(t, err)
	amount := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1_000_000))
	require.NoError(t, b.BankKeeper.MintCoins(ctx, types.ModuleName, amount))
	require.NoError(t, b.BankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, from, amount))
	ms := keeper.NewMsgServerImpl(b.StructsKeeper)
	msg := &types.MsgPlayerSend{Creator: from.String(), FromAddress: from.String(), Amount: amount}
	before := bankAndAuthStateRows(b, ctx)
	for _, recipient := range []string{"1-471", "", " ", "invalid-recipient"} {
		msg.ToAddress = recipient
		_, err := ms.PlayerSend(ctx, msg)
		require.ErrorContains(t, err, "couldn't be validated")
		require.Equal(t, before, bankAndAuthStateRows(b, ctx))
	}
	msg.ToAddress = vaults[0].String()
	_, err = ms.PlayerSend(ctx, msg)
	require.NoError(t, err)
	require.Equal(t, amount, b.BankKeeper.GetAllBalances(ctx, vaults[0]))
	require.Empty(t, b.BankKeeper.GetAllBalances(ctx, from))
	require.False(t, b.AccountKeeper.HasAccount(ctx, nil))
}

func TestEmptyBankRecipientRestriction(t *testing.T) {
	b, ctx := setupJailGateApp(t)
	from, to, _ := newTransferPlayer(t, b, ctx)
	alpha := sdk.NewInt64Coin("ualpha", 2)
	foreign := sdk.NewInt64Coin("uatom", 2)
	both := sdk.NewCoins(alpha, foreign)
	require.NoError(t, b.BankKeeper.MintCoins(ctx, types.ModuleName, both.Add(both...)))
	require.NoError(t, b.BankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, from, both))
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	before := bankAndAuthStateRows(b, ctx)
	for _, empty := range []sdk.AccAddress{nil, {}} {
		for _, coins := range []sdk.Coins{sdk.NewCoins(alpha), sdk.NewCoins(foreign), both} {
			require.ErrorIs(t, b.BankKeeper.SendCoins(ctx, from, empty, coins), sdkerrors.ErrInvalidAddress)
			require.ErrorIs(t, b.BankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, empty, coins), sdkerrors.ErrInvalidAddress)
		}
	}
	one := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))
	input := banktypes.Input{Address: from.String(), Coins: sdk.NewCoins(alpha)}
	outputs := []banktypes.Output{{Address: to.String(), Coins: one}, {Address: "", Coins: one}}
	require.Error(t, b.BankKeeper.InputOutputCoins(ctx, input, outputs))
	// A blank string fails SDK decoding before the restriction runs. Also
	// exercise a valid second output redirected to an empty address.
	redirect := sdk.AccAddress(ed25519.GenPrivKey().PubKey().Address())
	b.BankKeeper.PrependSendRestriction(func(_ context.Context, _, dst sdk.AccAddress, _ sdk.Coins) (sdk.AccAddress, error) {
		if dst.Equals(redirect) {
			return nil, nil
		}
		return dst, nil
	})
	outputs[1].Address = redirect.String()
	require.ErrorIs(t, b.BankKeeper.InputOutputCoins(ctx, input, outputs), sdkerrors.ErrInvalidAddress)
	require.Equal(t, before, bankAndAuthStateRows(b, ctx))
	for _, event := range ctx.EventManager().Events() {
		require.NotContains(t, []string{"coin_spent", "coin_received", "transfer"}, event.Type)
	}
	outputs[1].Address = from.String()
	require.NoError(t, b.BankKeeper.InputOutputCoins(ctx, input, outputs))
	require.Equal(t, one, b.BankKeeper.GetAllBalances(ctx, to))
	require.False(t, b.AccountKeeper.HasAccount(ctx, nil))
}
