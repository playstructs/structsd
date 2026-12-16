package app_test

import (
	"context"
	"testing"
	"time"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	tr "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	channel "github.com/cosmos/ibc-go/v10/modules/core/04-channel/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app/ibcpolicy"
)

// reviewedRecovery reads the header from the counterparty itself, as a reviewer
// does from their own node, never from the substitute client under review.
func reviewedRecovery(remote *ibctesting.TestChain, subject, substitute string) ibcpolicy.ClientRecovery {
	header := remote.LatestCommittedHeader
	return ibcpolicy.ClientRecovery{
		Subject: subject, Substitute: substitute, ChainID: remote.ChainID,
		ReviewedHeight: header.GetHeight().(clienttypes.Height),
		Reviewed:       *header.ConsensusState(),
		TrustingPeriod: ibctesting.TrustingPeriod,
	}
}

// upgradeWith runs recoveries from a handler at a scheduled height, through
// x/upgrade's PreBlocker and with the keepers real handlers receive.
func upgradeWith(t *testing.T, chain *ibctesting.TestChain, recoveries ...ibcpolicy.ClientRecovery) {
	t.Helper()
	a := chain.App.(ibcTestApp)
	const name = "recovery-rehearsal"
	keepers := a.UpgradeKeepers()
	require.NotNil(t, keepers.IBCClientKeeper)
	height := chain.GetContext().BlockHeight() + 1
	require.NoError(t, a.UpgradeKeeper.ScheduleUpgrade(chain.GetContext(), upgradetypes.Plan{Name: name, Height: height}))
	chain.NextBlock()
	// The new binary starts only once the old one has halted at the height.
	a.UpgradeKeeper.SetUpgradeHandler(name, func(ctx context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
		ibcpolicy.RecoverClients(sdk.UnwrapSDKContext(ctx), keepers.IBCClientKeeper, recoveries...)
		return vm, nil
	})
	chain.NextBlock()
	done, err := a.UpgradeKeeper.GetDoneHeight(chain.GetContext(), name)
	require.NoError(t, err)
	require.Equal(t, height, done, "the upgrade must complete whatever the recovery decides")
}

// The rehearsal. A client expires with Alpha already abroad and a packet still in
// flight. A release reopens the same channel, refunds the packet, and the Alpha
// comes home over the path it left by.
func TestIBCClientRecoveryByUpgrade(t *testing.T) {
	coord := ibcTestCoordinator(t)
	local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
	path := ibctesting.NewTransferPath(local, remote)
	path.Setup()
	a, b := local.App.(ibcTestApp), remote.App.(ibcTestApp)
	from, to := local.SenderAccount.GetAddress(), remote.SenderAccount.GetAddress()
	coin := sdk.NewInt64Coin("ualpha", 7)
	fundRedelegationAccount(t, a.App, local.GetContext(), from, sdk.NewCoins(sdk.NewInt64Coin("ualpha", 21)))
	local.NextBlock()
	send := func() channel.Packet {
		t.Helper()
		result, err := local.SendMsgs(tr.NewMsgTransfer(tr.PortID, path.EndpointA.ChannelID, coin, from.String(), to.String(), remote.GetTimeoutHeight(), 0, ""))
		require.NoError(t, err)
		packet, err := ibctesting.ParsePacketFromEvents(result.Events)
		require.NoError(t, err)
		return packet
	}
	alpha := func() int64 { return a.BankKeeper.GetBalance(local.GetContext(), from, "ualpha").Amount.Int64() }
	require.NoError(t, path.RelayPacket(send()))
	inFlight := send()

	coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
	coord.CommitBlock(local, remote)
	for remote.GetContext().BlockHeight() <= int64(inFlight.TimeoutHeight.RevisionHeight) {
		coord.CommitBlock(remote)
	}
	require.Error(t, path.EndpointA.UpdateClient(), "an expired client cannot be updated, so its refund is stuck")
	require.NoError(t, local.SenderAccount.SetSequence(a.AccountKeeper.GetAccount(local.GetContext(), from).GetSequence()))
	require.Equal(t, int64(7), alpha())

	fresh := ibctesting.NewTransferPath(local, remote)
	fresh.SetupClients()
	require.NoError(t, fresh.EndpointA.UpdateClient())
	review := reviewedRecovery(remote, path.EndpointA.ClientID, fresh.EndpointA.ClientID)
	// Relayers keep the substitute alive after the review, until the upgrade.
	coord.CommitBlock(remote)
	require.NoError(t, fresh.EndpointA.UpdateClient())
	upgradeWith(t, local, review)
	require.Equal(t, exported.Active, a.IBCKeeper.ClientKeeper.GetClientStatus(local.GetContext(), path.EndpointA.ClientID))

	require.NoError(t, path.EndpointA.UpdateClient())
	require.NoError(t, path.EndpointA.TimeoutPacket(inFlight))
	require.Equal(t, int64(14), alpha(), "the stranded packet is refunded")

	// The counterparty recovers its own client, here through the same checks.
	upgradeWith(t, remote, reviewedRecovery(local, path.EndpointB.ClientID, func() string {
		require.NoError(t, fresh.EndpointB.UpdateClient())
		return fresh.EndpointB.ClientID
	}()))
	require.NoError(t, path.EndpointB.UpdateClient())
	require.NoError(t, path.RelayPacket(send()))
	voucher := sdk.NewInt64Coin(tr.NewDenom("ualpha", tr.NewHop(tr.PortID, path.EndpointB.ChannelID)).IBCDenom(), 14)
	require.Equal(t, voucher, b.BankKeeper.GetBalance(remote.GetContext(), to, voucher.Denom), "before and after are one voucher")
	result, err := remote.SendMsgs(tr.NewMsgTransfer(tr.PortID, path.EndpointB.ChannelID, voucher, to.String(), from.String(), local.GetTimeoutHeight(), 0, ""))
	require.NoError(t, err)
	home, err := ibctesting.ParsePacketFromEvents(result.Events)
	require.NoError(t, err)
	require.NoError(t, path.RelayPacket(home))
	require.Equal(t, int64(21), alpha(), "all Alpha returns over the original channel")
}

