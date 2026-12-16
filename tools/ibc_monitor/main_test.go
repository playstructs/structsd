package main

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

type node struct {
	cmtservice.UnimplementedServiceServer
	clienttypes.UnimplementedQueryServer
	now         time.Time
	status      string
	remaining   time.Duration
	proof       clienttypes.Height
	blockHeight int64
}

func (n *node) GetBlockByHeight(ctx context.Context, req *cmtservice.GetBlockByHeightRequest) (*cmtservice.GetBlockByHeightResponse, error) {
	if req.Height != 50 {
		return nil, fmt.Errorf("expected committed application height 50")
	}
	h := cmtservice.Header{ChainID: "local-1", Height: n.blockHeight, Time: n.now}
	return &cmtservice.GetBlockByHeightResponse{SdkBlock: &cmtservice.Block{Header: h}}, nil
}

func checkRequest(ctx context.Context, id string) error {
	height := metadata.ValueFromIncomingContext(ctx, grpctypes.GRPCBlockHeightHeader)
	if len(height) != 1 || height[0] != "50" || id != "07-tendermint-0" {
		return fmt.Errorf("unexpected request for %s at %v", id, height)
	}
	return nil
}

func (n *node) ClientState(ctx context.Context, req *clienttypes.QueryClientStateRequest) (*clienttypes.QueryClientStateResponse, error) {
	if len(metadata.ValueFromIncomingContext(ctx, grpctypes.GRPCBlockHeightHeader)) != 0 || req.ClientId != "07-tendermint-0" {
		return nil, fmt.Errorf("first query must discover the application height")
	}
	state, err := clienttypes.PackClientState(&ibctm.ClientState{
		ChainId: "remote-2", LatestHeight: clienttypes.NewHeight(2, 90), TrustingPeriod: 168 * time.Hour,
	})
	if err != nil {
		return nil, err
	}
	return &clienttypes.QueryClientStateResponse{ClientState: state, ProofHeight: clienttypes.NewHeight(1, 50)}, nil
}

func (n *node) ClientStatus(ctx context.Context, req *clienttypes.QueryClientStatusRequest) (*clienttypes.QueryClientStatusResponse, error) {
	return &clienttypes.QueryClientStatusResponse{Status: n.status}, checkRequest(ctx, req.ClientId)
}

func (n *node) ConsensusState(ctx context.Context, req *clienttypes.QueryConsensusStateRequest) (*clienttypes.QueryConsensusStateResponse, error) {
	if req.RevisionNumber != 2 || req.RevisionHeight != 90 || req.LatestHeight {
		return nil, fmt.Errorf("wrong consensus height")
	}
	state, err := clienttypes.PackConsensusState(&ibctm.ConsensusState{Timestamp: n.now.Add(n.remaining - 168*time.Hour)})
	if err != nil {
		return nil, err
	}
	return &clienttypes.QueryConsensusStateResponse{ConsensusState: state, ProofHeight: n.proof}, checkRequest(ctx, req.ClientId)
}

func TestMonitor(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	for _, tc := range []struct {
		name   string
		code   int
		change func(*config, *node)
	}{
		{"current", 0, nil},
		{"warning boundary", 1, func(_ *config, n *node) { n.remaining = 72 * time.Hour }},
		{"critical boundary", 2, func(_ *config, n *node) { n.remaining = 24 * time.Hour }},
		{"node lag", 2, func(_ *config, n *node) { n.now = now.Add(-2 * time.Minute); n.remaining = 24*time.Hour + time.Minute }},
		{"expired", 2, func(_ *config, n *node) { n.status = "Expired" }},
		{"frozen", 2, func(_ *config, n *node) { n.status = "Frozen" }},
		{"wrong local", 3, func(c *config, _ *node) { c.local = "other-1" }},
		{"wrong remote", 3, func(c *config, _ *node) { c.remote = "other-2" }},
		{"missing client", 3, func(c *config, _ *node) { c.client = "07-tendermint-1" }},
		{"invalid thresholds", 3, func(c *config, _ *node) { c.critical = c.warn }},
		{"stale node", 3, func(_ *config, n *node) { n.now = now.Add(-6 * time.Minute) }},
		{"node ahead", 3, func(_ *config, n *node) { n.now = now.Add(6 * time.Minute) }},
		{"mixed heights", 3, func(_ *config, n *node) { n.proof.RevisionHeight++ }},
		{"wrong block height", 3, func(_ *config, n *node) { n.blockHeight++ }},
		{"future consensus", 3, func(_ *config, n *node) { n.remaining = 169 * time.Hour }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config{local: "local-1", remote: "remote-2", client: "07-tendermint-0", warn: 72 * time.Hour, critical: 24 * time.Hour}
			n := &node{now: now, status: "Active", remaining: 100 * time.Hour, proof: clienttypes.NewHeight(1, 50), blockHeight: 50}
			if tc.change != nil {
				tc.change(&c, n)
			}
			lis := bufconn.Listen(1 << 20)
			wire := rpcCodec().GRPCCodec()
			srv := grpc.NewServer(grpc.ForceServerCodec(wire))
			cmtservice.RegisterServiceServer(srv, n)
			clienttypes.RegisterQueryServer(srv, n)
			go srv.Serve(lis)
			defer srv.Stop()
			conn, err := grpc.NewClient("passthrough:///local", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodec(wire)))
			require.NoError(t, err)
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			code, detail := c.check(ctx, conn, now)
			require.Equal(t, tc.code, code, detail)
			if code == 0 {
				require.Contains(t, detail, "trusted=2-90")
				require.Contains(t, detail, "remaining=100h0m0s")
			}
		})
	}
}
