package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	commitment "github.com/cosmos/ibc-go/v10/modules/core/23-commitment/types"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type witnessNode struct {
	cmtservice.ServiceClient
	t     *testing.T
	block *cmtservice.Block
	err   error
}

func (w witnessNode) GetBlockByHeight(ctx context.Context, req *cmtservice.GetBlockByHeightRequest, _ ...grpc.CallOption) (*cmtservice.GetBlockByHeightResponse, error) {
	require.Equal(w.t, int64(90), req.Height)
	md, _ := metadata.FromOutgoingContext(ctx)
	require.Empty(w.t, md.Get(grpctypes.GRPCBlockHeightHeader))
	return &cmtservice.GetBlockByHeightResponse{SdkBlock: w.block}, w.err
}

func TestWitness(t *testing.T) {
	c := config{remote: "peer-2"}
	ctx := metadata.AppendToOutgoingContext(context.Background(), grpctypes.GRPCBlockHeightHeader, "50")
	now := time.Unix(1800000000, 0)
	trusted := &ibctm.ConsensusState{Timestamp: now, Root: commitment.NewMerkleRoot(make([]byte, 32)), NextValidatorsHash: make([]byte, 32)}
	for _, tc := range []struct {
		name   string
		code   int
		change func(*witnessNode)
	}{
		{"matching", 0, nil},
		{"pruned history", 3, func(w *witnessNode) { w.err = errors.New("pruned") }},
		{"missing block", 3, func(w *witnessNode) { w.block = nil }},
		{"wrong network", 3, func(w *witnessNode) { w.block.Header.ChainID = "wrong-2" }},
		{"wrong height", 3, func(w *witnessNode) { w.block.Header.Height++ }},
		{"malformed app hash", 3, func(w *witnessNode) { w.block.Header.AppHash = []byte{1} }},
		{"different timestamp", 2, func(w *witnessNode) { w.block.Header.Time = now.Add(time.Nanosecond) }},
		{"different app hash", 2, func(w *witnessNode) { w.block.Header.AppHash[0] = 1 }},
		{"different validators", 2, func(w *witnessNode) { w.block.Header.NextValidatorsHash[0] = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := witnessNode{t: t, block: &cmtservice.Block{Header: cmtservice.Header{Height: 90, ChainID: c.remote, Time: now, AppHash: make([]byte, 32), NextValidatorsHash: make([]byte, 32)}}}
			if tc.change != nil {
				tc.change(&w)
			}
			code, detail := c.compare(ctx, w, clienttypes.NewHeight(2, 90), trusted)
			require.Equal(t, tc.code, code, detail)
		})
	}
}

func TestHermesCoverage(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	c := config{local: "host-1", remote: "peer-2", client: "07-tendermint-0", hermesLog: filepath.Join(t.TempDir(), "worker.log")}
	height := clienttypes.NewHeight(2, 90)
	code, _ := c.detector(now, height)
	require.Equal(t, 3, code)
	record := func(age time.Duration, message, fields string) string {
		return fmt.Sprintf(`{"timestamp":"%s","fields":{"message":"%s","host":"host-1","peer":"peer-2","client_id":"07-tendermint-0",%s}}`+"\n", now.Add(-age).Format(time.RFC3339Nano), message, fields)
	}
	heartbeat := record(0, "ibc_detector_heartbeat", `"retrying":false`)
	verified := record(time.Second, "ibc_header_verified", `"trusted_height":"2-90"`)
	for _, tc := range []struct {
		name, log string
		code      int
	}{
		{"covered", verified + heartbeat, 0},
		{"restart", verified + heartbeat + record(0, "ibc_detector_starting", `"retrying":false`) + heartbeat, 2},
		{"history timeout", verified + record(0, "ibc_history_time_limit", `"trusted_height":"2-88"`) + heartbeat, 2},
		{"backlog", verified + record(0, "ibc_detector_backlog_full", `"retrying":true`) + heartbeat, 2},
		{"rotated proof", verified + strings.Repeat(" ", 4<<20) + "\n" + heartbeat, 2},
		{"disabled", "misbehaviour checking is being disabled", 2},
		{"empty", "", 2},
		{"stalled", verified + record(46*time.Second, "ibc_detector_heartbeat", `"retrying":false`), 2},
		{"retrying", verified + record(0, "ibc_detector_heartbeat", `"retrying":true`), 2},
		{"error", verified + heartbeat + record(0, "ibc_verification_error", `"reason":"pruned"`), 2},
		{"behind", record(0, "ibc_header_verified", `"trusted_height":"2-89"`) + heartbeat, 2},
		{"future", verified + record(-time.Minute, "ibc_detector_heartbeat", `"retrying":false`), 2},
		{"other client", verified + record(0, "ibc_detector_heartbeat", `"client_id":"07-tendermint-1","retrying":false`), 2},
		{"partial", verified + heartbeat[:len(heartbeat)/2], 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(c.hermesLog, []byte(tc.log), 0600))
			code, detail := c.detector(now, height)
			require.Equal(t, tc.code, code, detail)
		})
	}
}
