package keeper

import (
	"math/big"
	"structs/x/structs/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	// Used in Randomness Orb

	errorsmod "cosmossdk.io/errors"
	"cosmossdk.io/math"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

/*

message Guild {
  string id                 = 1;
  uint64 index              = 2;

  string endpoint           = 3;

  string creator            = 4;
  string owner              = 5;

  uint64 joinInfusionMinimum = 6;
  guildJoinBypassLevel joinInfusionMinimumBypassByRequest   = 7 [(amino.dont_omitempty) = true];
  guildJoinBypassLevel joinInfusionMinimumBypassByInvite    = 8 [(amino.dont_omitempty) = true];

  string primaryReactorId    = 9;
  string entrySubstationId   = 10;
*/

type GuildCache struct {
	GuildId string
	CC      *CurrentContext

	Changed bool
	Ready   bool

	GuildLoaded bool
	Guild       types.Guild
}

func (cache *GuildCache) Commit() {
	if cache.Changed {
		cache.CC.k.logger.Info("Updating Guild From Cache", "guildId", cache.GuildId)
		cache.CC.k.SetGuild(cache.CC.ctx, cache.Guild)
	}
	cache.Changed = false
}

func (cache *GuildCache) IsChanged() bool {
	return cache.Changed
}

func (cache *GuildCache) ID() string {
	return cache.GuildId
}

/* Separate Loading functions for each of the underlying containers */

// Load the Guild record
func (cache *GuildCache) LoadGuild() bool {
	cache.Guild, cache.GuildLoaded = cache.CC.k.GetGuild(cache.CC.ctx, cache.GuildId)

	// Guild records written before v0.21.0 have no bank fee fields, so the
	// non-nullable LegacyDec members decode as nil. Any arithmetic on them
	// panics, and (worse) re-marshaling a nil non-nullable LegacyDec panics
	// too, which would halt on the next SetGuild. Normalize to zero on load so
	// every downstream read/commit path is safe regardless of migration order.
	if cache.GuildLoaded {
		cache.Guild.NormalizeBankFees()
	}

	return cache.GuildLoaded
}

/* Getters
 * These will always perform a Load first on the appropriate data if it hasn't occurred yet.
 */
func (cache *GuildCache) CheckGuild() error {
	if !cache.GuildLoaded {
		if !cache.LoadGuild() {
			return types.NewObjectNotFoundError("guild", cache.GuildId)
		}
	}
	return nil
}

func (cache *GuildCache) GetGuild() types.Guild {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild
}
func (cache *GuildCache) GetGuildId() string { return cache.GuildId }

// Get the Owner data
func (cache *GuildCache) GetOwnerId() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.Owner
}
func (cache *GuildCache) GetOwner() *PlayerCache {
	return cache.CC.GetPlayer(cache.GetOwnerId())
}

func (cache *GuildCache) GetJoinInfusionMinimum() uint64 {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.JoinInfusionMinimum
}
func (cache *GuildCache) GetJoinInfusionMinimumBypassByInvite() types.GuildJoinBypassLevel {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.JoinInfusionMinimumBypassByInvite
}
func (cache *GuildCache) GetJoinInfusionMinimumBypassByRequest() types.GuildJoinBypassLevel {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.JoinInfusionMinimumBypassByRequest
}
func (cache *GuildCache) GetEntrySubstationId() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.EntrySubstationId
}
func (cache *GuildCache) GetSubstation() (substation *SubstationCache) {
	if cache.GetEntrySubstationId() != "" {
		substation = cache.CC.GetSubstation(cache.GetEntrySubstationId())
	}
	return
}

func (cache *GuildCache) GetEntryRank() uint64 {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.EntryRank
}

func (cache *GuildCache) GetPrimaryReactorId() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.PrimaryReactorId
}

func (cache *GuildCache) GetBankConvertInFee() math.LegacyDec {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	if cache.Guild.BankConvertInFee.IsNil() {
		return math.LegacyZeroDec()
	}
	return cache.Guild.BankConvertInFee
}

