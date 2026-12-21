package cli

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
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

func validateProduction(r *types.QueryProductionResponse, chain, id string, kind uint32) error {
	if r == nil || r.Window == nil || r.Production == nil {
		return fmt.Errorf("incomplete production snapshot")
	}
	w, v := r.Window, r.Production
	rules := w.Rules.WithDefaults()
	if v.StructId != id || v.Kind != kind || w.ChainId == "" || chain != "" && chain != w.ChainId ||
		w.Version != types.ProductionVersion || !rules.ValidWindow(w.Day) || w.Work != rules.Work ||
		w.Limit != math.MaxUint64/w.Work || w.Deadline != (w.Day+1)*uint64(rules.WindowSeconds) {
		return fmt.Errorf("unexpected production chain, rig or target")
	}
	j := v.Job
	if j == nil || !v.Online || v.SolvedToday {
		return fmt.Errorf("no active production puzzle for %s (%s), check struct-activate", id, v.ActivationBlocker)
	}
	seed, err := rules.Challenge(w.ChainId, v.PlayerId, kind, &types.ProductionSlot{StructId: id, PlanetId: v.PlanetId, Attempt: v.Attempt, Job: j})
	if err != nil || !bytes.Equal(seed, j.Challenge) || j.Day != w.Day || j.Version != w.Version ||
		j.StartHeight > w.Height || j.Work != w.Work || j.Step != v.Progress+1 || j.Step != v.NextStep ||
		v.Required != rules.Required(kind) {
		return fmt.Errorf("invalid production challenge")
	}
	return nil
}

func grindProduction(ctx context.Context, r *types.QueryProductionResponse, poll func() error) (string, string, error) {
	var input [40]byte
	copy(input[:], r.Production.Job.Challenge)
	window := time.Duration(r.Window.Rules.WithDefaults().WindowSeconds) * time.Second
	ticker := time.NewTicker(min(15*time.Second, max(250*time.Millisecond, window/8)))
	defer ticker.Stop()
	for n := uint64(0); ; n++ {
		if n%4096 == 0 {
			select {
			case <-ctx.Done():
				return "", "", ctx.Err()
			case <-ticker.C:
				if err := poll(); err != nil {
					return "", "", err
				}
			default:
			}
		}
		hash := types.WorkDigest(&input, n)
		if binary.BigEndian.Uint64(hash[:8]) <= r.Window.Limit {
			return hex.EncodeToString(hash[:]), strconv.FormatUint(n, 10), nil
		}
		if n == math.MaxUint64 {
			return "", "", fmt.Errorf("nonce range exhausted")
		}
	}
}

func productionCompute(name string, kind uint32) *cobra.Command {
	var proofOnly bool
	cmd := &cobra.Command{
		Use:   "struct-ore-" + name + "-compute [struct ID]",
		Short: "Solve one activated " + name + " step before the window closes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("difficulty_target_start") {
				return fmt.Errorf("-D is unavailable for production, work stays fixed for the window")
			}
			c, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			id := args[0]
			q := types.NewQueryClient(c)
			load := func() (*types.QueryProductionResponse, error) {
				ctx, cancel := context.WithTimeout(cmd.Context(), 15*time.Second)
				defer cancel()
				r, err := q.Production(ctx, &types.QueryProductionRequest{StructId: id})
				if err != nil {
					return nil, err
				}
				return r, validateProduction(r, c.ChainID, id, kind)
			}
			r, err := load()
			if err != nil {
				return err
			}
			v := r.Production
			if v.UnderRaid && !proofOnly {
				return fmt.Errorf("planet (%s) under_raid: %s submission blocked, use --proof-only to keep hashing", v.PlanetId, name)
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Step %d/%d, deadline %s, challenge %x\n", v.Job.Step, v.Required, time.Unix(int64(r.Window.Deadline), 0).UTC().Format(time.RFC3339), v.Job.Challenge)
			latest := r
			refresh := func() error {
				next, err := load()
				if err != nil {
					return err
				}
				if next.Window.Height < latest.Window.Height || !next.Window.Rules.WithDefaults().Equal(r.Window.Rules.WithDefaults()) || !bytes.Equal(v.Job.Challenge, next.Production.Job.Challenge) {
					return fmt.Errorf("stale or replaced challenge")
				}
				latest = next
				return nil
			}
			proof, nonce, err := grindProduction(cmd.Context(), r, refresh)
			if err != nil {
				return err
			}
			if proofOnly {
				if err = refresh(); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "{\"challenge\":\"%x\",\"proof\":\"%s\",\"nonce\":\"%s\"}\n", v.Job.Challenge, proof, nonce)
				return nil
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Proof found for %s. Save for this attempt only. Proof %s nonce %s\n", id, proof, nonce)
			for {
				if err = refresh(); err != nil {
					return err
				}
				if latest.Window.Height > v.Job.StartHeight {
					break
				}
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(2 * time.Second):
				}
			}
			if blocker := latest.Production.SubmissionBlocker; blocker != "" {
				return fmt.Errorf("submission blocked (%s), resubmit the saved proof before expiry", blocker)
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "Check the committed transaction for step credit and any payout.")
			if kind == types.MineKind {
				return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), &types.MsgStructOreMinerComplete{Creator: c.GetFromAddress().String(), StructId: id, Proof: proof, Nonce: nonce})
			}
			return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), &types.MsgStructOreRefineryComplete{Creator: c.GetFromAddress().String(), StructId: id, Proof: proof, Nonce: nonce})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	cmd.Flags().IntP("difficulty_target_start", "D", 0, "Unsupported for production. The chain sets the work for each window")
	cmd.Flags().BoolVar(&proofOnly, "proof-only", false, "Print the winning proof as JSON without submitting, including during a blockade")
	return cmd
}
