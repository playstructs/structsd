package app_test

import (
	"encoding/json"
	"testing"
	"time"

	"cosmossdk.io/log"
	circuittypes "cosmossdk.io/x/circuit/types"
	upgradetypes "cosmossdk.io/x/upgrade/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	sim "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	v1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app"
	"structs/x/structs/types"
)

// voteThrough submits actions, votes with the first validator and tallies.
func voteThrough(t *testing.T, a *app.App, ctx sdk.Context, actions ...sdk.Msg) v1.Proposal {
	t.Helper()
	k := a.GovKeeper
	params, err := k.Params.Get(ctx)
	require.NoError(t, err)
	proposer := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	fundRedelegationAccount(t, a, ctx, proposer, sdk.Coins(params.ExpeditedMinDeposit))
	id, err := k.ProposalID.Peek(ctx)
	require.NoError(t, err)
	submit, err := v1.NewMsgSubmitProposal(actions, sdk.Coins(params.ExpeditedMinDeposit), proposer.String(), "", "Title", "Summary", true)
	require.NoError(t, err)
	_, err = a.MsgServiceRouter().Handler(submit)(ctx, submit)
	require.NoError(t, err)
	validators, err := a.StakingKeeper.GetAllValidators(ctx)
	require.NoError(t, err)
	op, err := sdk.ValAddressFromBech32(validators[0].OperatorAddress)
	require.NoError(t, err)
	vote := v1.NewMsgVote(sdk.AccAddress(op), id, v1.OptionYes, "")
	_, err = a.MsgServiceRouter().Handler(vote)(ctx, vote)
	require.NoError(t, err)
	p, err := k.Proposals.Get(ctx, id)
	require.NoError(t, err)
	require.NoError(t, gov.EndBlocker(ctx.WithBlockTime(p.VotingEndTime.Add(time.Second)), k))
	p, err = k.Proposals.Get(ctx, id)
	require.NoError(t, err)
	return p
}

// Only a vote can stop IBC transfers, and only a vote can resume them.
func TestIBCPauseByVote(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	localTransferChannel(a, ctx)
	authority := a.GovKeeper.GetAuthority()
	send, receive := sdk.MsgTypeURL(&tr.MsgTransfer{}), sdk.MsgTypeURL(&channel.MsgRecvPacket{})
	both := []string{send, receive}
	addr := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	player := appendAppPlayer(t, a.StructsKeeper, ctx, addr)
	vault, err := types.VaultAddress(player.Id)
	require.NoError(t, err)
	coin := sdk.NewInt64Coin("ualpha", 7)
	fundRedelegationAccount(t, a, ctx, addr, sdk.NewCoins(coin))
	fundRedelegationAccount(t, a, ctx, vault, sdk.NewCoins(coin))
	direct := &tr.MsgTransfer{SourcePort: tr.PortID, SourceChannel: "channel-0", Sender: addr.String(), Receiver: "remote", Token: coin, TimeoutTimestamp: 1 << 63}
	viaVault := &types.MsgVaultIBCTransfer{Creator: addr.String(), OwnerId: player.Id, SourceChannel: "channel-0", Receiver: "remote", Amount: coin, TimeoutTimestamp: 1 << 63}
	nested := authz.NewMsgExec(addr, []sdk.Msg{direct})
	transfers := map[string]sdk.Msg{"address": direct, "vault": viaVault, "authz": &nested}
	attempt := func(msg sdk.Msg) error {
		branch, _ := ctx.CacheContext()
		_, err := a.MsgServiceRouter().Handler(msg)(branch, msg)
		return err
	}
	for name, msg := range transfers {
		require.NoError(t, attempt(msg), name)
	}

	pause := func(authority string) sdk.Msg {
		return &circuittypes.MsgTripCircuitBreaker{Authority: authority, MsgTypeUrls: both}
	}
	resume := func(authority string) sdk.Msg {
		return &circuittypes.MsgResetCircuitBreaker{Authority: authority, MsgTypeUrls: both}
	}
	require.ErrorContains(t, attempt(pause(addr.String())), "does not have permission")
	p := voteThrough(t, a, ctx, pause(authority))
	require.Equal(t, v1.StatusPassed, p.Status, p.FailedReason)
	for name, msg := range transfers {
		require.Error(t, attempt(msg), name)
	}
	allowed, err := a.CircuitBreakerKeeper.IsAllowed(ctx, receive)
	require.NoError(t, err)
	require.False(t, allowed)
	require.NoError(t, attempt(&banktypes.MsgSend{FromAddress: addr.String(), ToAddress: vault.String(), Amount: sdk.NewCoins(sdk.NewInt64Coin("ualpha", 1))}), "a pause leaves domestic transfers alone")

	require.ErrorContains(t, attempt(resume(addr.String())), "does not have permission")
	p = voteThrough(t, a, ctx, resume(authority))
	require.Equal(t, v1.StatusPassed, p.Status, p.FailedReason)
	for name, msg := range transfers {
		require.NoError(t, attempt(msg), name)
	}
}

