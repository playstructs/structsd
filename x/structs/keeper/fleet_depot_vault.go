package keeper

import (
	"context"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	vestingexported "github.com/cosmos/cosmos-sdk/x/auth/vesting/exported"
	staking "github.com/cosmos/cosmos-sdk/x/staking/types"

	"structs/x/structs/types"
)

// Only creation and import ever provision these accounts. Ordinary EnsureVaults
// and GetExistingAssetOwner deliberately reject the depot namespace.
func (d *FleetDepotCache) provision() error {
	cc := d.cc
	k := cc.k
	address := d.address
	raw, err := k.storeService.OpenKVStore(cc.ctx).Get(append([]byte(types.VaultOwnerKey), address...))
	if err != nil {
		return err
	}
	if raw != nil && string(raw) != d.ID() || cc.GetPlayerIndexFromAddress(address.String()) != 0 || k.bankKeeper.BlockedAddr(address) {
		return depotError("vault_conflict")
	}
	if acc := k.accountKeeper.GetAccount(cc.ctx, address); acc != nil {
		// A depot address is predictable before its guild exists, and any account
		// can create a vesting account there with an ordinary SDK message. It has
		// no key, so it is as inert as a base account; refusing it would let one
		// transaction halt the upgrade or block every later guild founding.
		_, base := acc.(*authtypes.BaseAccount)
		_, vesting := acc.(vestingexported.VestingAccount)
		if !base && !vesting || acc.GetPubKey() != nil || !acc.GetAddress().Equals(address) ||
			acc.GetSequence() != 0 {
			return depotError("incompatible_account")
		}
		if k.stakingKeeper != nil {
			delegations, err := k.stakingKeeper.GetDelegatorDelegations(cc.ctx, address, 1)
			if err != nil || len(delegations) > 0 {
				return depotError("vault_staked")
			}
			if sk, ok := k.stakingKeeper.(interface {
				GetUnbondingDelegations(context.Context, sdk.AccAddress, uint16) ([]staking.UnbondingDelegation, error)
				GetRedelegations(context.Context, sdk.AccAddress, uint16) ([]staking.Redelegation, error)
			}); ok {
				u, err := sk.GetUnbondingDelegations(cc.ctx, address, 1)
				if err != nil || len(u) > 0 {
					return depotError("vault_unbonding")
				}
				r, err := sk.GetRedelegations(cc.ctx, address, 1)
				if err != nil || len(r) > 0 {
					return depotError("vault_redelegating")
				}
			}
		}
	}
	cc.vaults[d.ID()] = &VaultCache{CC: cc, owner: d, address: address, Changed: true}
	return nil
}

type depotPermitKey struct{}
type depotPermit struct {
	from, to sdk.AccAddress
	coins    sdk.Coins
}

func depotTransferContext(ctx context.Context, from, to sdk.AccAddress, coins sdk.Coins) context.Context {
	return sdk.UnwrapSDKContext(ctx).WithValue(depotPermitKey{}, depotPermit{from, to, coins})
}

// FleetDepotVaultID classifies a restricted address in one indexed read.
// Distribution and bank must agree even if a malformed association would
// fail the derivation check in GetVaultOwner. This grants no authority.
func (k Keeper) FleetDepotVaultID(ctx context.Context, address sdk.AccAddress) (string, error) {
	raw, err := k.storeService.OpenKVStore(ctx).Get(append([]byte(types.VaultOwnerKey), address...))
	if err != nil || !types.IsDepot(string(raw)) {
		return "", err
	}
	return string(raw), nil
}

// Check the final recipient as well as the source, including raw bank sends,
// multisends and IBC receive. The permit lives only on this keeper call.
func (k Keeper) FleetDepotSendRestriction(ctx context.Context, from, to sdk.AccAddress, coins sdk.Coins) (sdk.AccAddress, error) {
	for _, a := range []sdk.AccAddress{from, to} {
		id, err := k.FleetDepotVaultID(ctx, a)
		if err != nil {
			return nil, err
		}
		if id == "" {
			continue
		}
		addr, err := types.VaultAddress(id)
		permit, ok := ctx.Value(depotPermitKey{}).(depotPermit)
		if err != nil || !addr.Equals(a) || !ok || !from.Equals(permit.from) || !to.Equals(permit.to) || !coins.Equal(permit.coins) {
			return nil, depotError("restricted_vault")
		}
	}
	return to, nil
}

