package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/spf13/cobra"
	"structs/x/structs/types"
)

func timedCompute(category, use string) *cobra.Command {
	var proofOnly bool
	var delay int
	cmd := &cobra.Command{Use: use, Short: "Keep the best " + category + " proof until eligible", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if delay < 0 || delay > 64 {
				return fmt.Errorf("invalid start difficulty")
			}
			c, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			q := types.NewQueryClient(c)
			id := args[0]
			read := func() (*types.WorkView, error) {
				ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
				defer cancel()
				var v *types.WorkView
				var err error
				if category == "build" {
					v, err = q.BuildWork(ctx, &types.QueryBuildWorkRequest{StructId: id})
				} else {
					v, err = q.RaidWork(ctx, &types.QueryRaidWorkRequest{FleetId: id})
				}
				if err != nil {
					return nil, err
				}
				if v == nil || v.Category != category || v.ObjectId != id {
					return nil, fmt.Errorf("unexpected work response")
				}
				if category == "raid" && v.Status == "closed" {
					return nil, fmt.Errorf("planet (%s) shields are not vulnerable: no active raid window", v.PlanetId)
				}
				return v, nil
			}
			v, err := read()
			if err != nil {
				return err
			}
			// Gas estimation simulates the committed height. Wait for that height
			// when estimating, otherwise target the next possible execution block.
			gas, _ := cmd.Flags().GetString(flags.FlagGas)
			proof, nonce, err := grindTimed(cmd.Context(), v, read, delay, gas == "auto" && !proofOnly)
			if err != nil {
				return err
			}
			if proofOnly {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "{\"challenge\":\"%x\",\"proof\":\"%s\",\"nonce\":\"%s\"}\n", v.Challenge, proof, nonce)
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Challenge %x proof %s nonce %s\n", v.Challenge, proof, nonce)
			if category == "build" {
				return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), &types.MsgStructBuildComplete{Creator: c.GetFromAddress().String(), StructId: id, Proof: proof, Nonce: nonce})
			}
			return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), &types.MsgPlanetRaidComplete{Creator: c.GetFromAddress().String(), FleetId: id, Proof: proof, Nonce: nonce})
		}}
	flags.AddTxFlagsToCmd(cmd)
	cmd.Flags().BoolVar(&proofOnly, "proof-only", false, "Print proof JSON without submitting")
	cmd.Flags().IntVarP(&delay, "difficulty_target_start", "D", 0, "Delay hashing until at most this many hexadecimal digits of work (0 starts immediately)")
	return cmd
}

func grindTimed(ctx context.Context, v *types.WorkView, read func() (*types.WorkView, error), delay int, simulate bool) (string, string, error) {
	var buf [40]byte
	var best [32]byte
	var n, bestN uint64
	bestScore := uint64(math.MaxUint64)
	if v == nil {
		return "", "", fmt.Errorf("missing work")
	}
	copy(buf[:], v.Challenge)
	for {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		if (v.Status != "waiting" && v.Status != "eligible") || v.ProofVersion != types.ProofVersion || v.OpeningBits != types.OpeningBits || len(v.Challenge) != 32 || v.StartHeight == 0 || v.StartHeight > v.Height || v.WorkRange < 2 || v.Height >= math.MaxInt64 {
			return "", "", fmt.Errorf("unavailable or incompatible job (%s)", v.Status)
		}
		height := v.Height
		if !simulate {
			height++
		}
		required, work := types.TimedTarget(v.StartHeight, height, v.WorkRange)
		ready := func() bool { return types.ScoreMeetsWork(bestScore, work) }
		until := time.Now().Add(500 * time.Millisecond)
		if (delay == 0 || int(required) <= 4*delay) && !ready() {
			// No earlier opening can use a stronger candidate. Keep polling once
			// that score is reached so a shield change still changes submission time.
			for bestScore > math.MaxUint64>>types.OpeningBits && time.Now().Before(until) && !ready() {
				if err := ctx.Err(); err != nil {
					return "", "", err
				}
				for i := 0; i < 8192; i++ {
					digest := types.WorkDigest(&buf, n)
					if score := binary.BigEndian.Uint64(digest[:8]); score < bestScore {
						bestScore, best, bestN = score, digest, n
					}
					n++
					if n == 0 {
						return "", "", fmt.Errorf("nonce space exhausted")
					}
				}
			}
		}
		if !ready() {
			select {
			case <-ctx.Done():
				return "", "", ctx.Err()
			case <-time.After(time.Until(until)):
			}
		}
		next, err := read()
		if err != nil {
			return "", "", err
		}
		if next == nil || next.Height < v.Height || !bytes.Equal(next.Challenge, buf[:32]) || next.StartHeight != v.StartHeight || next.ProofVersion != v.ProofVersion || next.OpeningBits != v.OpeningBits || (next.Status != "waiting" && next.Status != "eligible") {
			return "", "", fmt.Errorf("stale or replaced challenge")
		}
		if ready() && next.WorkRange == v.WorkRange {
			return fmt.Sprintf("%x", best), strconv.FormatUint(bestN, 10), nil
		}
		v = next
	}
}