func (cache *GuildCache) GetBankConvertOutFee() math.LegacyDec {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	if cache.Guild.BankConvertOutFee.IsNil() {
		return math.LegacyZeroDec()
	}
	return cache.Guild.BankConvertOutFee
}

func (cache *GuildCache) GetCreator() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.Creator
}

func (cache *GuildCache) GetBankCollateralPool() sdk.AccAddress {
	return authtypes.NewModuleAddress(types.GuildBankCollateralPool + cache.GetGuildId())
}
func (cache *GuildCache) GetBankDenom() string { return "uguild." + cache.GetGuildId() }

/* Permissions */

/*
   PermGuildAll = PermAdmin | PermUpdate | PermDelete | PermGuildMembership |
                   PermGuildEndpointUpdate | PermGuildJoinConstraintsUpdate | PermGuildSubstationUpdate |
                   PermGuildTokenBurn | PermGuildTokenMint
*/

// Delete Permission
func (cache *GuildCache) CanDeleteBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermDelete)
}

// Update Permission
func (cache *GuildCache) CanUpdateBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermUpdate)
}

// Update Permission
func (cache *GuildCache) CanTransferOwnershipBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionAdministrationCheck(cache, activePlayer)
}

// CanUpdatePrimaryReactorBy gates MsgGuildUpdatePrimaryReactor. The primary
// reactor is structurally bound to the guild's economic surface (token mints,
// guild bank, member infusion routing) so we deliberately reuse PermAdmin
// rather than minting a new permission bit (which would force a permission-
// register migration). Practically this means only the guild owner (and any
// player explicitly granted PermAdmin on the guild object) can rotate it.
func (cache *GuildCache) CanUpdatePrimaryReactorBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermAdmin)
}

func (cache *GuildCache) CanUpdateEndpointBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildEndpointUpdate)
}

// CanUpdateBankFeesBy gates MsgGuildUpdateBankConvertInFee and
// MsgGuildUpdateBankConvertOutFee. Bank fees are a treasury lever with the same
// blast radius as token mint/burn (a 100% out-fee freezes every holder's exit),
// so we deliberately reuse PermAdmin rather than minting a new permission bit
// (which would force a permission-register migration), matching the
// CanUpdatePrimaryReactorBy precedent. Only the guild owner (and any player
// explicitly granted PermAdmin on the guild object) can change fees.
func (cache *GuildCache) CanUpdateBankFeesBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermAdmin)
}

func (cache *GuildCache) CanUpdateJoinConstraintsBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildJoinConstraintsUpdate)
}

func (cache *GuildCache) CanUpdateSubstationBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildSubstationUpdate)
}

func (cache *GuildCache) CanBurnTokenBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildTokenBurn)
}

func (cache *GuildCache) CanMintTokenBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildTokenMint)
}

func (cache *GuildCache) CanAllocateAsSourceBy(activePlayer *PlayerCache) error {
	if err := cache.CheckGuild(); err != nil { return err }
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermSourceAllocation)
}

// Associations Permission
func (cache *GuildCache) CanAddMembersByProxy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildMembership)
}

// CanInviteMembers, CanApproveMembershipRequest and CanRequestMembership all
// switch on a stored proto3 enum, which is untrusted input: the generated
// decoder accepts any int32, so a level outside the declared three can reach
// these from a record written before the update handlers validated their input,
// or from a genesis file. Each switch therefore ends in a default that denies.
// Without it the unmatched value left err nil and every membership gate opened
// — the sharpest case being CanApproveMembershipRequest, where an undeclared
// level demanded nothing at all while permissioned demands PermGuildMembership
// and member demands existing membership or ownership.
func (cache *GuildCache) CanInviteMembers(activePlayer *PlayerCache) (err error) {

	switch cache.GetJoinInfusionMinimumBypassByInvite() {
	// Invites are currently closed
	case types.GuildJoinBypassLevel_closed:
		err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "not_allowed").WithJoinType("invite")

	// Only specific players can invite
	case types.GuildJoinBypassLevel_permissioned:
		err = cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildMembership)

	// Members can invite, and so can the owner: they may staff a guild
	// they hold without joining it.
	//
	// This tier waives the grant on the guild object, not the ceiling on the
	// signing key. See SignerPermissionCheck: opening a guild's join policy is
	// about who has standing, and must not silently un-scope every delegated key
	// its members hold. The permissioned tier above keeps that ceiling through
	// PermissionCheck, so skipping it here gave one key two different answers
	// depending on a setting that has nothing to do with it.
	case types.GuildJoinBypassLevel_member:
		if cache.GetOwnerId() != activePlayer.ID() && activePlayer.GetGuildId() != cache.GetGuildId() {
			err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "not_member")
			break
		}
		err = cache.CC.SignerPermissionCheck(types.PermGuildMembership)

	// Undeclared, or declared but without policy written for it yet
	default:
		err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "invalid_bypass_level").WithJoinType("invite")
	}
	return
}

