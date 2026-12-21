package keeper

import (
	"cmp"
	"context"
	"slices"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"structs/x/structs/types"
)

// =============================================================================
// Committable Interface
// =============================================================================

// Committable represents any cache that can track and persist changes.
// All complex *Cache types must implement this interface.
type Committable interface {
	// ID returns the unique identifier for this cache
	ID() string

	// IsChanged returns true if any mutations occurred
	IsChanged() bool

	// Commit persists all changes to the KV store
	Commit()
}



// =============================================================================
// CurrentContext
// =============================================================================

// CurrentContext holds all state for a single operation (transaction or block hook).
// It provides entity cache deduplication - the same entity is only loaded once
// per operation, and all accessors return the same cache instance.
//
// Usage in message handlers:
//
//	func (k msgServer) SomeHandler(goCtx context.Context, msg *types.MsgSome) (...) {
//	    ctx := sdk.UnwrapSDKContext(goCtx)
//	    cc := k.NewCurrentContext(ctx)
//	    // ... use cc.GetStruct(), cc.GetPlayer(), etc.
//	    return response, cc.CommitAll()
//	}
//
// Message handlers return commit failures so BaseApp discards the transaction.
// Check the error before publishing a child context or building a receipt.
// Hook entry points that own their context may defer CommitAll when every return
// should flush the work accumulated so far.
type CurrentContext struct {
	production                          map[string]*ProductionCache
	productionClock                     *types.ProductionClock
	clockLoaded, clockDirty, installClock bool
	// Nested combat and teardown helpers cannot return an accounting error.
	// Their handlers check this before committing any cached changes.
	productionErr error
	ctx context.Context
	k   *Keeper



    addresses       map[string]*AddressCache
	addressesByPlayer map[uint64]map[string]*AddressCache
  	gridAttributes   map[string]*GridAttributeCache
  	structAttributes map[string]*StructAttributeCache
  	planetAttributes map[string]*PlanetAttributeCache

	permissions             map[string]*PermissionsCache
	guildRankRegisters      map[string]*GuildRankRegisterCache

	players             map[string]*PlayerCache
	fleetDepots         map[string]*FleetDepotCache
	actionEvents        []sdk.Msg
	eventErr            error
	vaults              map[string]*VaultCache
	fleets              map[uint64]*FleetCache

	agreements          map[string]*AgreementCache
	guilds              map[string]*GuildCache
	guildMembershipApps map[string]*GuildMembershipApplicationCache
	infusions           map[string]*InfusionCache
	// Read-only secondary view of the same caches, maintained on load/re-home.
	infusionsByOwner    map[string]map[string]*InfusionCache
	ownerReactorDiversity map[string]*OwnerReactorDiversityCache
	reactorDiversityPositions map[string]*ReactorDiversityPositionCache
	reactorDiversityParams *types.Params
	planets             map[string]*PlanetCache





	providers           map[string]*ProviderCache
	structs             map[string]*StructCache
	substations         map[string]*SubstationCache





	allocations     map[string]*AllocationCache

	reactors        map[string]*ReactorCache
	structTypes     map[uint64]*StructTypeCache // read-only, never committed


	// Transient combat state (nil outside attack handler, not committed)
	Attack *AttackContext

	// signerAddress is the authenticated address that signed the message being
	// handled (msg.Creator). It is the acting identity for every Layer 1
	// permission check and belongs to the operation, not to any entity: a
	// player may hold many addresses with different permission bits, and
	// PlayerCache instances are shared across every address of that player.
	// Write-once via setSigner so a later lookup of a caller-supplied address
	// can never redefine who is acting.
	signerAddress string

	// State flags
	committed bool
}

// NewCurrentContext creates a fresh context for an operation.
func (k *Keeper) NewCurrentContext(ctx context.Context) *CurrentContext {
	return &CurrentContext{
		production: make(map[string]*ProductionCache),
		ctx: ctx,
		k:   k,


		addresses:       make(map[string]*AddressCache),
		addressesByPlayer: make(map[uint64]map[string]*AddressCache),

		gridAttributes:   make(map[string]*GridAttributeCache),
		structAttributes: make(map[string]*StructAttributeCache),
		planetAttributes: make(map[string]*PlanetAttributeCache),

		permissions:            make(map[string]*PermissionsCache),
		guildRankRegisters:     make(map[string]*GuildRankRegisterCache),


		players:             make(map[string]*PlayerCache),
		fleetDepots:         make(map[string]*FleetDepotCache),
		vaults:              make(map[string]*VaultCache),
		fleets:              make(map[uint64]*FleetCache),

		agreements:          make(map[string]*AgreementCache),

		guilds:              make(map[string]*GuildCache),
		guildMembershipApps: make(map[string]*GuildMembershipApplicationCache),
		infusions:           make(map[string]*InfusionCache),
		infusionsByOwner:    make(map[string]map[string]*InfusionCache),
		ownerReactorDiversity: make(map[string]*OwnerReactorDiversityCache),
		reactorDiversityPositions: make(map[string]*ReactorDiversityPositionCache),
		planets:             make(map[string]*PlanetCache),





		providers:           make(map[string]*ProviderCache),
		structs:             make(map[string]*StructCache),
		substations:         make(map[string]*SubstationCache),





		allocations:     make(map[string]*AllocationCache),

		reactors:        make(map[string]*ReactorCache),
		structTypes:     make(map[uint64]*StructTypeCache),


	}
}

