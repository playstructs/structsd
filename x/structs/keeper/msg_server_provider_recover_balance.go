package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

// ProviderRecoverBalance never reopens an offering or restores its permissions.
// The current owner-vault permission controls every batch, including for guilds.
func (k msgServer) ProviderRecoverBalance(goCtx context.Context, msg *types.MsgProviderRecoverBalance) (*types.MsgProviderRecoverBalanceResponse, error) {
	ctx, write := sdk.UnwrapSDKContext(goCtx).CacheContext()
	cc := k.NewCurrentContext(ctx)
	actor, err := cc.GetSigningPlayer(msg.Creator)
	if err != nil {
		return nil, err
	}
	r, found := k.GetProviderRecovery(ctx, msg.ProviderId)
	if !found {
		return nil, types.NewObjectNotFoundError("provider_recovery", msg.ProviderId)
	}
	if _, live := k.GetProvider(ctx, msg.ProviderId); live {
		return nil, types.NewParameterValidationError("provider_recovery", 0, "active_provider")
	}
	vault, err := cc.GetVault(r.OwnerId)
	if err != nil {
		return nil, err
	}
	if err := vault.CanUseBy(actor, types.PermTokenTransfer); err != nil {
		return nil, err
	}
	incomplete, err := cc.drainProviderPools(r, "recover")
	if err != nil {
		return nil, err
	}
	if !incomplete {
		k.recoveryStore(ctx).Delete([]byte(r.ProviderId))
		k.RemoveProviderPoolAddresses(ctx, r.ProviderId)
	}
	k.AddressEmitActivity(ctx, msg.Creator)
	if err := cc.CommitAll(); err != nil {
		return nil, err
	}
	write()
	return &types.MsgProviderRecoverBalanceResponse{Incomplete: incomplete}, nil
}
