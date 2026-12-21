package app_test

import (
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	ibctesting "github.com/cosmos/ibc-go/v10/testing"
	"github.com/stretchr/testify/require"

	"structs/app/ibcpolicy"
)

// Only the coordinator's ephemeral mock validators sign these fixtures. The
// live rehearsal never asks a validator to sign conflicting blocks.
func TestIBCMisbehaviourEvidence(t *testing.T) {
	for _, test := range []struct {
		name    string
		invalid bool
		modern  bool
	}{
		{"Hermes submission", false, false},
		{"update client submission", false, true},
		{"invalid signature", true, false},
		{"invalid signature in update", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			coord := ibcTestCoordinator(t)
			host, peer := coord.GetChain(ibctesting.GetChainID(1)), coord.GetChain(ibctesting.GetChainID(2))
			path := ibctesting.NewTransferPath(host, peer)
			path.Setup()
			k := host.App.(ibcTestApp).IBCKeeper.ClientKeeper
			id := path.EndpointA.ClientID
			trusted := k.GetClientLatestHeight(host.GetContext(), id)
			coord.CommitNBlocks(peer, 2)
			h, err := peer.IBCClientHeader(peer.LatestCommittedHeader, trusted)
			require.NoError(t, err)
			signer := host.SenderAccount.GetAddress().String()
			update, err := clienttypes.NewMsgUpdateClient(id, h, signer)
			require.NoError(t, err)
			_, err = host.SendMsgs(update)
			require.NoError(t, err)
			other := peer.CreateTMClientHeader(peer.ChainID, h.Header.Height, trusted, h.GetTime(), peer.Vals, peer.NextVals, peer.TrustedValidators[trusted.RevisionHeight], peer.Signers)
			require.NotEqual(t, h.Commit.BlockID.Hash, other.Commit.BlockID.Hash)
			if test.invalid {
				for i := range other.Commit.Signatures {
					other.Commit.Signatures[i].Signature[0] ^= 1
				}
			}
			evidence := ibctm.NewMisbehaviour(id, h, other)
			var msg sdk.Msg
			if test.modern {
				msg, err = clienttypes.NewMsgUpdateClient(id, evidence, signer)
			} else {
				// This is the exact legacy message type emitted by Hermes 1.13.3.
				msg, err = clienttypes.NewMsgSubmitMisbehaviour(id, evidence, signer)
			}
			require.NoError(t, err)
			_, err = host.SendMsgs(msg)
			if test.invalid {
				require.Error(t, err)
				require.Equal(t, exported.Active, k.GetClientStatus(host.GetContext(), id))
				return
			}
			require.NoError(t, err)
			require.Equal(t, exported.Frozen, k.GetClientStatus(host.GetContext(), id))
			require.Error(t, path.EndpointA.UpdateClient())
			require.Equal(t, exported.Active, peer.App.(ibcTestApp).IBCKeeper.ClientKeeper.GetClientStatus(peer.GetContext(), path.EndpointB.ClientID))

			// Even after its normal expiry a frozen client cannot be recovered.
			coord.IncrementTimeBy(ibctesting.TrustingPeriod + time.Hour)
			coord.CommitBlock(host, peer)
			ctx := host.GetContext().WithEventManager(sdk.NewEventManager())
			seq := k.GetNextClientSequence(ctx)
			ibcpolicy.RecoverClients(ctx, k, reviewed(host, peer, id))
			require.Equal(t, [][2]string{{"false", "not_expired"}}, recoveryEvents(ctx))
			require.Equal(t, seq, k.GetNextClientSequence(ctx))
			require.Equal(t, exported.Frozen, k.GetClientStatus(ctx, id))
		})
	}
}