// A vote may use the IBC pause and nothing broader, and may not delegate it.
func TestIBCGovernanceScope(t *testing.T) {
	a, ctx := setupJailGateApp(t)
	k := a.GovKeeper
	authority := k.GetAuthority()
	send := sdk.MsgTypeURL(&tr.MsgTransfer{})
	ack := sdk.MsgTypeURL(&channel.MsgAcknowledgement{})
	appoint := func(l circuittypes.Permissions_Level, urls ...string) sdk.Msg {
		return &circuittypes.MsgAuthorizeCircuitBreaker{Granter: authority, Grantee: authority, Permissions: &circuittypes.Permissions{Level: l, LimitTypeUrls: urls}}
	}
	clientUpgrade, err := clienttypes.NewMsgIBCSoftwareUpgrade(authority, upgradetypes.Plan{Name: "v0.25.0", Height: 1000000}, &ibctm.ClientState{})
	require.NoError(t, err)
	params, err := k.Params.Get(ctx)
	require.NoError(t, err)
	proposer := sdk.AccAddress(secp256k1.GenPrivKey().PubKey().Address())
	deposit := sdk.Coins(params.ExpeditedMinDeposit)
	fundRedelegationAccount(t, a, ctx, proposer, deposit)
	for _, tc := range []struct {
		name   string
		msg    sdk.Msg
		reason string
	}{
		{"appoint super admin", appoint(circuittypes.Permissions_LEVEL_SUPER_ADMIN), "only signaling"},
		{"appoint for all messages", appoint(circuittypes.Permissions_LEVEL_ALL_MSGS), "only signaling"},
		{"appoint for transfers", appoint(circuittypes.Permissions_LEVEL_SOME_MSGS, send), "only signaling"},
		{"one message too many", &circuittypes.MsgTripCircuitBreaker{Authority: authority, MsgTypeUrls: []string{send, ack}}, "cannot be paused"},
		{"empty pause", &circuittypes.MsgTripCircuitBreaker{Authority: authority}, "name the IBC messages"},
		{"pause refunds", &circuittypes.MsgTripCircuitBreaker{Authority: authority, MsgTypeUrls: []string{ack}}, "cannot be paused"},
		{"pause voting", &circuittypes.MsgTripCircuitBreaker{Authority: authority, MsgTypeUrls: []string{"/cosmos.gov.v1.MsgVote"}}, "cannot be paused"},
		{"empty reset", &circuittypes.MsgResetCircuitBreaker{Authority: authority}, "name the IBC messages"},
		{"same client", &clienttypes.MsgRecoverClient{Signer: authority, SubjectClientId: "07-tendermint-0", SubstituteClientId: "07-tendermint-0"}, "must be different"},
		{"client upgrade", clientUpgrade, "only signaling"},
		{"client parameters", &clienttypes.MsgUpdateParams{Signer: authority}, "only signaling"},
		{"transfer parameters", &tr.MsgUpdateParams{Signer: authority}, "only signaling"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			submit, err := v1.NewMsgSubmitProposal([]sdk.Msg{tc.msg}, deposit, proposer.String(), "", "Title", "Summary", true)
			require.NoError(t, err)
			branch, _ := ctx.CacheContext()
			_, err = a.MsgServiceRouter().Handler(submit)(branch, submit)
			require.ErrorContains(t, err, tc.reason)
			// Queued before the policy existed, it must also fail at execution.
			_, err = k.Router().Handler(tc.msg)(branch, tc.msg)
			require.ErrorContains(t, err, tc.reason)
		})
	}
	p := voteThrough(t, a, ctx, &clienttypes.MsgRecoverClient{Signer: authority, SubjectClientId: "07-tendermint-0", SubstituteClientId: "07-tendermint-1"})
	require.Equal(t, v1.StatusFailed, p.Status, "admitted, but there is no such client to recover")
	require.Contains(t, p.FailedReason, "client recovery failed")
}

