package app_test

import (
	"context"
	"testing"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	cmttypes "github.com/cometbft/cometbft/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	commitment "github.com/cosmos/ibc-go/v10/modules/core/23-commitment/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app/ibcpolicy"
)

// reviewed reads the counterparty's own latest block, as a reviewer's node would.
func reviewed(local, remote *ibctesting.TestChain, subject string) ibcpolicy.ClientRecovery {
	header := remote.LatestCommittedHeader
	return ibcpolicy.ClientRecovery{
		LocalChainID: local.ChainID, Subject: subject, ChainID: remote.ChainID,
		MinTrustRemaining: 24 * time.Hour,
		Height:            header.GetHeight().(clienttypes.Height), Checkpoint: *header.ConsensusState(),
	}
}

const recoveryUpgradeName = "recovery-rehearsal"

func registerRecoveryHandler(t *testing.T, a ibcTestApp, recoveries ...ibcpolicy.ClientRecovery) {
	t.Helper()
	keepers := a.UpgradeKeepers()
	require.NotNil(t, keepers.IBCClientKeeper)
	a.UpgradeKeeper.SetUpgradeHandler(recoveryUpgradeName, func(ctx context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ibcpolicy.RecoverClients(sdk.UnwrapSDKContext(ctx), keepers.IBCClientKeeper, recoveries...)
		return vm, nil
	})
}

// upgradeWith runs recoveries through x/upgrade's PreBlocker using the keepers
// real handlers receive.
func upgradeWith(t *testing.T, chain *ibctesting.TestChain, recoveries ...ibcpolicy.ClientRecovery) {
	t.Helper()
	a := chain.App.(ibcTestApp)
	height := chain.GetContext().BlockHeight() + 1
	require.NoError(t, a.UpgradeKeeper.ScheduleUpgrade(chain.GetContext(), upgradetypes.Plan{Name: recoveryUpgradeName, Height: height}))
	chain.NextBlock()
	registerRecoveryHandler(t, a, recoveries...)
	chain.NextBlock()
	done, err := a.UpgradeKeeper.GetDoneHeight(chain.GetContext(), recoveryUpgradeName)
	require.NoError(t, err)
	require.Equal(t, height, done, "the upgrade must complete whatever the recovery decides")
}

// recoveryEvents returns applied and reason for each recovery, in order.
func recoveryEvents(ctx sdk.Context) (out [][2]string) {
	for _, event := range ctx.EventManager().Events() {
		if event.Type == "ibc_client_recovery" {
			applied, _ := event.GetAttribute("applied")
			reason, _ := event.GetAttribute("reason")
			out = append(out, [2]string{applied.Value, reason.Value})
		}
	}
	return out
}

func expiredPath(t *testing.T) (local, remote *ibctesting.TestChain, path *ibctesting.Path) {
	t.Helper()
	coord := ibcTestCoordinator(t)
	local, remote = coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path = ibctesting.NewTransferPath(local, remote)
	path.Setup()
	coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
	coord.CommitBlock(local, remote)
	coord.CommitNBlocks(remote, 3)
	return local, remote, path
}

// The rehearsal. A client expires with Alpha already abroad and a packet still in
// flight. A release reopens the same channel, refunds the packet, and the Alpha
// comes home over the path it left by.
func TestIBCClientRecoveryByUpgrade(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		runRecovery(t, ibcTestCoordinator(t), nil)
	})
	t.Run("leveldb_restart", func(t *testing.T) {
		coord, restart := diskRecoveryCoordinator(t)
		runRecovery(t, coord, restart)
	})
}

