package app_test

import (
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sdk "github.com/cosmos/cosmos-sdk/types"
	vesting "github.com/cosmos/cosmos-sdk/x/auth/vesting"
	vestingexported "github.com/cosmos/cosmos-sdk/x/auth/vesting/exported"
	vestingtypes "github.com/cosmos/cosmos-sdk/x/auth/vesting/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

// Depot addresses are predictable before the upgrade. A native vesting account
// planted at one must neither halt the migration nor block that guild's depot.
func TestFleetDepotMigrationAcceptsPlantedVestingAccount(t *testing.T) {
	for _, kind := range []string{"permanent", "continuous", "delayed", "periodic"} {
		t.Run(kind, func(t *testing.T) {
			a, ctx := setupJailGateApp(t)
			k := a.StructsKeeper
			owner := appendAppPlayer(t, k, ctx, sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address()))
			g := types.CreateEmptyGuild()
			g.Id, g.Index, g.Owner = "0-42", 42, owner.Id
			k.SetGuild(ctx, g)
			depot, err := types.VaultAddress("12-42")
			require.NoError(t, err)
			planter := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
			one := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))
			fundRedelegationAccount(t, a, ctx, planter, one.Add(one...))
			server := vesting.NewMsgServerImpl(a.AccountKeeper, a.BankKeeper)
			switch kind {
			case "permanent":
				_, err = server.CreatePermanentLockedAccount(ctx, &vestingtypes.MsgCreatePermanentLockedAccount{FromAddress: planter.String(), ToAddress: depot.String(), Amount: one})
			case "continuous", "delayed":
				_, err = server.CreateVestingAccount(ctx, &vestingtypes.MsgCreateVestingAccount{FromAddress: planter.String(), ToAddress: depot.String(), Amount: one, EndTime: ctx.BlockTime().Add(time.Hour).Unix(), Delayed: kind == "delayed"})
			case "periodic":
				_, err = server.CreatePeriodicVestingAccount(ctx, &vestingtypes.MsgCreatePeriodicVestingAccount{FromAddress: planter.String(), ToAddress: depot.String(), StartTime: ctx.BlockTime().Unix(), VestingPeriods: []vestingtypes.Period{{Length: 3600, Amount: one}}})
			}
			require.NoError(t, err, "an ordinary SDK operation available before the upgrade")

			k.MigrateFleetDepots(ctx)
			require.Len(t, k.GetAllFleetDepots(ctx), 1)
			require.NoError(t, k.AuditFleetDepots(ctx))
			owned, ok := k.GetVaultOwner(ctx, depot)
			require.True(t, ok)
			require.Equal(t, "12-42", owned)
			_, stillVesting := a.AccountKeeper.GetAccount(ctx, depot).(vestingexported.VestingAccount)
			require.True(t, stillVesting, "the planted account is adopted, not replaced")
			_, err = server.CreatePermanentLockedAccount(ctx, &vestingtypes.MsgCreatePermanentLockedAccount{FromAddress: planter.String(), ToAddress: depot.String(), Amount: one})
			require.ErrorContains(t, err, "already exists")
		})
	}
}