// =============================================================================
// Context Accessors
// =============================================================================

// Context returns the underlying sdk.Context
func (cc *CurrentContext) Context() sdk.Context {
	return sdk.UnwrapSDKContext(cc.ctx)
}

// Keeper returns the keeper reference
func (cc *CurrentContext) Keeper() *Keeper {
	return cc.k
}

// SignerAddress returns the authenticated address acting in this operation, or
// the empty string in block hooks and genesis where nothing signed.
func (cc *CurrentContext) SignerAddress() string {
	return cc.signerAddress
}

// setSigner records the acting address. Calling it twice with the same address
// is a no-op; a second, different address is a programming error, because it
// would mean the operation has two acting identities and permission checks
// could resolve against either.
func (cc *CurrentContext) setSigner(address string) error {
	if cc.signerAddress == address {
		return nil
	}
	if cc.signerAddress != "" {
		return types.NewAddressValidationError(address, "signer_already_set")
	}
	cc.signerAddress = address
	return nil
}

// =============================================================================
// Commit and Lifecycle
// =============================================================================

// blockHookKey marks a context created by BeginBlocker or EndBlocker. Nested
// CurrentContexts inherit it through the SDK context.
type blockHookKey struct{}

// CommitAll persists all changes from all accessed caches.
//
// A production settlement failure recorded during the operation means the
// caches hold power that was only partly settled, so none of it is written.
// Handlers return cc.productionErr before getting here (see
// TestArch_HandlersReturnProductionErrorsBeforeCommit); the panic is the
// backstop for one that does not, and baseapp turns it into a failed
// transaction. A block hook has nothing to recover it, so there the writes are
// dropped and the failure is logged instead of halting the chain.
func (cc *CurrentContext) CommitAll() error {
	if cc.productionErr != nil {
		if hook, _ := cc.ctx.Value(blockHookKey{}).(bool); hook {
			cc.k.logger.Error("Dropping block hook writes after a production accounting failure",
				"error", cc.productionErr,
				"blockHeight", sdk.UnwrapSDKContext(cc.ctx).BlockHeight(),
			)
			cc.committed = true
			return cc.productionErr
		}
		panic(cc.productionErr)
	}
	if cc.committed {
		cc.k.logger.Warn("CurrentContext.CommitAll called multiple times")
		return cc.eventErr
	}

	cc.refreshDirtyReactorDiversity()
	commitCaches(cc.ownerReactorDiversity)
	commitCaches(cc.reactorDiversityPositions)
	commitCaches(cc.players)
	commitCaches(cc.addresses)
	commitCaches(cc.vaults)
	commitCaches(cc.infusions)
	commitCaches(cc.allocations)
	commitCaches(cc.guilds)
	commitCaches(cc.guildMembershipApps)
	commitCaches(cc.fleetDepots)
	commitCaches(cc.fleets)
	commitCaches(cc.agreements)
	commitCaches(cc.planets)
	commitCaches(cc.providers)
	commitCaches(cc.structs)
	commitCaches(cc.substations)
	commitCaches(cc.reactors)
	commitCaches(cc.gridAttributes)
	commitCaches(cc.planetAttributes)
	commitCaches(cc.structAttributes)
	commitCaches(cc.production)
	cc.commitProduction()
	commitCaches(cc.permissions)
	commitCaches(cc.guildRankRegisters)
	for _, event := range cc.actionEvents {
		cc.emitRequired(event)
	}

	cc.committed = true
	return cc.eventErr
}

// Capture the first failure even for caches whose Commit method cannot return
// an error. Market handlers publish their child context only on success.
func (cc *CurrentContext) emitRequired(event sdk.Msg) {
	if cc.eventErr == nil {
		cc.eventErr = cc.Context().EventManager().EmitTypedEvent(event)
		if cc.eventErr != nil {
			cc.k.logger.Error("Required event emission failed", "error", cc.eventErr)
		}
	}
}

// commitCaches commits every entry of a cache map in ascending key order.
//
// Commit order is consensus-sensitive: AddressCache.Commit may allocate an auth
// account number from a global sequence. Sorting makes that order a property of
// state rather than Go's randomized map iteration.
func commitCaches[K cmp.Ordered, V interface{ Commit() }](caches map[K]V) {
	keys := make([]K, 0, len(caches))
	for key := range caches {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	for _, key := range keys {
		caches[key].Commit()
	}
}