func runRecovery(t *testing.T, coord *ibctesting.Coordinator, restart restartChain) {
	t.Helper()
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	a, b := local.App.(ibcTestApp), remote.App.(ibcTestApp)
	from, to := local.SenderAccount.GetAddress(), remote.SenderAccount.GetAddress()
	coin := sdk.NewInt64Coin("ualpha", 7)
	fundRedelegationAccount(t, a.App, local.GetContext(), from, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 21)))
	local.NextBlock()
	supply := a.BankKeeper.GetSupply(local.GetContext(), "ualpha")
	escrow := tr.GetEscrowAddress(tr.PortID, path.EndpointA.ChannelID)
	send := func() channel.Packet {
		approveAlphaEndpoint(path.EndpointA)
		t.Helper()
		result, err := local.SendMsgs(tr.NewMsgTransfer(tr.PortID, path.EndpointA.ChannelID, coin, from.String(), to.String(), remote.GetTimeoutHeight(), 0, ""))
		require.NoError(t, err)
		packet, err := ibctesting.ParsePacketFromEvents(result.Events)
		require.NoError(t, err)
		return packet
	}
	// Every unit is either with the sender or in escrow, and both modules agree.
	reconcile := func(held, escrowed int64) {
		t.Helper()
		ctx := local.GetContext()
		require.Equal(t, held, a.BankKeeper.GetBalance(ctx, from, "ualpha").Amount.Int64())
		require.Equal(t, escrowed, a.BankKeeper.GetBalance(ctx, escrow, "ualpha").Amount.Int64())
		require.Equal(t, escrowed, a.TransferKeeper.GetTotalEscrowForDenom(ctx, "ualpha").Amount.Int64())
		require.Equal(t, supply, a.BankKeeper.GetSupply(ctx, "ualpha"))
	}
	require.NoError(t, path.RelayPacket(send()))
	inFlight := send()
	require.Equal(t, uint64(14), grossAlpha(a.App, local.GetContext()))
	reconcile(7, 14)

	coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
	coord.CommitBlock(local, remote)
	for remote.GetContext().BlockHeight() <= int64(inFlight.TimeoutHeight.RevisionHeight) {
		coord.CommitBlock(remote)
	}
	require.Error(t, path.EndpointA.UpdateClient(), "an expired client cannot be updated, so its refund is stuck")
	require.NoError(t, local.SenderAccount.SetSequence(a.AccountKeeper.GetAccount(local.GetContext(), from).GetSequence()))

	// The counterparty keeps moving between the review and the upgrade.
	review := reviewed(local, remote, path.EndpointA.ClientID)
	coord.CommitNBlocks(remote, 10)
	seq := a.IBCKeeper.ClientKeeper.GetNextClientSequence(local.GetContext())
	if restart != nil {
		a = restart(local)
		require.Equal(t, exported.Expired, a.IBCKeeper.ClientKeeper.GetClientStatus(local.GetContext(), review.Subject))
		reconcile(7, 14)
	}
	upgradeWith(t, local, review)
	if restart != nil {
		a = restart(local, review)
	}
	k := a.IBCKeeper.ClientKeeper
	substitute := clienttypes.FormatClientIdentifier(exported.Tendermint, seq)
	require.Equal(t, seq+1, k.GetNextClientSequence(local.GetContext()))
	require.Equal(t, review.Height, k.GetClientLatestHeight(local.GetContext(), substitute))
	for _, id := range []string{review.Subject, substitute} {
		state, found := k.GetClientConsensusState(local.GetContext(), id, review.Height)
		require.True(t, found)
		require.Equal(t, &review.Checkpoint, state)
	}
	require.Equal(t, exported.Active, k.GetClientStatus(local.GetContext(), path.EndpointA.ClientID))
	require.Equal(t, review.Height, k.GetClientLatestHeight(local.GetContext(), path.EndpointA.ClientID), "exactly the reviewed block")
	reconcile(7, 14)

	require.NoError(t, path.EndpointA.UpdateClient())
	require.NoError(t, path.EndpointA.TimeoutPacket(inFlight))
	reconcile(14, 7)
	require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(local.GetContext(), tr.PortID, path.EndpointA.ChannelID, inFlight.Sequence))
	require.NoError(t, path.EndpointA.TimeoutPacket(inFlight)) // A second timeout is a no-op.
	reconcile(14, 7)

	// The counterparty recovers its own client, here through the same checks.
	remoteReview := reviewed(remote, local, path.EndpointB.ClientID)
	upgradeWith(t, remote, remoteReview)
	if restart != nil {
		b = restart(remote, remoteReview)
	}
	require.NoError(t, path.EndpointB.UpdateClient())
	require.NoError(t, path.RelayPacket(send()))
	reconcile(7, 14)
	voucher := sdk.NewInt64Coin(tr.NewDenom("ualpha", tr.NewHop(tr.PortID, path.EndpointB.ChannelID)).IBCDenom(), 14)
	require.Equal(t, voucher, b.BankKeeper.GetBalance(remote.GetContext(), to, voucher.Denom), "before and after are one voucher")
	result, err := remote.SendMsgs(tr.NewMsgTransfer(tr.PortID, path.EndpointB.ChannelID, voucher, to.String(), from.String(), local.GetTimeoutHeight(), 0, ""))
	require.NoError(t, err)
	home, err := ibctesting.ParsePacketFromEvents(result.Events)
	require.NoError(t, err)
	require.NoError(t, path.RelayPacket(home))
	if restart != nil {
		a = restart(local, review)
		b = restart(remote, remoteReview)
	}
	k = a.IBCKeeper.ClientKeeper
	require.Equal(t, seq+1, k.GetNextClientSequence(local.GetContext()))
	require.Equal(t, review.Height, k.GetClientLatestHeight(local.GetContext(), substitute))
	require.True(t, k.GetClientLatestHeight(local.GetContext(), review.Subject).GT(review.Height))
	require.Empty(t, a.IBCKeeper.ChannelKeeper.GetPacketCommitment(local.GetContext(), tr.PortID, path.EndpointA.ChannelID, inFlight.Sequence))
	reconcile(21, 0)
	// The coordinator advanced by an entire trusting period. The first
	// two exports aged out before the post-recovery send.
	require.Equal(t, uint64(7), grossAlpha(a.App, local.GetContext()))
	require.Zero(t, grossAlpha(b.App, remote.GetContext()))
	require.True(t, b.BankKeeper.GetSupply(remote.GetContext(), voucher.Denom).IsZero())
}