// An expired client freezes a channel. Recovering it by proposal must bring the
// same channel, and the vouchers issued over it, back into use.
func TestIBCRecoverExpiredClient(t *testing.T) {
	coord := ibctesting.NewCustomAppCoordinator(t, 2, func() (ibctesting.TestingApp, map[string]json.RawMessage) {
		a, err := app.New(log.NewNopLogger(), dbm.NewMemDB(), nil, true, sim.AppOptionsMap{flags.FlagHome: t.TempDir()})
		require.NoError(t, err)
		return ibcTestApp{a}, a.DefaultGenesis()
	})
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	coin := sdk.NewInt64Coin("ualpha", 7)
	from, to := local.SenderAccount.GetAddress(), remote.SenderAccount.GetAddress()
	fundRedelegationAccount(t, local.App.(ibcTestApp).App, local.GetContext(), from, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 21)))
	local.NextBlock()
	send := func() (channel.Packet, error) {
		result, err := local.SendMsgs(tr.NewMsgTransfer(tr.PortID, path.EndpointA.ChannelID, coin, from.String(), to.String(), remote.GetTimeoutHeight(), 0, ""))
		if err != nil {
			return channel.Packet{}, err
		}
		return ibctesting.ParsePacketFromEvents(result.Events)
	}
	transfer := func() {
		t.Helper()
		packet, err := send()
		require.NoError(t, err)
		require.NoError(t, path.RelayPacket(packet))
	}
	transfer()

	coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
	coord.CommitBlock(local, remote)
	replacement := ibctesting.NewTransferPath(local, remote)
	replacement.SetupClients()
	for _, side := range []struct{ old, fresh *ibctesting.Endpoint }{{path.EndpointA, replacement.EndpointA}, {path.EndpointB, replacement.EndpointB}} {
		a := side.old.Chain.App.(ibcTestApp)
		ctx := side.old.Chain.GetContext()
		require.Equal(t, exported.Expired, a.IBCKeeper.ClientKeeper.GetClientStatus(ctx, side.old.ClientID))
		recover := &clienttypes.MsgRecoverClient{Signer: a.GovKeeper.GetAuthority(), SubjectClientId: side.old.ClientID, SubstituteClientId: side.fresh.ClientID}
		_, err := a.GovKeeper.Router().Handler(recover)(ctx, recover)
		require.NoError(t, err)
		require.Equal(t, exported.Active, a.IBCKeeper.ClientKeeper.GetClientStatus(ctx, side.old.ClientID))
		// An active client may not be swapped out from under its channels.
		recover.SubjectClientId, recover.SubstituteClientId = recover.SubstituteClientId, recover.SubjectClientId
		_, err = a.GovKeeper.Router().Handler(recover)(ctx, recover)
		require.ErrorContains(t, err, "cannot recover subject client")
	}
	coord.CommitBlock(local, remote)
	require.NoError(t, path.EndpointA.UpdateClient())
	require.NoError(t, path.EndpointB.UpdateClient())
	transfer()
	voucher := tr.NewDenom("ualpha", tr.NewHop(tr.PortID, path.EndpointB.ChannelID)).IBCDenom()
	b := remote.App.(ibcTestApp)
	require.Equal(t, int64(14), b.BankKeeper.GetBalance(remote.GetContext(), to, voucher).Amount.Int64(), "both transfers arrive as the same voucher")

	// Pause both directions on both chains with a packet in flight. Signed
	// transactions are refused, and the timeout still refunds the sender.
	a := local.App.(ibcTestApp)
	packet, err := send()
	require.NoError(t, err)
	require.True(t, a.BankKeeper.GetBalance(local.GetContext(), from, "ualpha").IsZero())
	for _, chain := range []*ibctesting.TestChain{local, remote} {
		for _, msg := range []sdk.Msg{&tr.MsgTransfer{}, &channel.MsgRecvPacket{}} {
			require.NoError(t, chain.App.(ibcTestApp).CircuitBreakerKeeper.DisableList.Set(chain.GetContext(), sdk.MsgTypeURL(msg)))
		}
		chain.NextBlock()
	}
	require.NoError(t, path.EndpointB.UpdateClient())
	// The fixture counts a sequence for every attempt, but a transaction the
	// ante refuses does not consume one.
	refused := func(chain *ibctesting.TestChain, err error) {
		t.Helper()
		require.ErrorContains(t, err, "tx type not allowed")
		require.NoError(t, chain.SenderAccount.SetSequence(chain.SenderAccount.GetSequence()-1))
	}
	refused(remote, path.EndpointB.RecvPacket(packet))
	_, err = send()
	refused(local, err)
	for remote.GetContext().BlockHeight() <= int64(packet.TimeoutHeight.RevisionHeight) {
		coord.CommitBlock(remote)
	}
	require.NoError(t, path.EndpointA.UpdateClient())
	require.NoError(t, path.EndpointA.TimeoutPacket(packet))
	require.Equal(t, coin, a.BankKeeper.GetBalance(local.GetContext(), from, "ualpha"), "a pause must not strand packets in flight")
}
