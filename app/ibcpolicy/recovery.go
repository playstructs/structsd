package ibcpolicy

import (
	"bytes"
	"fmt"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	clientkeeper "github.com/cosmos/ibc-go/v10/modules/core/02-client/keeper"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
)

// ClientRecovery is one reviewed substitution, written into a release. Governance
// cannot do this: ibc-go lets a substitute follow a different chain from the
// client it replaces, and whatever chain an existing channel trusts can release
// that channel's escrow.
//
// A chain ID is only a name, which anybody can reuse. Reviewed is what identifies
// the chain. It is a block header the reviewers read from their own node of the
// counterparty. A light client accepts a later header only when the validators it
// already trusts signed it, so a substitute holding that header follows that chain.
type ClientRecovery struct {
	Subject    string // The stopped client the channel uses
	Substitute string // The new client for the same chain
	ChainID    string

	ReviewedHeight clienttypes.Height
	Reviewed       ibctm.ConsensusState
	TrustingPeriod time.Duration // The channel keeps the substitute's

	// A frozen client means its chain signed conflicting blocks. Set this only
	// after establishing which fork is canonical.
	AllowFrozen bool
}

// RecoverClients applies reviewed recoveries from an upgrade handler. It never
// fails the upgrade. Strangers can update, freeze or abandon a substitute after
// the release is built, so an error here would hand them a way to halt the chain.
// A recovery that no longer matches its review changes nothing and emits
// ibc_client_recovery with applied=false. The client stays stopped.
func RecoverClients(ctx sdk.Context, k *clientkeeper.Keeper, recoveries ...ClientRecovery) {
	for _, r := range recoveries {
		cached, commit := ctx.CacheContext()
		err := r.apply(cached, k)
		reason := ""
		if err == nil {
			commit()
			ctx.Logger().Info("IBC client recovered", "subject", r.Subject, "substitute", r.Substitute)
		} else {
			reason = err.Error()
			ctx.Logger().Error("IBC client not recovered", "subject", r.Subject, "substitute", r.Substitute, "error", err)
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent("ibc_client_recovery",
			sdk.NewAttribute("subject", r.Subject),
			sdk.NewAttribute("substitute", r.Substitute),
			sdk.NewAttribute("applied", fmt.Sprint(err == nil)),
			sdk.NewAttribute("reason", reason),
		))
	}
}

func (r ClientRecovery) apply(ctx sdk.Context, k *clientkeeper.Keeper) error {
	if k == nil {
		return fmt.Errorf("missing IBC client keeper")
	}
	if r.ChainID == "" || r.ReviewedHeight.IsZero() || len(r.Reviewed.Root.Hash) == 0 || len(r.Reviewed.NextValidatorsHash) == 0 || r.Reviewed.Timestamp.IsZero() {
		return fmt.Errorf("incomplete review")
	}
	for _, id := range []string{r.Subject, r.Substitute} {
		state, found := k.GetClientState(ctx, id)
		client, ok := state.(*ibctm.ClientState)
		if !found || !ok {
			return fmt.Errorf("%s is not a Tendermint client", id)
		}
		if client.ChainId != r.ChainID {
			return fmt.Errorf("%s follows %s, not %s", id, client.ChainId, r.ChainID)
		}
		if id == r.Substitute && client.TrustingPeriod != r.TrustingPeriod {
			return fmt.Errorf("%s has trusting period %s, not the reviewed %s", id, client.TrustingPeriod, r.TrustingPeriod)
		}
	}
	status := k.GetClientStatus(ctx, r.Subject)
	if status != exported.Expired && !(status == exported.Frozen && r.AllowFrozen) {
		return fmt.Errorf("%s is %s", r.Subject, status)
	}
	state, _ := k.GetClientConsensusState(ctx, r.Substitute, r.ReviewedHeight)
	header, ok := state.(*ibctm.ConsensusState)
	if !ok {
		return fmt.Errorf("%s does not hold the reviewed header %s", r.Substitute, r.ReviewedHeight)
	}
	if !header.Timestamp.Equal(r.Reviewed.Timestamp) || !bytes.Equal(header.Root.Hash, r.Reviewed.Root.Hash) ||
		!bytes.Equal(header.NextValidatorsHash, r.Reviewed.NextValidatorsHash) {
		return fmt.Errorf("%s holds a different header at %s", r.Substitute, r.ReviewedHeight)
	}
	// ibc-go checks the remaining parameters, that the substitute is active and
	// that it is ahead of the subject.
	return k.RecoverClient(ctx, r.Subject, r.Substitute)
}