// Why a recovery may not take a substitute from outside. A stranger's client can
// hold the genuine reviewed block and a forged newer one, and ibc-go would install
// the forgery. RecoverClients never looks at it.
func TestIBCClientRecoveryIgnoresForgedClient(t *testing.T) {
	local, remote, path := expiredPath(t)
	a := local.App.(ibcTestApp)
	k, cdc := a.IBCKeeper.ClientKeeper, a.AppCodec()
	ctx := local.GetContext()
	genuine := remote.LatestCommittedHeader
	review := reviewed(local, remote, path.EndpointA.ClientID)

	// The stranger's own key holds 60% of a made-up starting set. The genuine
	// validators' public keys fill the rest, enough to accept a genuine block.
	stranger := cmttypes.NewMockPV()
	pub, err := stranger.GetPubKey()
	require.NoError(t, err)
	validators := []*cmttypes.Validator{cmttypes.NewValidator(pub, 6)}
	for _, v := range remote.Vals.Validators {
		validators = append(validators, cmttypes.NewValidator(v.PubKey, 1))
	}
	mixed, alone := cmttypes.NewValidatorSet(validators), cmttypes.NewValidatorSet(validators[:1])
	start := clienttypes.NewHeight(review.Height.RevisionNumber, review.Height.RevisionHeight-2)
	state, _ := k.GetClientState(ctx, path.EndpointA.ClientID)
	forgedState := *state.(*ibctm.ClientState)
	forgedState.LatestHeight = start
	id, err := k.CreateClient(ctx, exported.Tendermint, cdc.MustMarshal(&forgedState), cdc.MustMarshal(
		ibctm.NewConsensusState(genuine.GetTime().Add(-time.Minute), commitment.NewMerkleRoot(make([]byte, 32)), mixed.Hash())))
	require.NoError(t, err)
	accepted := *genuine
	accepted.TrustedHeight = start
	accepted.TrustedValidators, err = mixed.ToProto()
	require.NoError(t, err)
	accepted.TrustedValidators.TotalVotingPower = mixed.TotalVotingPower()
	require.NoError(t, k.UpdateClient(ctx, id, &accepted))
	remote.ProposedHeader.AppHash = []byte("a forged application state root..")[:32]
	forged := remote.CreateTMClientHeader(remote.ChainID, int64(review.Height.RevisionHeight)+50, start, genuine.GetTime().Add(time.Second), alone, alone, mixed, map[string]cmttypes.PrivValidator{pub.Address().String(): stranger})
	require.NoError(t, k.UpdateClient(ctx, id, forged))

	// The premise: it holds the reviewed block, and ibc-go alone is fooled.
	held, _ := k.GetClientConsensusState(ctx, id, review.Height)
	require.Equal(t, genuine.ConsensusState().Root, held.(*ibctm.ConsensusState).Root)
	branch, _ := ctx.CacheContext()
	require.NoError(t, k.RecoverClient(branch, path.EndpointA.ClientID, id))
	installed, _ := k.GetLatestClientConsensusState(branch, path.EndpointA.ClientID)
	require.Equal(t, forged.Header.AppHash, installed.(*ibctm.ConsensusState).Root.Hash)

	ctx = ctx.WithEventManager(sdk.NewEventManager())
	ibcpolicy.RecoverClients(ctx, k, review)
	require.Equal(t, [][2]string{{"true", ""}}, recoveryEvents(ctx))
	installed, _ = k.GetLatestClientConsensusState(ctx, path.EndpointA.ClientID)
	require.Equal(t, review.Checkpoint.Root, installed.(*ibctm.ConsensusState).Root)
	require.Equal(t, review.Height, k.GetClientLatestHeight(ctx, path.EndpointA.ClientID))
}