func (cache *GuildCache) CanApproveMembershipRequest(activePlayer *PlayerCache) (err error) {
	switch cache.GetJoinInfusionMinimumBypassByRequest() {
	// Invites are currently closed
	case types.GuildJoinBypassLevel_closed:
		err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "not_allowed").WithJoinType("request")

	// Only specific players can request
	case types.GuildJoinBypassLevel_permissioned:
		err = cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildMembership)

	// Members can approve, and so can the owner: they may staff a guild
	// they hold without joining it.
	//
	// The signing key still has to carry the bit; see CanInviteMembers above.
	case types.GuildJoinBypassLevel_member:
		if cache.GetOwnerId() != activePlayer.ID() && activePlayer.GetGuildId() != cache.GetGuildId() {
			err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "not_member")
			break
		}
		err = cache.CC.SignerPermissionCheck(types.PermGuildMembership)

	// Undeclared, or declared but without policy written for it yet
	default:
		err = types.NewGuildMembershipError(cache.GetGuildId(), activePlayer.GetPlayerId(), "invalid_bypass_level").WithJoinType("request")
	}
	return
}

func (cache *GuildCache) CanKickMembers(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildMembership)
}

func (cache *GuildCache) CanRequestMembership() (err error) {
	switch cache.GetJoinInfusionMinimumBypassByRequest() {
	// Invites are currently closed
	case types.GuildJoinBypassLevel_closed:
		err = types.NewGuildMembershipError(cache.GetGuildId(), "", "not_allowed").WithJoinType("request")

	// Anyone may ask under either open level. Submitting a request is not the
	// gate — CanApproveMembershipRequest is — but these two are spelled out
	// rather than left to fall through, so the default below means "undeclared"
	// rather than "everything the cases above missed".
	case types.GuildJoinBypassLevel_permissioned, types.GuildJoinBypassLevel_member:

	default:
		err = types.NewGuildMembershipError(cache.GetGuildId(), "", "invalid_bypass_level").WithJoinType("request")
	}
	return
}

/* Temporary Banking Infrastructure */

// validateGuildBankAmount rejects values that cannot be represented by the
// guild-bank message and event schema. Transaction amounts and token supply
// are bounded here; aggregate alpha collateral uses the SDK's full balance range.
func validateGuildBankAmount(parameter string, amount math.Int, requirePositive bool) error {
	if amount.IsNil() {
		return types.NewParameterValidationError(parameter, 0, "nil")
	}
	if requirePositive && !amount.IsPositive() {
		return types.NewParameterValidationError(parameter, 0, "must_be_positive")
	}
	if !amount.IsUint64() {
		return types.NewParameterValidationError(parameter, 0, "out_of_range")
	}
	return nil
}

