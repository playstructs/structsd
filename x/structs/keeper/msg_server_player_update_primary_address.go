package keeper

import (
	"context"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"structs/x/structs/types"
)

func (k msgServer) PlayerUpdatePrimaryAddress(goCtx context.Context, msg *types.MsgPlayerUpdatePrimaryAddress) (*types.MsgPlayerUpdatePrimaryAddressResponse, error) {
    emptyResponse := &types.MsgPlayerUpdatePrimaryAddressResponse{}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cc := k.NewCurrentContext(ctx)

    // Add an Active Address record to the
    // indexer for UI requirements
	k.AddressEmitActivity(ctx, msg.Creator)

    callingPlayer, err := cc.GetSigningPlayer(msg.Creator)
    if err != nil {
        return emptyResponse, err
    }

    player, err := cc.GetPlayerByAddress(msg.PrimaryAddress)
    if err != nil {
       return emptyResponse, err
    }

    err = player.CanUpdatePrimaryAddressBy(callingPlayer)
    if err != nil {
       return emptyResponse, err
    }

    _ , addressValidationError := sdk.AccAddressFromBech32(msg.PrimaryAddress)
    if (addressValidationError != nil){
        return emptyResponse, types.NewAddressValidationError(msg.PrimaryAddress, "invalid_format")
    }

    // Move Funds
    oldAcc, _   := sdk.AccAddressFromBech32(player.GetPrimaryAddress())
    // Provision the owner index before staking hooks resolve the destination.
    // The enclosing SDK transaction cache rolls this back on failure.
    vaults, err := cc.EnsureVaults(player.ID())
    if err != nil { return emptyResponse, err }
    vaultAcc := vaults[0]

    // Move Reactor Infusions over.
    //
    // Ahead of the coin sweep so that the staking rewards the transfer settles
    // are swept along with everything else. Strict: the old primary stays a
    // registered address of this player, so a refusal costs nothing but a wait.
    err = k.MoveDelegationsToAddress(ctx, cc, oldAcc, vaultAcc.String(), DelegationTransferStrictRetainSelf)
    if err != nil {
        return emptyResponse, err
    }

    // Transfer, bounded so that unsolicited IBC vouchers cannot price this out
    // of the free gas cap. Anything past the bound stays at the address.
    err = k.sweepAddress(ctx, oldAcc, vaultAcc, "rotate", nil)
    if err != nil {
        return emptyResponse, err
    }

    // Help the indexer along regarding Ore balances
    _ = ctx.EventManager().EmitTypedEvent(&types.EventOreMigrate{&types.EventOreMigrateDetail{PlayerId: player.GetPlayerId(), PrimaryAddress: msg.PrimaryAddress, OldPrimaryAddress: player.GetPrimaryAddress(), Amount: player.GetStoredOre()}})

    // Finish up
    // This process sets the primary address and upgrades the new address to full rights (careful!)
    player.SetPrimaryAddress(msg.PrimaryAddress)

	cc.CommitAll()
	return &types.MsgPlayerUpdatePrimaryAddressResponse{}, nil
}