func (cc *CurrentContext) depotAddress(id string) (sdk.AccAddress, error) {
	if !types.IsDepot(id) {
		v, err := cc.GetVault(id)
		if err != nil {
			return nil, err
		}
		return v.Address(), nil
	}
	d, err := cc.GetExistingFleetDepot(id)
	if err != nil {
		return nil, err
	}
	if d.vaultChecked {
		return d.address, nil
	}
	if owner, ok := cc.k.GetVaultOwner(cc.ctx, d.address); !ok || owner != id || cc.k.accountKeeper.GetAccount(cc.ctx, d.address) == nil {
		return nil, depotError("missing_vault")
	}
	d.vaultChecked = true
	return d.address, nil
}

func (cc *CurrentContext) payDepot(fromID, toID string, coins sdk.Coins) (sdk.AccAddress, sdk.AccAddress, error) {
	return cc.moveDepotCoins(fromID, toID, coins, false)
}

// A depot address is predictable before its guild exists, so anyone may leave
// coins there. Only a withdrawal to the guild vault may carry another denom,
// which keeps trading in guild tokens while nothing stays stranded.
func (cc *CurrentContext) moveDepotCoins(fromID, toID string, coins sdk.Coins, anyDenom bool) (sdk.AccAddress, sdk.AccAddress, error) {
	if !coins.IsValid() || !coins.IsAllPositive() || len(coins) == 0 || fromID == toID {
		return nil, nil, depotError("invalid_amount")
	}
	for _, c := range coins {
		guild, ok := strings.CutPrefix(c.Denom, "uguild.")
		kind, _, err := types.ParseAssetOwnerID(guild)
		if !anyDenom && (!ok || err != nil || kind != types.ObjectType_guild || cc.GetGuild(guild).CheckGuild() != nil) {
			return nil, nil, depotError("guild_tokens_only")
		}
	}
	if err := cc.k.requireSendableAmount(cc.ctx, coins); err != nil {
		return nil, nil, err
	}
	from, err := cc.depotAddress(fromID)
	if err != nil {
		return nil, nil, err
	}
	to, err := cc.depotAddress(toID)
	if err != nil {
		return nil, nil, err
	}
	if cc.k.bankKeeper.BlockedAddr(to) || from.Equals(to) {
		return nil, nil, depotError("invalid_recipient")
	}
	for _, coin := range coins {
		if cc.k.bankKeeper.SpendableCoin(cc.ctx, from, coin.Denom).Amount.LT(coin.Amount) {
			return nil, nil, depotError("insufficient_funds")
		}
	}
	for _, id := range []string{fromID, toID} {
		if !types.IsDepot(id) {
			if _, err = cc.EnsureVaults(id); err != nil {
				return nil, nil, err
			}
		}
	}
	err = cc.k.bankKeeper.SendCoins(depotTransferContext(cc.ctx, from, to, coins), from, to, coins)
	return from, to, err
}

func (cc *CurrentContext) treasury(actor *PlayerCache, msg *types.MsgVaultSend) error {
	id, other, direction := msg.OwnerId, msg.RecipientOwnerId, "withdraw"
	if !types.IsDepot(id) {
		id, other, direction = other, id, "fund"
	}
	d, err := cc.GetExistingFleetDepot(id)
	if err != nil {
		return err
	}
	if other != d.guild.ID() {
		return depotError("wrong_parent")
	}
	if err := cc.PermissionCheck(d.guild, actor, types.PermTokenTransfer); err != nil {
		return err
	}
	from, to, err := cc.moveDepotCoins(msg.OwnerId, msg.RecipientOwnerId, msg.Amount, direction == "withdraw")
	if err != nil {
		return err
	}
	cc.actionEvents = append(cc.actionEvents, &types.EventFleetDepotTreasury{
		EventFleetDepotTreasuryDetail: &types.EventFleetDepotTreasuryDetail{
			PlayerId: actor.ID(), CallerAddress: msg.Creator, DepotId: id, GuildId: other,
			Direction: direction, PayerAddress: from.String(), PayeeAddress: to.String(),
			Amount: msg.Amount.String(),
		},
	})
	return nil
}