func (cache *GuildCache) BankMint(amountAlpha math.Int, amountToken math.Int, player *PlayerCache) error {

	if err := validateGuildBankAmount("amountAlpha", amountAlpha, true); err != nil {
		return err
	}
	if err := validateGuildBankAmount("amountToken", amountToken, true); err != nil {
		return err
	}

	// Reject a mint that would push total supply past uint64. GetSupply and the
	// redeem/convert ratio math read supply as uint64, so an overflowed supply
	// would make every redeem and convert fail permanently, bricking holders.
	supply := cache.CC.k.bankKeeper.GetSupply(cache.CC.ctx, cache.GetBankDenom()).Amount
	if err := validateGuildBankAmount("bankSupply", supply.Add(amountToken), true); err != nil {
		return err
	}

	alphaCollateralCoin := sdk.NewCoin("ualpha", amountAlpha)
	alphaCollateralCoins := sdk.NewCoins(alphaCollateralCoin)

	guildTokenCoin := sdk.NewCoin(cache.GetBankDenom(), amountToken)
	guildTokenCoins := sdk.NewCoins(guildTokenCoin)

	// Minting spends guild treasury, independently of the actor's personal funds.
	vault, err := cache.CC.GetVault(cache.ID())
	if err != nil {
		return err
	}
	if err := vault.CanUseBy(player, types.PermTokenTransfer); err != nil {
		return err
	}
	if !cache.CC.k.bankKeeper.HasBalance(cache.CC.ctx, vault.Address(), alphaCollateralCoin) {
		return types.NewParameterValidationError("guild_vault_balance", amountAlpha.Uint64(), "insufficient_alpha")
	}

	if _, err := cache.CC.EnsureVaults(cache.ID()); err != nil {
		return err
	}
	errSend := cache.CC.k.bankKeeper.SendCoins(cache.CC.ctx, vault.Address(), cache.GetBankCollateralPool(), alphaCollateralCoins)
	if errSend != nil {
		return errSend
	}

	// Mint new Guild Token
	errMint := cache.CC.k.bankKeeper.MintCoins(cache.CC.ctx, types.ModuleName, guildTokenCoins)
	if errMint != nil {
		return errMint
	}

	// Issuance belongs to the guild treasury; collateral remains in its own pool.
	errTransfer := cache.CC.k.bankKeeper.SendCoinsFromModuleToAccount(cache.CC.ctx, types.ModuleName, vault.Address(), guildTokenCoins)
	if errTransfer != nil {
		return errTransfer
	}

	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	_ = ctxSDK.EventManager().EmitTypedEvent(&types.EventGuildBankMint{
		EventGuildBankMintDetail: &types.EventGuildBankMintDetail{
			GuildId: cache.GetGuildId(), AmountAlpha: amountAlpha.Uint64(),
			AmountToken: amountToken.Uint64(), PlayerId: player.GetPlayerId(),
		},
	})

	return nil
}

