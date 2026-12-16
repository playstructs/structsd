package app

import (
	"bytes"
	"context"

	"cosmossdk.io/depinject"
	circuittypes "cosmossdk.io/x/circuit/types"
	upgradekeeper "cosmossdk.io/x/upgrade/keeper"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	transfer "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	ibcclient "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
)

// MinimumUpgradeLeadBlocks must still remain at the block that passes the
// proposal. It is a consensus rule, independent of block speed and node config.
const MinimumUpgradeLeadBlocks int64 = 100_000

// pausableMessages are the only messages a vote may stop. Together they halt new
// IBC transfers in both directions. Nobody can stop anything without a vote: the
// circuit module's own operators are appointed by a message this policy denies. Acknowledgements,
// timeouts and client updates are deliberately absent: a pause that blocked them
// would strand packets in flight instead of refunding them. Vault transfers check
// MsgTransfer too, so they need no entry of their own.
var pausableMessages = map[string]bool{
	sdk.MsgTypeURL(&transfer.MsgTransfer{}):  true,
	sdk.MsgTypeURL(&channel.MsgRecvPacket{}): true,
}

func checkPausable(urls []string) error {
	if len(urls) == 0 {
		return govtypes.ErrInvalidProposalMsg.Wrap("name the IBC messages to pause or resume")
	}
	for _, url := range urls {
		if !pausableMessages[url] {
			return govtypes.ErrInvalidProposalMsg.Wrapf("%s cannot be paused", url)
		}
	}
	return nil
}

// Scope the policy to proposals and delegated authority. Ordinary messages, including
// votes and deposits, continue to use the SDK's application router.
func governanceConfig() depinject.Config {
	const messageRouter = "github.com/cosmos/cosmos-sdk/baseapp/baseapp.MessageRouter"
	return depinject.Configs(
		depinject.ProvideInModule(govtypes.ModuleName, ProvideGovernanceRouter, ProvideGovernanceHooks),
		depinject.ProvideInModule(authz.ModuleName, ProvideAuthzRouter),
		depinject.BindInterface(messageRouter, "github.com/cosmos/cosmos-sdk/baseapp/*baseapp.MsgServiceRouter"),
		depinject.BindInterfaceInModule(govtypes.ModuleName, messageRouter, "structs/app/app.GovernanceRouter"),
		depinject.BindInterfaceInModule(authz.ModuleName, messageRouter, "structs/app/app.AuthzRouter"),
	)
}

// Empty v1 message lists are signaling proposals. Legacy signals carry a
// TextProposal inside MsgExecLegacyContent. Never admit a wrapper by URL alone.
func (r GovernanceRouter) checkProposalAction(ctx sdk.Context, msg sdk.Msg) error {
	switch m := msg.(type) {
	case *upgradetypes.MsgSoftwareUpgrade:
		if err := m.Plan.ValidateBasic(); err != nil {
			return err
		}
		// x/upgrade stops at the next pre-block if the running binary
		// already has the handler for a future plan, even on fresh chains.
		if r.upgrades.HasHandler(m.Plan.Name) {
			return govtypes.ErrInvalidProposalMsg.Wrap("upgrade handler already present in this release")
		}
		height := ctx.BlockHeight()
		if height < 0 || m.Plan.Height-height < MinimumUpgradeLeadBlocks {
			return govtypes.ErrInvalidProposalMsg.Wrapf("upgrade must be at least %d blocks ahead", MinimumUpgradeLeadBlocks)
		}
		return nil
	case *upgradetypes.MsgCancelUpgrade:
		return nil
	case *ibcclient.MsgRecoverClient:
		// ibc-go requires a stopped subject, an active substitute and matching
		// parameters when the proposal executes.
		return m.ValidateBasic()
	case *circuittypes.MsgTripCircuitBreaker:
		return checkPausable(m.MsgTypeUrls)
	case *circuittypes.MsgResetCircuitBreaker:
		return checkPausable(m.MsgTypeUrls)
	case *govv1.MsgExecLegacyContent:
		if m.Content != nil {
			if _, ok := m.Content.GetCachedValue().(*v1beta1.TextProposal); ok {
				return nil
			}
		}
	}
	return govtypes.ErrInvalidProposalMsg.Wrap("only signaling, software upgrades, IBC client recovery and IBC pause controls are permitted")
}

