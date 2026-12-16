package app_test

import (
	"encoding/hex"
	"fmt"
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	"github.com/stretchr/testify/require"

	"structs/app/ante"
	"structs/x/structs/keeper"
	"structs/x/structs/types"
)

// These handlers sweep every spendable denomination, unlike an ICS-20
// transfer. Include high-cardinality foreign balances in their gas budget.
func TestIBCAddressManagementGas(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	primary := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, k, ctx, primary)
	key := secp256k1.GenPrivKey()
	other := sdk.AccAddress(key.PubKey().Address())
	proof := types.AddressRegisterProofInput(ctx.ChainID(), player.Id, other.String(), 0)
	signature, err := key.Sign([]byte(proof))
	require.NoError(t, err)
	vault, err := types.VaultAddress(player.Id)
	require.NoError(t, err)
	coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 7))
	for i := 0; i < 256; i++ {
		d := tr.NewDenom(fmt.Sprintf("foreign%d", i), tr.NewHop(tr.PortID, "channel-9"))
		coins = append(coins, sdk.NewInt64Coin(d.IBCDenom(), 1))
	}
	coins = coins.Sort()
	for _, op := range []string{"register", "rotate", "revoke"} {
		t.Run(op, func(t *testing.T) {
			branch, _ := ctx.CacheContext()
			source := other
			if op == "rotate" {
				source = primary
			}
			if op != "register" {
				require.NoError(t, k.SetPlayerIndexForAddress(branch, other.String(), player.Index))
				k.SetPermissionsByBytes(branch, keeper.GetAddressPermissionIDBytes(other.String()), types.PermAll)
			}
			fundRedelegationAccount(t, a, branch, source, coins)
			metered := branch.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
			var err error
			switch op {
			case "register":
				_, err = ms.AddressRegister(metered, &types.MsgAddressRegister{Creator: primary.String(), PlayerId: player.Id, Address: other.String(), Permissions: uint64(types.PermAll), ProofPubKey: hex.EncodeToString(key.PubKey().Bytes()), ProofSignature: hex.EncodeToString(signature)})
			case "rotate":
				_, err = ms.PlayerUpdatePrimaryAddress(metered, &types.MsgPlayerUpdatePrimaryAddress{Creator: primary.String(), PrimaryAddress: other.String()})
			case "revoke":
				_, err = ms.AddressRevoke(metered, &types.MsgAddressRevoke{Creator: primary.String(), Address: other.String()})
				require.Zero(t, k.GetPlayerIndexFromAddress(branch, other.String()))
			}
			require.NoError(t, err)
			require.True(t, a.BankKeeper.GetAllBalances(branch, source).IsZero())
			require.Equal(t, coins, a.BankKeeper.GetAllBalances(branch, vault))
			t.Logf("%d denoms cost %d gas", len(coins), metered.GasMeter().GasConsumed())
		})
	}
}

// A large unsolicited portfolio must not force every *individual* transfer
// to enumerate it. Prove a player can drain in bounded batches and then revoke.
func TestIBCCrowdedAddress(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.StructsKeeper
	ms := keeper.NewMsgServerImpl(k)
	actor := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	other := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, k, ctx, actor)
	require.NoError(t, k.SetPlayerIndexForAddress(ctx, other.String(), player.Index))
	k.SetPermissionsByBytes(ctx, keeper.GetAddressPermissionIDBytes(other.String()), types.PermAll)
	vault, err := types.VaultAddress(player.Id)
	require.NoError(t, err)
	coins := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 7))
	for i := 0; i < 1536; i++ {
		d := tr.NewDenom(fmt.Sprintf("external%d", i), tr.NewHop(tr.PortID, "channel-9"))
		coins = append(coins, sdk.NewInt64Coin(d.IBCDenom(), 1))
	}
	coins = coins.Sort()
	fundRedelegationAccount(t, a, ctx, other, coins)
	revoke := &types.MsgAddressRevoke{Creator: player.Creator, Address: other.String()}
	probe, _ := ctx.CacheContext()
	probe = probe.WithGasMeter(storetypes.NewInfiniteGasMeter())
	_, err = ms.AddressRevoke(probe, revoke)
	require.NoError(t, err)
	t.Logf("full sweep for %d balances uses %d gas", len(coins), probe.GasMeter().GasConsumed())

	remaining := coins
	for len(remaining) > 256 {
		metered := ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap))
		_, err = ms.PlayerSend(metered, &types.MsgPlayerSend{Creator: player.Creator, FromAddress: other.String(), ToAddress: vault.String(), Amount: remaining[:256]})
		require.NoError(t, err)
		remaining = remaining[256:]
	}
	_, err = ms.AddressRevoke(ctx.WithGasMeter(storetypes.NewGasMeter(ante.DefaultFreeGasCap)), revoke)
	require.NoError(t, err)
	require.Equal(t, coins, a.BankKeeper.GetAllBalances(ctx, vault))
	require.Zero(t, k.GetPlayerIndexFromAddress(ctx, other.String()))

	localTransferChannel(a, ctx)
	metered := ctx.WithGasMeter(storetypes.NewGasMeter(500000))
	_, err = ms.VaultIBCTransfer(metered, &types.MsgVaultIBCTransfer{Creator: player.Creator, OwnerId: player.Id, SourceChannel: "channel-0", Amount: sdk.NewInt64Coin("ualpha", 7), Receiver: "remote", TimeoutTimestamp: 1 << 63})
	require.NoError(t, err)
	t.Logf("single vault send with %d balances uses %d gas", len(coins), metered.GasMeter().GasConsumed())
}
