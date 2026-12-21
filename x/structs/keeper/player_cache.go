package keeper

import (

	"math/bits"

	"structs/x/structs/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type PlayerCache struct {
	PlayerId string
	CC       *CurrentContext

	Ready bool

	Changed bool
	Deleted bool

	PlayerLoaded bool
	Player       types.Player

	StorageLoaded bool
	Storage       sdk.Coins

	NonceAttributeId             string
	LastActionAttributeId        string
	LoadAttributeId              string
	CapacityAttributeId          string
	StructsLoadAttributeId       string
	CapacitySecondaryAttributeId string
	StoredOreAttributeId         string
}

func (cache *PlayerCache) Commit() {
	if cache.Changed {
		cache.CC.k.logger.Info("Updating Player From Cache", "playerId", cache.PlayerId)
		cache.CC.k.SetPlayer(cache.CC.ctx, cache.Player)
	}
	cache.Changed = false
}

func (cache *PlayerCache) IsChanged() bool {
	return cache.Changed
}

func (cache *PlayerCache) ID() string {
	return cache.PlayerId
}

func (cache *PlayerCache) LoadPlayer() (found bool) {
	cache.Player, cache.PlayerLoaded = cache.CC.k.GetPlayer(cache.CC.ctx, cache.PlayerId)

	return cache.PlayerLoaded
}

func (cache *PlayerCache) LoadStorage() error {
	if !cache.PlayerLoaded {
		return nil // TODO update to be an error
	}
	playerAcc, _ := sdk.AccAddressFromBech32(cache.Player.PrimaryAddress)
	cache.Storage = cache.CC.k.bankKeeper.SpendableCoins(cache.CC.ctx, playerAcc)

	return nil
}

func (cache *PlayerCache) CheckPlayer() error {
	if !cache.PlayerLoaded {
		if !cache.LoadPlayer() {
			return types.NewObjectNotFoundError("player", cache.PlayerId)
		}
	}
	return nil
}

func (cache *PlayerCache) GetPlayer() types.Player {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player
}

func (cache *PlayerCache) GetPlayerId() string { return cache.PlayerId }

// Compatibility functions
func (cache *PlayerCache) GetOwnerId() string     { return cache.PlayerId }
func (cache *PlayerCache) GetOwner() *PlayerCache { return cache }

func (cache *PlayerCache) GetGuildRank() uint64 {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.GuildRank
}
func (cache *PlayerCache) GetPrimaryAddress() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.PrimaryAddress
}
func (cache *PlayerCache) GetPrimaryAccount() sdk.AccAddress {
	acc, _ := sdk.AccAddressFromBech32(cache.GetPrimaryAddress())
	return acc
}
func (cache *PlayerCache) GetIndex() uint64 {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.Index
}

func (cache *PlayerCache) GetFleetId() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.FleetId
}
func (cache *PlayerCache) GetGuildId() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.GuildId
}
func (cache *PlayerCache) GetPlanetId() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.PlanetId
}
func (cache *PlayerCache) GetSubstationId() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.SubstationId
}

func (cache *PlayerCache) GetFleet() *FleetCache {
	fleetId := cache.GetFleetId()
	if fleetId == "" {
		// Player doesn't have a fleet yet; use the player index to
		// create/load one through GetFleet which properly sets CC.
		fleet, _ := cache.CC.GetFleet(cache.GetIndex())
		return fleet
	}
	fleet, _ := cache.CC.GetFleetById(fleetId)
	return fleet
}

func (cache *PlayerCache) GetGuild() *GuildCache { return cache.CC.GetGuild(cache.GetGuildId()) }

func (cache *PlayerCache) GetPlanet() *PlanetCache { return cache.CC.GetPlanet(cache.GetPlanetId()) }

func (cache *PlayerCache) GetSubstation() *SubstationCache {
	return cache.CC.GetSubstation(cache.GetSubstationId())
}

func (cache *PlayerCache) GetNonce() int64 {
	return int64(cache.CC.GetGridAttribute(cache.NonceAttributeId))
}
func (cache *PlayerCache) GetNextNonce() int64 {
	return int64(cache.CC.SetGridAttributeIncrement(cache.NonceAttributeId, 1))
}

func (cache *PlayerCache) GetLastAction() uint64 {
	return cache.CC.GetGridAttribute(cache.LastActionAttributeId)
}