// BankConvert converts ualpha into this guild's token at the current collateral
// ratio. It is ratio-preserving: the full amountAlpha (including the convert-in
// fee) is added to collateral, and tokens are minted against the net alpha, so
// the alpha-backing-per-token for existing holders never decreases.
//
// Math is pure math.Int (multiply THEN floor-divide) to avoid the amplified
// rounding of LegacyDec.Quo; the fee rate is the only LegacyDec, applied with
// the exact MulInt(...).Ceil() form so it always rounds in the pool's favor.
//
// Requires supply > 0 AND collateral > 0: with either at zero the ratio is
// undefined and (collateral == 0) an admin could mint unbounded tokens per
// alpha. Bootstrapping a fresh bank stays on the admin BankMint path.
//
// Returns the amount of guild token minted to the player.
func (cache *GuildCache) BankConvert(amountAlpha math.Int, minAmountToken math.Int, player *PlayerCache) (math.Int, error) {

	vault, vaultErr := cache.CC.GetVault(player.ID())
	if vaultErr != nil {
		return math.ZeroInt(), vaultErr
	}

	if err := validateGuildBankAmount("amountAlpha", amountAlpha, true); err != nil {
		return math.ZeroInt(), err
	}

	alphaCoin := sdk.NewCoin("ualpha", amountAlpha)
	alphaCoins := sdk.NewCoins(alphaCoin)

	if !cache.CC.k.bankKeeper.HasBalance(cache.CC.ctx, vault.Address(), alphaCoin) {
		return math.ZeroInt(), types.NewPlayerAffordabilityError(player.GetPlayerId(), "convert", amountAlpha.String()+" ualpha")
	}

	// Snapshot the pool BEFORE moving any alpha in.
	collateral := cache.CC.k.bankKeeper.SpendableCoin(cache.CC.ctx, cache.GetBankCollateralPool(), "ualpha").Amount
	supply := cache.CC.k.bankKeeper.GetSupply(cache.CC.ctx, cache.GetBankDenom()).Amount

	if collateral.IsNil() || !collateral.IsPositive() {
		return math.ZeroInt(), types.NewParameterValidationError("bank_ratio", 0, "undefined")
	}
	if err := validateGuildBankAmount("bankSupply", supply, true); err != nil {
		return math.ZeroInt(), types.NewParameterValidationError("bank_ratio", 0, "undefined")
	}

	// Fee rounds up (guild-favored); tokensOut = floor(netAlpha * supply / collateral).
	feeAlpha := cache.GetBankConvertInFee().MulInt(amountAlpha).Ceil().TruncateInt()
	netAlpha := amountAlpha.Sub(feeAlpha)
	tokensOut := netAlpha.Mul(supply).Quo(collateral)

	if err := validateGuildBankAmount("amountToken", tokensOut, true); err != nil {
		if !tokensOut.IsNil() && !tokensOut.IsPositive() {
			return math.ZeroInt(), types.NewParameterValidationError("amountToken", 0, "conversion_too_small")
		}
		return math.ZeroInt(), err
	}
	if tokensOut.LT(minAmountToken) {
		return math.ZeroInt(), types.NewParameterValidationError("minAmountToken", minAmountToken.Uint64(), "slippage")
	}
	// Conversion mints supply just like BankMint. Bounding each operand alone
	// lets a valid conversion strand holders above the redemption supply limit.
	if err := validateGuildBankAmount("bankSupply", supply.Add(tokensOut), true); err != nil {
		return math.ZeroInt(), err
	}

	guildTokenCoins := sdk.NewCoins(sdk.NewCoin(cache.GetBankDenom(), tokensOut))

	// Full alpha (fee included) into collateral.
	if _, err := cache.CC.EnsureVaults(player.ID()); err != nil {
		return math.ZeroInt(), err
	}
	errSend := cache.CC.k.bankKeeper.SendCoins(cache.CC.ctx, vault.Address(), cache.GetBankCollateralPool(), alphaCoins)
	if errSend != nil {
		return math.ZeroInt(), errSend
	}

	errMint := cache.CC.k.bankKeeper.MintCoins(cache.CC.ctx, types.ModuleName, guildTokenCoins)
	if errMint != nil {
		return math.ZeroInt(), errMint
	}

	errTransfer := cache.CC.k.bankKeeper.SendCoinsFromModuleToAccount(cache.CC.ctx, types.ModuleName, vault.Address(), guildTokenCoins)
	if errTransfer != nil {
		return math.ZeroInt(), errTransfer
	}

	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	_ = ctxSDK.EventManager().EmitTypedEvent(&types.EventGuildBankConvert{
		EventGuildBankConvertDetail: &types.EventGuildBankConvertDetail{
			GuildId: cache.GetGuildId(), AmountAlpha: amountAlpha.Uint64(),
			Fee: feeAlpha.Uint64(), AmountToken: tokensOut.Uint64(), PlayerId: player.GetPlayerId(),
		},
	})

	return tokensOut, nil
}

