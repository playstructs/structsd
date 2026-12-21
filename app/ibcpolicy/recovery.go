package ibcpolicy

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	clientkeeper "github.com/cosmos/ibc-go/v10/modules/core/02-client/keeper"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
)

// ClientRecovery is one reviewed recovery, written into a release. It names the
// expired client and the counterparty block it should trust next. Reviewers read
// that block from their own nodes of the counterparty.
//
// It deliberately names no substitute client. Whoever creates a client chooses
// the validators it starts from, so one that holds the reviewed block can still
// hold a forged later one: start it from a set mixing real validators with your
// own key, let it accept the real block, then sign another yourself. ibc-go would
// copy that forgery, because it installs a substitute's latest state. Proof that a
// client holds a block is not proof of which chain it follows.
type ClientRecovery struct {
	LocalChainID string
	Subject      string
	ChainID      string // Counterparty chain ID.
	Height       clienttypes.Height
	Checkpoint   ibctm.ConsensusState
	// The release must reserve time for the relayer's first update.
	MinTrustRemaining time.Duration
}

// refusal carries a stable code for operators beside the detail.
type refusal struct{ code, detail string }

func (r refusal) Error() string { return r.code + ": " + r.detail }

func refuse(code, format string, args ...any) error {
	return refusal{code, fmt.Sprintf(format, args...)}
}

// RecoverClients applies reviewed recoveries from an upgrade handler. Each builds
// its substitute from the checkpoint and uses it in the same cached step.
// On success both clients persist. The channel keeps using the subject.
//
// It never fails the upgrade. The checkpoint can expire before a delayed upgrade
// runs, and an error would halt the chain over a client that can stay stopped. A
// refused recovery changes nothing. Both outcomes emit ibc_client_recovery.
func RecoverClients(ctx sdk.Context, k *clientkeeper.Keeper, recoveries ...ClientRecovery) {
	for _, r := range recoveries {
		cached, commit := ctx.CacheContext()
		substitute, err := r.apply(cached, k)
		code, detail := "", ""
		if err == nil {
			commit()
			ctx.Logger().Info("IBC client recovered", "subject", r.Subject, "height", r.Height)
		} else {
			code, detail, substitute = "refused", err.Error(), ""
			if known, ok := err.(refusal); ok {
				code, detail = known.code, known.detail
			}
			ctx.Logger().Error("IBC client not recovered", "subject", r.Subject, "reason", code, "detail", detail)
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent("ibc_client_recovery",
			sdk.NewAttribute("local_chain_id", r.LocalChainID),
			sdk.NewAttribute("chain_id", r.ChainID),
			sdk.NewAttribute("subject", r.Subject),
			sdk.NewAttribute("substitute", substitute),
			sdk.NewAttribute("height", r.Height.String()),
			sdk.NewAttribute("applied", fmt.Sprint(err == nil)),
			sdk.NewAttribute("reason", code),
			sdk.NewAttribute("detail", detail),
		))
	}
}

func (r ClientRecovery) apply(ctx sdk.Context, k *clientkeeper.Keeper) (string, error) {
	if k == nil {
		return "", refuse("missing_keeper", "no IBC client keeper")
	}
	c := r.Checkpoint
	if r.LocalChainID == "" || r.Subject == "" || r.ChainID == "" || r.Height.IsZero() || len(c.Root.Hash) == 0 || len(c.NextValidatorsHash) == 0 || c.Timestamp.IsZero() {
		return "", refuse("incomplete_review", "every checkpoint field is required")
	}
	if r.LocalChainID != ctx.ChainID() {
		return "", refuse("wrong_local_chain", "review targets %s, running on %s", r.LocalChainID, ctx.ChainID())
	}
	// ibc-go accepts any nonempty app hash. Supported counterparties use 32 bytes.
	if len(c.Root.Hash) != sha256.Size {
		return "", refuse("invalid_app_hash", "expected %d bytes, got %d", sha256.Size, len(c.Root.Hash))
	}
	state, _ := k.GetClientState(ctx, r.Subject)
	subject, ok := state.(*ibctm.ClientState)
	if !ok {
		return "", refuse("unknown_client", "%s is not a Tendermint client", r.Subject)
	}
	if subject.ChainId != r.ChainID {
		return "", refuse("wrong_chain", "%s follows %s, not %s", r.Subject, subject.ChainId, r.ChainID)
	}
	// Frozen takes precedence over expired. Its chain signed conflicting blocks,
	// and recovery would leave the disputed states stored and usable for proofs.
	if status := k.GetClientStatus(ctx, r.Subject); status != exported.Expired {
		return "", refuse("not_expired", "%s is %s", r.Subject, status)
	}
	if c.Timestamp.After(ctx.BlockTime()) {
		return "", refuse("checkpoint_in_future", "%s is after %s", c.Timestamp, ctx.BlockTime())
	}
	if subject.IsExpired(c.Timestamp, ctx.BlockTime()) {
		return "", refuse("checkpoint_expired", "%s is outside the %s trusting period", c.Timestamp, subject.TrustingPeriod)
	}
	if r.MinTrustRemaining <= 0 || r.MinTrustRemaining >= subject.TrustingPeriod {
		return "", refuse("invalid_trust_margin", "margin must be positive and less than %s", subject.TrustingPeriod)
	}
	if remaining := c.Timestamp.Add(subject.TrustingPeriod).Sub(ctx.BlockTime()); remaining < r.MinTrustRemaining {
		return "", refuse("insufficient_trust_remaining", "%s remains, require at least %s", remaining, r.MinTrustRemaining)
	}

	// Every other parameter comes from the client the channel already trusted.
	next := *subject
	next.LatestHeight = r.Height
	substitute, err := k.CreateClient(ctx, exported.Tendermint, k.Codec().MustMarshal(&next), k.Codec().MustMarshal(&c))
	if err != nil {
		return "", refuse("checkpoint_refused", "%s", err)
	}
	if err := k.RecoverClient(ctx, r.Subject, substitute); err != nil {
		return "", refuse("recovery_refused", "%s", err)
	}

	// Commit only if the channel's client is exactly what was approved.
	state, _ = k.GetClientState(ctx, r.Subject)
	installed, ok := state.(*ibctm.ClientState)
	consensus, _ := k.GetClientConsensusState(ctx, r.Subject, r.Height)
	header, held := consensus.(*ibctm.ConsensusState)
	if !ok || !held || !installed.LatestHeight.EQ(r.Height) || installed.ChainId != r.ChainID || installed.TrustingPeriod != subject.TrustingPeriod ||
		!header.Timestamp.Equal(c.Timestamp) || !bytes.Equal(header.Root.Hash, c.Root.Hash) || !bytes.Equal(header.NextValidatorsHash, c.NextValidatorsHash) ||
		k.GetClientStatus(ctx, r.Subject) != exported.Active {
		return "", refuse("unexpected_result", "%s does not hold exactly the checkpoint", r.Subject)
	}
	return substitute, nil
}