func (cache *PlayerCache) GetLoad() uint64 {
	return cache.CC.GetGridAttribute(cache.LoadAttributeId)
}

func (cache *PlayerCache) GetCapacity() uint64 {
	return cache.CC.GetGridAttribute(cache.CapacityAttributeId)
}

func (cache *PlayerCache) GetCapacitySecondary() uint64 {
	cache.CapacitySecondaryAttributeId = GetGridAttributeIDByObjectId(types.GridAttributeType_connectionCapacity, cache.GetSubstationId())
	return cache.CC.GetGridAttribute(cache.CapacitySecondaryAttributeId)
}

func (cache *PlayerCache) GetStructsLoad() uint64 {
	load, err := cache.productionLoad()
	if err != nil {
		return ^uint64(0)
	}
	return load
}

func (cache *PlayerCache) GetStoredOre() uint64 {
	return cache.CC.GetGridAttribute(cache.StoredOreAttributeId)
}

func (cache *PlayerCache) GetCharge() uint64 {
	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	last := cache.GetLastAction()
	if ctxSDK.BlockHeight() < 0 || uint64(ctxSDK.BlockHeight()) < last {
		return 0
	}
	return uint64(ctxSDK.BlockHeight()) - last
}

// GetAllocatableCapacity clamps for the same reason GetAvailableCapacity below
// does: load may exceed capacity, and a bare subtraction would report an
// over-subscribed player as having nearly 2^64 to give.
func (cache *PlayerCache) GetAllocatableCapacity() uint64 {
	capacity := cache.GetCapacity()
	load := cache.GetLoad()

	if load >= capacity {
		return 0
	}

	return capacity - load
}

func (cache *PlayerCache) GetAvailableCapacity() uint64 {
	available, _ := cache.getPowerHeadroom()
	return available
}

// Both totals can require 65 bits even though each stored attribute is uint64.
// Preserve their carries through comparison and subtraction; saturating the
// totals independently would hide overload when both exceed MaxUint64.
func (cache *PlayerCache) getPowerHeadroom() (uint64, bool) {
	demand, err := cache.productionLoad()
	if err != nil {
		return 0, false
	}
	load, loadCarry := bits.Add64(cache.GetLoad(), demand, 0)
	secondary := cache.GetCapacitySecondary()
	if secondary != 0 {
		station := cache.CC.GetSubstation(cache.GetSubstationId())
		if station.CheckSubstation() != nil {
			secondary = 0
		}
	}
	// Connection shares follow stored grid accounting and bounded GridCascade.
	// A large incoming graph must not make a connected player go offline.
	capacity, capacityCarry := bits.Add64(cache.getUsablePrimaryCapacity(), secondary, 0)
	if loadCarry > capacityCarry || (loadCarry == capacityCarry && load > capacity) {
		return 0, false
	}
	available, borrow := bits.Sub64(capacity, load, 0)
	high, _ := bits.Sub64(capacityCarry, loadCarry, borrow)
	if high != 0 {
		// The public amount and any requested addition are uint64. Clamp only
		// the final nonnegative difference, after exact comparison.
		return ^uint64(0), true
	}
	return available, true
}

func (cache *PlayerCache) GetBuiltQuantity(structTypeId uint64) uint64 {
	typeCountAttributeId := GetStructAttributeIDByObjectIdAndSubIndex(types.StructAttributeType_typeCount, cache.GetPlayerId(), structTypeId)
	return cache.CC.GetStructAttribute(typeCountAttributeId)
}

func (cache *PlayerCache) BuildQuantityIncrement(structTypeId uint64) {
	typeCountAttributeId := GetStructAttributeIDByObjectIdAndSubIndex(types.StructAttributeType_typeCount, cache.GetPlayerId(), structTypeId)
	cache.CC.SetStructAttributeIncrement(typeCountAttributeId, 1)
}

func (cache *PlayerCache) BuildQuantityDecrement(structTypeId uint64) {
	typeCountAttributeId := GetStructAttributeIDByObjectIdAndSubIndex(types.StructAttributeType_typeCount, cache.GetPlayerId(), structTypeId)
	cache.CC.SetStructAttributeDecrement(typeCountAttributeId, 1)
}

func (cache *PlayerCache) StoredOreEmpty() {
	cache.CC.ClearGridAttribute(cache.StoredOreAttributeId)
}