// BankRedeem burns amountToken and returns the pro-rata share of collateral,
// less the guild's convert-out fee (which stays in collateral). Returns the net
// alpha paid out to the player. Public messages require a nonzero
// minAmountAlpha; zero is reserved for an internally composed conversion leg.
//
// The pro-rata share uses exact integer arithmetic (grossAlpha = floor(amountToken
// * collateral / supply)). This intentionally differs from the pre-v0.21.0
// divide-first LegacyDec formula, whose banker's rounding could overpay the
// redeemer at large collateral; the Int form always rounds in the pool's favor.
func (cache *GuildCache) BankRedeem(amountToken math.Int, minAmountAlpha math.Int, player *PlayerCache) (math.Int, error) {

	vault, vaultErr := cache.CC.GetVault(player.ID())
	if vaultErr != nil {
		return math.ZeroInt(), vaultErr
	}

	if err := validateGuildBankAmount("amountToken", amountToken, true); err != nil {
		return math.ZeroInt(), err
	}

	alphaCollateralBalance := cache.CC.k.bankKeeper.SpendableCoin(cache.CC.ctx, cache.GetBankCollateralPool(), "ualpha")
	guildTokenSupply := cache.CC.k.bankKeeper.GetSupply(cache.CC.ctx, cache.GetBankDenom())

	if alphaCollateralBalance.Amount.IsNil() || !alphaCollateralBalance.Amount.IsPositive() {
		return math.ZeroInt(), types.NewParameterValidationError("bank_ratio", 0, "undefined")
	}
	if err := validateGuildBankAmount("bankSupply", guildTokenSupply.Amount, true); err != nil {
		return math.ZeroInt(), types.NewParameterValidationError("bank_ratio", 0, "undefined_or_out_of_range")
	}

	guildTokenCoin := sdk.NewCoin(cache.GetBankDenom(), amountToken)
	guildTokenCoins := sdk.NewCoins(guildTokenCoin)

	if !cache.CC.k.bankKeeper.HasBalance(cache.CC.ctx, vault.Address(), guildTokenCoin) {
		return math.ZeroInt(), types.NewPlayerAffordabilityError(player.GetPlayerId(), "redeem", amountToken.String()+" "+cache.GetBankDenom())
	}

	// The pool can aggregate more alpha than one transaction can pay. A uint64
	// token amount times an SDK balance (at most 256 bits) needs up to 320 bits;
	// divide exactly before returning to math.Int and the uint64 event domain.
	// Reject an oversized quote before fees, burns or transfers. The amount of
	// work is bounded by these fixed widths, not by the number of deposits.
	gross := new(big.Int).Mul(amountToken.BigInt(), alphaCollateralBalance.Amount.BigInt())
	gross.Quo(gross, guildTokenSupply.Amount.BigInt())
	if !gross.IsUint64() {
		return math.ZeroInt(), types.NewParameterValidationError("amountAlpha", 0, "out_of_range")
	}
	grossAlpha := math.NewIntFromUint64(gross.Uint64())
	feeAlpha := cache.GetBankConvertOutFee().MulInt(grossAlpha).Ceil().TruncateInt()
	netAlpha := grossAlpha.Sub(feeAlpha)

	if err := validateGuildBankAmount("amountAlpha", netAlpha, false); err != nil {
		return math.ZeroInt(), err
	}

	if netAlpha.LT(minAmountAlpha) {
		return math.ZeroInt(), types.NewParameterValidationError("minAmountAlpha", minAmountAlpha.Uint64(), "slippage")
	}

	// Move the tokens back to the module and burn them.
	if _, err := cache.CC.EnsureVaults(player.ID()); err != nil {
		return math.ZeroInt(), err
	}
	errReturn := cache.CC.k.bankKeeper.SendCoinsFromAccountToModule(cache.CC.ctx, vault.Address(), types.ModuleName, guildTokenCoins)
	if errReturn != nil {
		return math.ZeroInt(), errReturn
	}
	errBurn := cache.CC.k.bankKeeper.BurnCoins(cache.CC.ctx, types.ModuleName, guildTokenCoins)
	if errBurn != nil {
		return math.ZeroInt(), errBurn
	}

	// Move the net alpha to the player; the fee remains in collateral.
	if netAlpha.IsPositive() {
		alphaAmountCoins := sdk.NewCoins(sdk.NewCoin("ualpha", netAlpha))
		errAlpha := cache.CC.k.bankKeeper.SendCoins(cache.CC.ctx, cache.GetBankCollateralPool(), vault.Address(), alphaAmountCoins)
		if errAlpha != nil {
			return math.ZeroInt(), errAlpha
		}
	}

	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	_ = ctxSDK.EventManager().EmitTypedEvent(&types.EventGuildBankRedeem{
		EventGuildBankRedeemDetail: &types.EventGuildBankRedeemDetail{
			GuildId: cache.GetGuildId(), AmountAlpha: netAlpha.Uint64(),
			AmountToken: amountToken.Uint64(), PlayerId: player.GetPlayerId(), Fee: feeAlpha.Uint64(),
		},
	})

	return netAlpha, nil
}