// Anything that differs from the review leaves every client as it was, and the
// chain running.
func TestIBCClientRecoveryRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*ibctesting.Path, *ibcpolicy.ClientRecovery)
	}{
		{"matching", "", nil},
		{"frozen", "not_expired", func(path *ibctesting.Path, _ *ibcpolicy.ClientRecovery) { path.EndpointA.FreezeClient() }},
		{"unknown client", "unknown_client", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Subject = "07-tendermint-99" }},
		{"malformed client", "unknown_client", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Subject = "!" }},
		{"missing subject", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Subject = "" }},
		{"missing local chain", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.LocalChainID = "" }},
		{"wrong local chain", "wrong_local_chain", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.LocalChainID = "elsewhere-1" }},
		{"missing remote chain", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.ChainID = "" }},
		{"other chain", "wrong_chain", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.ChainID = "elsewhere-1" }},
		{"other revision", "checkpoint_refused", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Height.RevisionNumber++ }},
		{"behind the client", "recovery_refused", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Height.RevisionHeight = 2 }},
		{"future block", "checkpoint_in_future", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Checkpoint.Timestamp = r.Checkpoint.Timestamp.Add(ibctesting.TrustingPeriod)
		}},
		{"bad validator hash", "checkpoint_refused", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Checkpoint.NextValidatorsHash = []byte{1}
		}},
		{"no validators", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.NextValidatorsHash = nil }},
		{"one byte root", "invalid_app_hash", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Root.Hash = []byte{1} }},
		{"short root", "invalid_app_hash", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Root.Hash = make([]byte, 31) }},
		{"long root", "invalid_app_hash", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Root.Hash = make([]byte, 33) }},
		{"hex root", "invalid_app_hash", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Root.Hash = make([]byte, 64) }},
		{"missing margin", "invalid_trust_margin", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.MinTrustRemaining = 0 }},
		{"negative margin", "invalid_trust_margin", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.MinTrustRemaining = -time.Second }},
		{"full period", "invalid_trust_margin", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.MinTrustRemaining = ibctesting.TrustingPeriod }},
		{"excessive margin", "invalid_trust_margin", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.MinTrustRemaining = ibctesting.TrustingPeriod + time.Second
		}},
		{"too little time", "insufficient_trust_remaining", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Checkpoint.Timestamp = r.Checkpoint.Timestamp.Add(-ibctesting.TrustingPeriod + time.Hour)
		}},
		{"no root", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Root.Hash = nil }},
		{"no time", "incomplete_review", func(_ *ibctesting.Path, r *ibcpolicy.ClientRecovery) { r.Checkpoint.Timestamp = time.Time{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, remote, path := expiredPath(t)
			good := reviewed(local, remote, path.EndpointA.ClientID)
			review := good
			if tc.change != nil {
				tc.change(path, &review)
			}
			k := local.App.(ibcTestApp).IBCKeeper.ClientKeeper
			ctx, _ := local.GetContext().CacheContext()
			ctx = ctx.WithEventManager(sdk.NewEventManager())
			before := k.GetAllGenesisClients(ctx)
			states := k.GetAllConsensusStates(ctx)
			seq := k.GetNextClientSequence(ctx)
			ibcpolicy.RecoverClients(ctx, k, review)
			events := ctx.EventManager().Events()
			event := events[len(events)-1]
			require.Equal(t, "ibc_client_recovery", event.Type)
			localID, _ := event.GetAttribute("local_chain_id")
			remoteID, _ := event.GetAttribute("chain_id")
			substitute, _ := event.GetAttribute("substitute")
			require.Equal(t, review.LocalChainID, localID.Value)
			require.Equal(t, review.ChainID, remoteID.Value)
			if tc.reason == "" {
				require.Equal(t, clienttypes.FormatClientIdentifier(exported.Tendermint, seq), substitute.Value)
				require.Equal(t, seq+1, k.GetNextClientSequence(ctx))
				require.Equal(t, [][2]string{{"true", ""}}, recoveryEvents(ctx))
			} else {
				require.Equal(t, [][2]string{{"false", tc.reason}}, recoveryEvents(ctx))
				require.Empty(t, substitute.Value)
				require.Equal(t, before, k.GetAllGenesisClients(ctx), "no temporary client may remain")
				require.Equal(t, states, k.GetAllConsensusStates(ctx))
				require.Equal(t, seq, k.GetNextClientSequence(ctx))
			}

			// Through a real upgrade, a refusal does not stop the next recovery.
			upgradeWith(t, local, review, good)
			want, next := exported.Active, seq+1
			if tc.name == "frozen" {
				want, next = exported.Frozen, seq
			}
			require.Equal(t, next, k.GetNextClientSequence(local.GetContext()))
			require.Equal(t, want, k.GetClientStatus(local.GetContext(), path.EndpointA.ClientID))
		})
	}
	t.Run("missing keeper", func(t *testing.T) {
		_, ctx := setupJailGateApp(t)
		ctx = ctx.WithEventManager(sdk.NewEventManager())
		ibcpolicy.RecoverClients(ctx, nil, ibcpolicy.ClientRecovery{})
		require.Equal(t, [][2]string{{"false", "missing_keeper"}}, recoveryEvents(ctx))
	})
}