func (cache *PlayerCache) StoredOreDecrement(amount uint64) {
	cache.CC.SetGridAttributeDecrement(cache.StoredOreAttributeId, amount)
}

func (cache *PlayerCache) StoredOreIncrement(amount uint64) {
	cache.CC.SetGridAttributeIncrement(cache.StoredOreAttributeId, amount)
}

func (cache *PlayerCache) StructsLoadDecrement(amount uint64) {
	if err := cache.settleProduction(); err != nil {
		cache.CC.productionErr = err
		return
	}
	cache.CC.SetGridAttributeDecrement(cache.StructsLoadAttributeId, amount)
}

func (cache *PlayerCache) StructsLoadIncrement(amount uint64) {
	if err := cache.settleProduction(); err != nil {
		cache.CC.productionErr = err
		return
	}
	if cache.CC.clock() != nil && amount > ^uint64(0)-cache.CC.GetGridAttribute(cache.StructsLoadAttributeId) {
		cache.CC.productionErr = types.NewPlayerPowerError(cache.ID(), "capacity_exceeded")
		return
	}
	cache.CC.SetGridAttributeIncrement(cache.StructsLoadAttributeId, amount)
}

func (cache *PlayerCache) Discharge() {
	ctxSDK := sdk.UnwrapSDKContext(cache.CC.ctx)
	cache.CC.SetGridAttribute(cache.LastActionAttributeId, uint64(ctxSDK.BlockHeight()))
}

func (cache *PlayerCache) SetPlanetId(planetId string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.PlanetId = planetId
	cache.Changed = true
}

func (cache *PlayerCache) SetFleetId(fleetId string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.FleetId = fleetId
	cache.Changed = true
}

func (cache *PlayerCache) SetPrimaryAddress(address string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}

	// When setting to the primary address, the address upgraded to full rights
	cache.CC.SetPermissions(GetAddressPermissionIDBytes(address), types.PermAll)

	cache.Player.PrimaryAddress = address
	cache.Changed = true
}

func (cache *PlayerCache) DepositRefinedAlpha() error {
	addresses, err := cache.CC.EnsureVaults(cache.ID())
	if err != nil {
		return err
	}
	newAlpha := sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1000000))
	if err := cache.CC.k.bankKeeper.MintCoins(cache.CC.ctx, types.ModuleName, newAlpha); err != nil {
		return err
	}
	return cache.CC.k.bankKeeper.SendCoinsFromModuleToAccount(cache.CC.ctx, types.ModuleName, addresses[0], newAlpha)
}

func (cache *PlayerCache) IsOnline() (online bool) {
	_, online = cache.getPowerHeadroom()
	return
}

func (cache *PlayerCache) IsOffline() bool {
	return !cache.IsOnline()
}

func (cache *PlayerCache) HasPlayerAccount() bool {
	return cache.PlayerId != ""
}

func (cache *PlayerCache) HasPlanet() bool {
	return (cache.GetPlanetId() != "")
}

func (cache *PlayerCache) HasStoredOre() bool {
	return (cache.GetStoredOre() > 0)
}

/* Permissions */
func (cache *PlayerCache) CanAllocateAsSourceBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermSourceAllocation)
}

func (cache *PlayerCache) CanBePlayedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermPlay)
}

func (cache *PlayerCache) CanRaidHashedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermHashRaid)
}

func (cache *PlayerCache) CanBuildHashedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermHashBuild)
}

func (cache *PlayerCache) CanMineHashedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermHashMine)
}

func (cache *PlayerCache) CanRefineHashedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermHashRefine)
}

func (cache *PlayerCache) CanBeUpdatedBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermUpdate)
}

func (cache *PlayerCache) CanManageSubstationConnectionBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermSubstationConnection)
}

func (cache *PlayerCache) CanManageAllocationBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermSourceAllocation)
}

func (cache *PlayerCache) CanRegisterAddressBy(activePlayer *PlayerCache, permissionLevel types.Permission) error {
	return cache.CC.PermissionCheck(cache, activePlayer, permissionLevel)
}

func (cache *PlayerCache) CanRevokeAddressBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermDelete)
}

func (cache *PlayerCache) CanBeAdministeredBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermAdmin)
}