func (cache *GuildCache) BankConfiscateAndBurn(amountToken math.Int, address string) error {

	if err := validateGuildBankAmount("amountToken", amountToken, true); err != nil {
		return err
	}

	guildTokenCoin := sdk.NewCoin(cache.GetBankDenom(), amountToken)
	guildTokenCoins := sdk.NewCoins(guildTokenCoin)

	// Confiscate
	playerAcc, errAddr := sdk.AccAddressFromBech32(address)
	if errAddr != nil {
		return errAddr
	}
	canonicalAddress := playerAcc.String()

	if cache.CC.k.IsLegacyGuildBankEscrow(cache.CC.ctx, canonicalAddress) {
		return types.NewGuildBankConfiscationError(
			cache.GetGuildId(), cache.GetBankDenom(), canonicalAddress, "ibc_escrow_backing",
		)
	}

	providerId, poolKind, isProviderPool := cache.CC.k.GetProviderPoolAddress(cache.CC.ctx, canonicalAddress)
	if isProviderPool && poolKind == ProviderPoolKindCollateral {
		providerCache := cache.CC.GetProvider(providerId)
		protected := math.ZeroInt()
		if providerCache.LoadProvider() {
			provider := providerCache.GetProvider()
			if provider.Rate.Denom == cache.GetBankDenom() {
				var err error
				protected, err = cache.CC.checkProviderReserve(provider, false)
				if err != nil {
					return types.NewGuildBankConfiscationError(
						cache.GetGuildId(), cache.GetBankDenom(), canonicalAddress, "invalid_provider_reserve",
					)
				}
			}
		} else if _, recovering := cache.CC.k.GetProviderRecovery(cache.CC.ctx, providerId); !recovering {
			return types.NewGuildBankConfiscationError(
				cache.GetGuildId(), cache.GetBankDenom(), canonicalAddress, "provider_not_found",
			)
		}

		held := cache.CC.k.bankKeeper.SpendableCoin(cache.CC.ctx, playerAcc, cache.GetBankDenom()).Amount
		confiscatable := held.Sub(protected)
		if confiscatable.IsNegative() {
			confiscatable = math.ZeroInt()
		}
		if amountToken.GT(confiscatable) {
			return types.NewGuildBankConfiscationError(
				cache.GetGuildId(), cache.GetBankDenom(), canonicalAddress, "consumer_collateral",
			).WithAmounts(amountToken.String(), confiscatable.String(), protected.String())
		}
	}

	sendCtx := depotTransferContext(cache.CC.ctx, playerAcc, cache.CC.k.accountKeeper.GetModuleAddress(types.ModuleName), guildTokenCoins)
	errConfiscate := cache.CC.k.bankKeeper.SendCoinsFromAccountToModule(sendCtx, playerAcc, types.ModuleName, guildTokenCoins)
	if errConfiscate != nil {
		return errConfiscate
	}

	// Burn the Guild Token
	errBurn := cache.CC.k.bankKeeper.BurnCoins(cache.CC.ctx, types.ModuleName, guildTokenCoins)
	if errBurn != nil {
		return errBurn
	}

	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	_ = ctxSDK.EventManager().EmitTypedEvent(&types.EventGuildBankConfiscateAndBurn{
		EventGuildBankConfiscateAndBurnDetail: &types.EventGuildBankConfiscateAndBurnDetail{
			GuildId: cache.GetGuildId(), AmountToken: amountToken.Uint64(), Address: canonicalAddress,
		},
	})

	return nil
}

func (cache *GuildCache) SetEndpoint(endpoint string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.Endpoint = endpoint
	cache.Changed = true
}

/* SetOwner removes the outgoing owner's entire direct guild grant. The new
 * owner may explicitly regrant a continuing role; other players' rows remain.
 */
func (cache *GuildCache) SetOwner(owner string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}

	if previousOwner := cache.Guild.Owner; previousOwner != "" && previousOwner != owner {
		cache.CC.ClearPermissions(GetObjectPermissionIDBytes(cache.ID(), previousOwner))
	}

	cache.CC.PermissionAdd(GetObjectPermissionIDBytes(cache.ID(), owner), types.PermGuildAll)
	cache.Guild.Owner = owner
	cache.Changed = true
}