// Anything that differs from the review leaves the client stopped, and the chain
// running.
func TestIBCClientRecoveryRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		subject      exported.Status
		change       func(*testing.T, *ibctesting.TestChain, *ibctesting.Path, *ibctesting.Path, *ibcpolicy.ClientRecovery)
	}{
		{"matching", "", exported.Active, nil},
		{"frozen substitute", "client state is not active", exported.Expired, func(t *testing.T, local *ibctesting.TestChain, _, fresh *ibctesting.Path, _ *ibcpolicy.ClientRecovery) {
			fresh.EndpointA.FreezeClient()
		}},
		{"frozen subject", "is Frozen", exported.Frozen, func(t *testing.T, _ *ibctesting.TestChain, path, _ *ibctesting.Path, _ *ibcpolicy.ClientRecovery) {
			path.EndpointA.FreezeClient()
		}},
		{"frozen subject after review", "", exported.Active, func(t *testing.T, _ *ibctesting.TestChain, path, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			path.EndpointA.FreezeClient()
			r.AllowFrozen = true
		}},
		{"working subject", "is Active", exported.Active, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Subject = r.Substitute
		}},
		{"other chain name", "follows", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.ChainID = "elsewhere-1"
		}},
		{"impostor with the same chain ID", "does not hold the reviewed header", exported.Expired, func(t *testing.T, local *ibctesting.TestChain, path, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			impostor := ibcTestCoordinator(t).GetChain(path.EndpointB.Chain.ChainID)
			require.Equal(t, path.EndpointB.Chain.ChainID, impostor.ChainID)
			impostor.Coordinator.IncrementTimeBy(local.Coordinator.CurrentTime.Sub(impostor.Coordinator.CurrentTime))
			for impostor.GetContext().BlockHeight() < path.EndpointB.Chain.GetContext().BlockHeight()+5 {
				impostor.Coordinator.CommitBlock(impostor)
			}
			fake := ibctesting.NewTransferPath(local, impostor)
			require.NoError(t, fake.EndpointA.CreateClient())
			r.Substitute = fake.EndpointA.ClientID
			require.Equal(t, exported.Active, local.App.(ibcTestApp).IBCKeeper.ClientKeeper.GetClientStatus(local.GetContext(), r.Substitute))
		}},
		{"different header", "holds a different header", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Reviewed.Root.Hash = append([]byte{}, r.Reviewed.Root.Hash...)
			r.Reviewed.Root.Hash[0]++
		}},
		{"different validators", "holds a different header", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Reviewed.NextValidatorsHash = make([]byte, 32)
		}},
		{"different trusting period", "has trusting period", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.TrustingPeriod = time.Hour
		}},
		{"missing substitute", "is not a Tendermint client", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Substitute = "07-tendermint-99"
		}},
		{"unreviewed", "incomplete review", exported.Expired, func(_ *testing.T, _ *ibctesting.TestChain, _, _ *ibctesting.Path, r *ibcpolicy.ClientRecovery) {
			r.Reviewed = ibctm.ConsensusState{}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			coord := ibcTestCoordinator(t)
			local, remote := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
			path := ibctesting.NewTransferPath(local, remote)
			path.Setup()
			coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
			coord.CommitBlock(local, remote)
			fresh := ibctesting.NewTransferPath(local, remote)
			fresh.SetupClients()
			require.NoError(t, fresh.EndpointA.UpdateClient())
			review := reviewedRecovery(remote, path.EndpointA.ClientID, fresh.EndpointA.ClientID)
			if tc.change != nil {
				tc.change(t, local, path, fresh, &review)
			}
			k := local.App.(ibcTestApp).IBCKeeper.ClientKeeper
			before := k.GetClientStatus(local.GetContext(), review.Subject)
			branch, _ := local.GetContext().CacheContext()
			branch = branch.WithEventManager(sdk.NewEventManager())
			ibcpolicy.RecoverClients(branch, k, review)
			var applied, reason string
			for _, event := range branch.EventManager().Events() {
				if event.Type == "ibc_client_recovery" {
					if attr, ok := event.GetAttribute("applied"); ok {
						applied = attr.Value
					}
					if attr, ok := event.GetAttribute("reason"); ok {
						reason = attr.Value
					}
				}
			}
			if tc.reason == "" {
				require.Equal(t, "true", applied, reason)
			} else {
				require.Equal(t, "false", applied)
				require.Contains(t, reason, tc.reason)
				require.Equal(t, before, k.GetClientStatus(branch, review.Subject))
			}
			upgradeWith(t, local, review)
			require.Equal(t, tc.subject, k.GetClientStatus(local.GetContext(), review.Subject))
		})
	}
	t.Run("missing keeper", func(t *testing.T) {
		_, ctx := setupJailGateApp(t)
		require.NotPanics(t, func() { ibcpolicy.RecoverClients(ctx, nil, ibcpolicy.ClientRecovery{}) })
	})
}