// CanUpdatePrimaryAddressBy gates the primary address swap on the caller holding
// every right rather than just PermAdmin. SetPrimaryAddress grants PermAll to the
// incoming address and the handler moves the balance and delegations with it, so
// anything less would let a narrowly scoped delegate escalate itself -- the same
// escalation CanRegisterAddressBy already prevents.
func (cache *PlayerCache) CanUpdatePrimaryAddressBy(activePlayer *PlayerCache) error {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermAll)
}

func (cache *PlayerCache) CanTransferTokensBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermTokenTransfer)
}

func (cache *PlayerCache) CanInfuseTokensBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermTokenInfuse)
}

func (cache *PlayerCache) CanMigrateTokensBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermTokenMigrate)
}

func (cache *PlayerCache) CanDefuseTokensBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermTokenDefuse)
}

func (cache *PlayerCache) CanManageGuildMembershipBy(activePlayer *PlayerCache) (err error) {
	return cache.CC.PermissionCheck(cache, activePlayer, types.PermGuildMembership)
}

func (cache *PlayerCache) ReadinessCheck() error {
	if cache.IsOffline() {
		return types.NewPlayerPowerError(cache.PlayerId, "offline")
	}
	cache.Ready = true
	return nil
}

func (cache *PlayerCache) AttemptPlanetExplore() (err error) {
	planet := cache.CC.NewPlanet(cache.GetPrimaryAddress(), cache.GetPlayerId())
	cache.SetPlanetId(planet.GetPlanetId())
	return nil
}

func (cache *PlayerCache) CanSupportLoadAddition(additionalLoad uint64) bool {
	available, online := cache.getPowerHeadroom()
	return online && available >= additionalLoad
}

func (cache *PlayerCache) SetGuildRank(rank uint64) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.GuildRank = rank
	cache.Changed = true
}

func (cache *PlayerCache) SetGuild(guildId string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}

	cache.Player.GuildId = guildId
	cache.Changed = true
}

func (cache *PlayerCache) ClearGuild() {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.GuildId = ""
	cache.Changed = true
}

func (cache *PlayerCache) MigrateSubstation(substationId string) {

	cache.DisconnectSubstation()

	if substationId != "" && cache.CC.GetSubstation(substationId).CheckAcceptingConnections() == nil {
		cache.Player.SubstationId = substationId
		cache.CC.k.SetSubstationPlayerIndex(cache.CC.ctx, cache.GetSubstationId(), cache.GetPlayerId())
		cache.GetSubstation().ConnectionCountIncrement(1)
		cache.Changed = true
	}
}

func (cache *PlayerCache) DisconnectSubstation() {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}

	if cache.GetSubstationId() != "" {
		cache.GetSubstation().ConnectionCountDecrement(1)
		cache.CC.k.RemoveSubstationPlayerIndex(cache.CC.ctx, cache.GetSubstationId(), cache.GetPlayerId())
		cache.Player.SubstationId = ""
		cache.Changed = true
	}
}

func (cache *PlayerCache) MigrateGuild(guild *GuildCache) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}

	cache.Player.GuildId = guild.GetGuildId()
	cache.Player.GuildRank = guild.GetEntryRank()
	cache.Changed = true
}

func (cache *PlayerCache) LeaveGuild() {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}

    cache.Player.GuildRank = types.DefaultEntryRank
	cache.Player.GuildId = ""
	cache.Changed = true
}

func (cache *PlayerCache) GetName() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.Name
}

func (cache *PlayerCache) GetPfp() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.Pfp
}

func (cache *PlayerCache) SetName(name string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.Name = name
	cache.Changed = true
}

func (cache *PlayerCache) SetPfp(pfp string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.Pfp = pfp
	cache.Changed = true
}

func (cache *PlayerCache) GetPfpClientRenderAttributes() string {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	return cache.Player.PfpClientRenderAttributes
}

func (cache *PlayerCache) SetPfpClientRenderAttributes(pfpClientRenderAttributes string) {
	if !cache.PlayerLoaded {
		cache.LoadPlayer()
	}
	cache.Player.PfpClientRenderAttributes = pfpClientRenderAttributes
	cache.Changed = true
}

func (cache *PlayerCache) CanUpdateUGCBy(activePlayer *PlayerCache) error {
	return cache.CC.UGCPermissionCheck(cache, activePlayer)
}
