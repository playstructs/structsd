// Command ibc_monitor checks one channel client's expiry through a trusted
// local gRPC node. It has no signing keys and never submits transactions.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	"github.com/cosmos/ibc-go/v10/modules/core/exported"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type config struct {
	local, remote, client string
	warn, critical        time.Duration
	witness, hermesLog    string
}

func rpcCodec() *codec.ProtoCodec {
	registry := codectypes.NewInterfaceRegistry()
	ibctm.RegisterInterfaces(registry)
	return codec.NewProtoCodec(registry)
}

func (c config) check(ctx context.Context, conn *grpc.ClientConn, now time.Time) (int, string) {
	if c.local == "" || c.remote == "" || c.client == "" || c.critical <= 0 || c.warn <= c.critical {
		return 3, "require local, remote and client IDs and warn > critical > 0"
	}
	// CometBFT can publish the next block before the SDK commits its state.
	// Start with a queryable application height and pin all other reads to it.
	q := clienttypes.NewQueryClient(conn)
	state, err := q.ClientState(ctx, &clienttypes.QueryClientStateRequest{ClientId: c.client})
	if err != nil {
		return 3, err.Error()
	}
	height := state.ProofHeight
	localHeight := int64(height.RevisionHeight)
	if localHeight <= 0 || height.RevisionNumber != clienttypes.ParseChainID(c.local) {
		return 3, "unexpected application height"
	}
	ctx = metadata.AppendToOutgoingContext(ctx, grpctypes.GRPCBlockHeightHeader, strconv.FormatInt(localHeight, 10))
	block, err := cmtservice.NewServiceClient(conn).GetBlockByHeight(ctx, &cmtservice.GetBlockByHeightRequest{Height: localHeight})
	if err != nil {
		return 3, err.Error()
	}
	if block.SdkBlock == nil {
		return 3, "missing SDK block"
	}
	h := block.SdkBlock.Header
	if h.ChainID != c.local || h.Height != localHeight || now.Sub(h.Time).Abs() > 5*time.Minute {
		return 3, fmt.Sprintf("check node and clock, got %s height=%d time=%s", h.ChainID, h.Height, h.Time.UTC())
	}

	unpacked, err := clienttypes.UnpackClientState(state.ClientState)
	if err != nil {
		return 3, err.Error()
	}
	client, ok := unpacked.(*ibctm.ClientState)
	if !ok || client.ChainId != c.remote || client.LatestHeight.IsZero() || client.TrustingPeriod <= 0 {
		return 3, "unexpected client state, counterparty or query height"
	}
	status, err := q.ClientStatus(ctx, &clienttypes.QueryClientStatusRequest{ClientId: c.client})
	if err != nil {
		return 3, err.Error()
	}
	if status.Status != string(exported.Active) {
		return 2, "status=" + status.Status
	}
	result, err := q.ConsensusState(ctx, &clienttypes.QueryConsensusStateRequest{
		ClientId: c.client, RevisionNumber: client.LatestHeight.RevisionNumber, RevisionHeight: client.LatestHeight.RevisionHeight,
	})
	if err != nil {
		return 3, err.Error()
	}
	trusted, err := clienttypes.UnpackConsensusState(result.ConsensusState)
	if err != nil {
		return 3, err.Error()
	}
	consensus, ok := trusted.(*ibctm.ConsensusState)
	if !result.ProofHeight.EQ(height) || !ok || consensus.Timestamp.IsZero() || consensus.Timestamp.After(h.Time.Add(client.MaxClockDrift)) {
		return 3, "unexpected consensus state or query height"
	}

	if c.witness != "" {
		peer, err := dial(c.witness)
		if err != nil {
			return 3, err.Error()
		}
		defer peer.Close()
		if code, reason := c.compare(ctx, cmtservice.NewServiceClient(peer), client.LatestHeight, consensus); code != 0 {
			return code, reason
		}
	}
	if c.hermesLog != "" {
		if code, reason := c.detector(now, client.LatestHeight); code != 0 {
			return code, reason
		}
	}

	// Account for node lag without assuming the operator clock is ahead.
	if h.Time.After(now) {
		now = h.Time
	}
	deadline := consensus.Timestamp.Add(client.TrustingPeriod)
	remaining := deadline.Sub(now)
	code := 0
	if remaining <= c.critical {
		code = 2
	} else if remaining <= c.warn {
		code = 1
	}
	return code, fmt.Sprintf("height=%d trusted=%s expires=%s remaining=%s", h.Height, client.LatestHeight, deadline.UTC().Format(time.RFC3339Nano), remaining)
}

func main() {
	var c config
	target := flag.String("grpc", "127.0.0.1:9090", "trusted local node (plaintext)")
	flag.StringVar(&c.local, "local", "", "local chain ID")
	flag.StringVar(&c.remote, "remote", "", "expected counterparty chain ID")
	flag.StringVar(&c.client, "client", "", "client ID on the local chain")
	flag.DurationVar(&c.warn, "warn", 72*time.Hour, "warning threshold")
	flag.DurationVar(&c.critical, "critical", 24*time.Hour, "critical threshold")
	flag.StringVar(&c.witness, "witness-grpc", "", "independent peer gRPC endpoint (trusted plaintext connection)")
	flag.StringVar(&c.hermesLog, "hermes-log", "", "require current detector coverage in patched Hermes JSON log")
	flag.Parse()
	conn, err := dial(*target)
	if err != nil {
		fmt.Println("UNKNOWN", err)
		os.Exit(3)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	code, detail := c.check(ctx, conn, time.Now())
	cancel()
	conn.Close()
	fmt.Printf("%s %s %s -> %s %s\n", []string{"OK", "WARNING", "CRITICAL", "UNKNOWN"}[code], c.local, c.client, c.remote, detail)
	os.Exit(code)
}