// Accept exactly the reserved time, then refuse until and after expiry.
func TestIBCClientRecoveryDeadline(t *testing.T) {
	local, remote, path := expiredPath(t)
	k := local.App.(ibcTestApp).IBCKeeper.ClientKeeper
	review := reviewed(local, remote, path.EndpointA.ClientID)
	deadline := review.Checkpoint.Timestamp.Add(ibctesting.TrustingPeriod)
	cutoff := deadline.Add(-review.MinTrustRemaining)
	for _, tc := range []struct {
		at     time.Time
		result [2]string
	}{
		{cutoff.Add(-time.Nanosecond), [2]string{"true", ""}},
		{cutoff, [2]string{"true", ""}},
		{cutoff.Add(time.Nanosecond), [2]string{"false", "insufficient_trust_remaining"}},
		{deadline.Add(-time.Nanosecond), [2]string{"false", "insufficient_trust_remaining"}},
		{deadline, [2]string{"false", "checkpoint_expired"}},
		{deadline.Add(24 * time.Hour), [2]string{"false", "checkpoint_expired"}},
	} {
		ctx, _ := local.GetContext().CacheContext()
		ctx = ctx.WithEventManager(sdk.NewEventManager()).WithBlockTime(tc.at)
		ibcpolicy.RecoverClients(ctx, k, review)
		require.Equal(t, [][2]string{tc.result}, recoveryEvents(ctx), tc.at)
	}
	// The cutoff comes from the individual review, even within one upgrade.
	stricter := review
	stricter.MinTrustRemaining += time.Nanosecond
	cached, _ := local.GetContext().CacheContext()
	cached = cached.WithEventManager(sdk.NewEventManager()).WithBlockTime(cutoff)
	ibcpolicy.RecoverClients(cached, k, stricter, review)
	require.Equal(t, [][2]string{{"false", "insufficient_trust_remaining"}, {"true", ""}}, recoveryEvents(cached))

	// A working client is never replaced, even by a genuine newer block.
	ctx := local.GetContext().WithEventManager(sdk.NewEventManager())
	ibcpolicy.RecoverClients(ctx, k, review, review)
	require.Equal(t, [][2]string{{"true", ""}, {"false", "not_expired"}}, recoveryEvents(ctx))
}
