package keeper

import (
	"fmt"

	"cosmossdk.io/core/store"
	"cosmossdk.io/log"
	"cosmossdk.io/store/prefix"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/runtime"
	sdk "github.com/cosmos/cosmos-sdk/types"
	ibckeeper "github.com/cosmos/ibc-go/v10/modules/core/keeper"

	"structs/x/structs/types"
)

type (
	Keeper struct {
		cdc                   codec.BinaryCodec
		storeService          store.KVStoreService
		transientStoreService store.TransientStoreService
		logger                log.Logger

		// the address capable of executing a MsgUpdateParams message. Typically, this
		// should be the x/gov module account.
		authority string

		ibcKeeperFn func() *ibckeeper.Keeper
		transferFn  IBCTransferFn

		bankKeeper    types.BankKeeper
		stakingKeeper types.StakingKeeper
		accountKeeper types.AccountKeeper

		// Split in two because HasDelegatorStartingInfo lives on
		// distribution's Keeper while the lifecycle calls live on its Hooks.
		distributionKeeper types.DistributionKeeper
		distributionHooks  types.DistributionHooks
	}
)

func NewKeeper(
	cdc codec.BinaryCodec,
	storeService store.KVStoreService,
	transientStoreService store.TransientStoreService,
	logger log.Logger,
	authority string,
	ibcKeeperFn func() *ibckeeper.Keeper,
	transferFn IBCTransferFn,

	bankKeeper types.BankKeeper,
	stakingKeeper types.StakingKeeper,
	accountKeeper types.AccountKeeper,
	distributionKeeper types.DistributionKeeper,
	distributionHooks types.DistributionHooks,
) Keeper {
	if _, err := sdk.AccAddressFromBech32(authority); err != nil {
		panic(fmt.Sprintf("invalid authority address: %s", authority))
	}

	k := Keeper{
		cdc:                   cdc,
		storeService:          storeService,
		transientStoreService: transientStoreService,
		authority:             authority,
		logger:                logger.With("module", "structs"),
		ibcKeeperFn:           ibcKeeperFn,
		transferFn:            transferFn,

		bankKeeper:    bankKeeper,
		stakingKeeper: stakingKeeper,
		accountKeeper: accountKeeper,

		distributionKeeper: distributionKeeper,
		distributionHooks:  distributionHooks,
	}

	if transientStoreService == nil {
		panic("structs keeper requires a transient store service for ante throttle features")
	}

	return k
}

// GetAuthority returns the module's authority.
func (k Keeper) GetAuthority() string {
	return k.authority
}

// Logger returns a module-specific logger.
func (k Keeper) Logger() log.Logger {
	return k.logger.With("module", fmt.Sprintf("x/%s", types.ModuleName))
}

// ----------------------------------------------------------------------------
// IBC Keeper Logic (IBC v10 - no capability required)
// ----------------------------------------------------------------------------

// ChanCloseInit defines a wrapper function for the channel Keeper's function.
func (k *Keeper) ChanCloseInit(ctx sdk.Context, portID, channelID string) error {
	return k.ibcKeeperFn().ChannelKeeper.ChanCloseInit(ctx, portID, channelID)
}

// ShouldBound checks if the IBC app module can be bound to the desired port
// In IBC v10, port binding is handled automatically by the router
func (k *Keeper) ShouldBound(ctx sdk.Context, portID string) bool {
	// In IBC v10, ports are registered via the router, not bound explicitly
	return true
}

// BindPort is a no-op in IBC v10 as ports are registered via the router
// This method is kept for backwards compatibility with InitGenesis
func (k *Keeper) BindPort(ctx sdk.Context, portID string) error {
	// In IBC v10, port binding is handled automatically through the router
	// Just set the port in state for reference
	k.SetPort(ctx, portID)
	return nil
}

// GetPort returns the portID for the IBC app module. Used in ExportGenesis
func (k *Keeper) GetPort(ctx sdk.Context) string {
	storeAdapter := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	store := prefix.NewStore(storeAdapter, []byte{})
	return string(store.Get(types.PortKey))
}

// SetPort sets the portID for the IBC app module. Used in InitGenesis
func (k *Keeper) SetPort(ctx sdk.Context, portID string) {
	storeAdapter := runtime.KVStoreAdapter(k.storeService.OpenKVStore(ctx))
	store := prefix.NewStore(storeAdapter, []byte{})
	store.Set(types.PortKey, []byte(portID))
}

// BankKeeper returns the bank keeper
func (k Keeper) BankKeeper() types.BankKeeper {
	return k.bankKeeper
}

// StakingKeeper returns the staking keeper
func (k Keeper) StakingKeeper() types.StakingKeeper {
	return k.stakingKeeper
}

// AccountKeeper returns the account keeper
func (k Keeper) AccountKeeper() types.AccountKeeper {
	return k.accountKeeper
}

// DistributionKeeper returns the distribution keeper
func (k Keeper) DistributionKeeper() types.DistributionKeeper {
	return k.distributionKeeper
}

// DistributionHooks returns the distribution staking hooks
func (k Keeper) DistributionHooks() types.DistributionHooks {
	return k.distributionHooks
}