// GovernanceRouter also checks proposals already in the queue when a node
// upgrades. The SDK calls each handler in one cache and discards the entire
// proposal on error. Return a normal error for a denied action, never a nil
// handler that would panic during EndBlock.
type GovernanceRouter struct {
	router   *baseapp.MsgServiceRouter
	upgrades *upgradekeeper.Keeper
}

func ProvideGovernanceRouter(router *baseapp.MsgServiceRouter, upgrades *upgradekeeper.Keeper) GovernanceRouter {
	return GovernanceRouter{router: router, upgrades: upgrades}
}

func (r GovernanceRouter) Handler(msg sdk.Msg) baseapp.MsgServiceHandler {
	return r.HandlerByTypeURL(sdk.MsgTypeURL(msg))
}

func (r GovernanceRouter) HandlerByTypeURL(url string) baseapp.MsgServiceHandler {
	return func(ctx sdk.Context, msg sdk.Msg) (*sdk.Result, error) {
		if err := r.checkProposalAction(ctx, msg); err != nil {
			return nil, err
		}
		handler := r.router.HandlerByTypeURL(url)
		if handler == nil || sdk.MsgTypeURL(msg) != url {
			return nil, govtypes.ErrUnroutableProposalMsg
		}
		return handler(ctx, msg)
	}
}

// SDK submission only looks up handlers for modern messages. Check the
// stored proposal inside the submitting transaction, before any deposits.
// This also covers legacy, expedited and wrapped submissions.
type governanceHooks struct {
	govtypes.MultiGovHooks
	keeper *govkeeper.Keeper
	router GovernanceRouter
}

func ProvideGovernanceHooks(k *govkeeper.Keeper, router GovernanceRouter) govtypes.GovHooksWrapper {
	return govtypes.GovHooksWrapper{GovHooks: governanceHooks{keeper: k, router: router}}
}

func (h governanceHooks) AfterProposalSubmission(ctx context.Context, id uint64) error {
	p, err := h.keeper.Proposals.Get(ctx, id)
	if err != nil {
		return err
	}
	msgs, err := p.GetMsgs()
	if err != nil {
		return err
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	for _, msg := range msgs {
		if err := h.router.checkProposalAction(sdkCtx, msg); err != nil {
			return err
		}
	}
	return nil
}

// AuthzRouter prevents grants made before this release from exercising the
// governance account's authority outside a vote. Check the actual signer at
// dispatch, including nested MsgExec, without scanning or rewriting grants.
type AuthzRouter struct {
	router *baseapp.MsgServiceRouter
	cdc    codec.Codec
	gov    sdk.AccAddress
}

func ProvideAuthzRouter(router *baseapp.MsgServiceRouter, cdc codec.Codec) AuthzRouter {
	return AuthzRouter{router: router, cdc: cdc, gov: authtypes.NewModuleAddress(govtypes.ModuleName)}
}

func (r AuthzRouter) Handler(msg sdk.Msg) baseapp.MsgServiceHandler {
	return r.HandlerByTypeURL(sdk.MsgTypeURL(msg))
}

func (r AuthzRouter) HandlerByTypeURL(url string) baseapp.MsgServiceHandler {
	next := r.router.HandlerByTypeURL(url)
	if next == nil {
		return nil
	}
	return func(ctx sdk.Context, msg sdk.Msg) (*sdk.Result, error) {
		signers, _, err := r.cdc.GetMsgV1Signers(msg)
		if err != nil {
			return nil, err
		}
		if len(signers) != 1 || bytes.Equal(signers[0], r.gov) {
			return nil, sdkerrors.ErrUnauthorized.Wrap("governance authority cannot be delegated")
		}
		return next(ctx, msg)
	}
}