// SetJoinInfusionMinimumBypassByRequest and SetJoinInfusionMinimumBypassByInvite
// reject undeclared enum values before they enter the cache. Genesis validates
// separately because it imports complete records.
func (cache *GuildCache) SetJoinInfusionMinimumBypassByRequest(level types.GuildJoinBypassLevel) error {
	if !level.IsValid() {
		return errorsmod.Wrapf(types.ErrInvalidGuildJoinBypassLevel, "level (%d) on guild (%s)", int32(level), cache.GuildId)
	}
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.JoinInfusionMinimumBypassByRequest = level
	cache.Changed = true
	return nil
}

func (cache *GuildCache) SetJoinInfusionMinimumBypassByInvite(level types.GuildJoinBypassLevel) error {
	if !level.IsValid() {
		return errorsmod.Wrapf(types.ErrInvalidGuildJoinBypassLevel, "level (%d) on guild (%s)", int32(level), cache.GuildId)
	}
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.JoinInfusionMinimumBypassByInvite = level
	cache.Changed = true
	return nil
}

func (cache *GuildCache) SetJoinInfusionMinimum(minimum uint64) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.JoinInfusionMinimum = minimum
	cache.Changed = true
}

func (cache *GuildCache) SetEntrySubstationId(substationId string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.EntrySubstationId = substationId
	cache.Changed = true
}

func (cache *GuildCache) SetPrimaryReactorId(reactorId string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.PrimaryReactorId = reactorId
	cache.Changed = true
}

func (cache *GuildCache) SetBankConvertInFee(fee math.LegacyDec) error {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}

	// A nil dec panics on the range comparison below (and on marshal), so reject
	// it before any arithmetic. A msg-handler panic is a chain-halt DoS vector.
	if fee.IsNil() {
		return types.NewParameterValidationError("bank_convert_in_fee", 0, "nil")
	}

	// 0 <= fee < 1. An exact 100% fee could burn a user's tokens for no output.
	if (!fee.GTE(math.LegacyZeroDec())) || (!fee.LT(math.LegacyOneDec())) {
		return types.NewParameterValidationError("bank_convert_in_fee", 0, "out_of_range")
	}

	cache.Guild.BankConvertInFee = fee
	cache.Changed = true
	return nil
}

func (cache *GuildCache) SetBankConvertOutFee(fee math.LegacyDec) error {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}

	if fee.IsNil() {
		return types.NewParameterValidationError("bank_convert_out_fee", 0, "nil")
	}

	// 0 <= fee < 1. An exact 100% fee could burn a user's tokens for no output.
	if (!fee.GTE(math.LegacyZeroDec())) || (!fee.LT(math.LegacyOneDec())) {
		return types.NewParameterValidationError("bank_convert_out_fee", 0, "out_of_range")
	}

	cache.Guild.BankConvertOutFee = fee
	cache.Changed = true
	return nil
}

func (cache *GuildCache) SetEntryRank(entryRank uint64) error {
	if entryRank == 0 {
		return types.NewParameterValidationError("newEntryRank", entryRank, "must_be_positive")
	}
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	if err := types.ValidateRankPurchaseSettings(entryRank, cache.Guild.RankPurchaseMinimumRank, cache.Guild.JoinByRankPurchaseEnabled); err != nil {
		return err
	}
	cache.Guild.EntryRank = entryRank
	cache.Changed = true
	return nil
}

func (cache *GuildCache) GetName() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.Name
}

func (cache *GuildCache) GetPfp() string {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	return cache.Guild.Pfp
}

func (cache *GuildCache) SetName(name string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.Name = name
	cache.Changed = true
}

func (cache *GuildCache) SetPfp(pfp string) {
	if !cache.GuildLoaded {
		cache.LoadGuild()
	}
	cache.Guild.Pfp = pfp
	cache.Changed = true
}

func (cache *GuildCache) CanUpdateUGCBy(activePlayer *PlayerCache) error {
	return cache.CC.UGCPermissionCheck(cache, activePlayer)
}
