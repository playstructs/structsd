package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	clienttypes "github.com/cosmos/ibc-go/v10/modules/core/02-client/types"
	ibctm "github.com/cosmos/ibc-go/v10/modules/light-clients/07-tendermint"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func dial(target string) (*grpc.ClientConn, error) {
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodec(rpcCodec().GRPCCodec())))
}

// The witness has its own height. Never pass the host's pinned SDK height to it.
func (c config) compare(ctx context.Context, witness cmtservice.ServiceClient, height clienttypes.Height, state *ibctm.ConsensusState) (int, string) {
	if int64(height.RevisionHeight) <= 0 || height.RevisionNumber != clienttypes.ParseChainID(c.remote) {
		return 3, "wrong counterparty revision or height"
	}
	ctx = metadata.NewOutgoingContext(ctx, metadata.MD{})
	result, err := witness.GetBlockByHeight(ctx, &cmtservice.GetBlockByHeightRequest{Height: int64(height.RevisionHeight)})
	if err != nil {
		return 3, fmt.Sprintf("witness block %s unavailable: %v", height, err)
	}
	if result.SdkBlock == nil {
		return 3, "missing witness block"
	}
	h := result.SdkBlock.Header
	if h.ChainID != c.remote || h.Height != int64(height.RevisionHeight) || h.Time.IsZero() || len(h.AppHash) != sha256.Size || len(h.NextValidatorsHash) != sha256.Size {
		return 3, "wrong or incomplete witness block at " + height.String()
	}
	switch {
	case !state.Timestamp.Equal(h.Time):
		return 2, "witness timestamp mismatch at " + height.String()
	case !bytes.Equal(state.Root.Hash, h.AppHash):
		return 2, "witness application hash mismatch at " + height.String()
	case !bytes.Equal(state.NextValidatorsHash, h.NextValidatorsHash):
		return 2, "witness next validator hash mismatch at " + height.String()
	}
	return 0, ""
}

type detectorRecord struct {
	Timestamp time.Time
	Fields    struct {
		Message, Host, Peer string
		Client              string `json:"client_id"`
		Height              string `json:"trusted_height"`
		Retrying            *bool
	}
}

// Check only the recent tail. A missing, rotated or truncated log cannot
// establish health. No unbounded scan of a production relayer's log.
func (c config) detector(now time.Time, height clienttypes.Height) (int, string) {
	f, err := os.Open(c.hermesLog)
	if err != nil {
		return 3, err.Error()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 3, err.Error()
	}
	if !info.Mode().IsRegular() {
		return 3, "expected a regular Hermes JSON log"
	}
	const limit = 4 << 20
	offset := max(int64(0), info.Size()-limit)
	data, err := io.ReadAll(io.NewSectionReader(f, offset, limit))
	if err != nil {
		return 3, err.Error()
	}
	var heartbeat time.Time
	var verified, degraded, truncated bool
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		if !bytes.Contains(line, []byte(`"ibc_`)) {
			continue
		}
		var record detectorRecord
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		r := record.Fields
		if r.Host != c.local || r.Peer != c.remote || r.Client != c.client || record.Timestamp.IsZero() || record.Timestamp.After(now.Add(5*time.Second)) {
			continue
		}
		switch r.Message {
		case "ibc_detector_starting":
			heartbeat = time.Time{}
			verified, degraded, truncated = false, false, false
		case "ibc_history_time_limit", "ibc_detector_backlog_full":
			truncated = true
		case "ibc_detector_heartbeat":
			if r.Retrying != nil {
				heartbeat = record.Timestamp
				degraded = *r.Retrying
			}
		case "ibc_header_verified":
			if r.Height == height.String() {
				verified = true
			}
		case "ibc_verification_error":
			degraded = true
		}
	}
	if heartbeat.IsZero() || now.Sub(heartbeat) > 45*time.Second {
		return 2, "missing or stalled Hermes detector heartbeat"
	}
	if degraded || truncated {
		return 2, "Hermes detector verification incomplete"
	}
	if !verified {
		return 2, "Hermes has no verification for " + height.String()
	}
	return 0, ""
}
