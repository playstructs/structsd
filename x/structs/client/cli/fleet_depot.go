package cli

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/spf13/cobra"

	"structs/x/structs/types"
)

func depotBuy(stock bool) *cobra.Command {
	use := "fleet-depot-buy [depot-id] [type-id] [denom] [maximum-total] [ambit] [slot]"
	if stock {
		use = "fleet-depot-import [source-depot-id] [type-id] [denom] [maximum-total] [recipient-depot-id] [quantity]"
	}
	cmd := &cobra.Command{Use: use, Args: cobra.ExactArgs(6), Short: "Buy into a fleet or import stock at a maximum total in base units", RunE: func(cmd *cobra.Command, a []string) error {
		c, err := client.GetClientTxContext(cmd)
		if err != nil {
			return err
		}
		kind, err := strconv.ParseUint(a[1], 10, 64)
		if err != nil {
			return err
		}
		maxTotal, err := strconv.ParseUint(a[3], 10, 64)
		if err != nil {
			return err
		}
		n, err := strconv.ParseUint(a[5], 10, 64)
		if err != nil {
			return err
		}
		m := &types.MsgFleetDepotBuy{Creator: c.GetFromAddress().String(), DepotId: a[0], TypeId: kind, Denom: a[2], MaximumTotal: maxTotal}
		if stock {
			m.DeliveryMode = "depot"
			m.RecipientDepotId = a[4]
			m.Quantity = n
		} else {
			value, ok := types.Ambit_value[a[4]]
			if !ok {
				return fmt.Errorf("unknown ambit")
			}
			m.DeliveryMode = "fleet"
			m.OperatingAmbit = types.Ambit(value)
			m.Slot = n
			m.Quantity = 1
		}
		return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), m)
	}}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// A long solve can outlive Comet's idle HTTP connection. Retry only the
// read-only work lookup once. Signing and broadcast are never retried.
func readDepotWork(ctx context.Context, read func(context.Context) (*types.QueryFleetDepotSellWorkResponse, error)) (*types.QueryFleetDepotSellWorkResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	w, err := read(ctx)
	var transport net.Error
	if err != nil && ctx.Err() == nil && (errors.As(err, &transport) || errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) || strings.HasPrefix(err.Error(), "post failed:")) {
		return read(ctx)
	}
	return w, err
}

func depotCompute() *cobra.Command {
	var ref, start, stride uint64
	var proofOnly bool
	cmd := &cobra.Command{Use: "fleet-depot-sell-compute [struct-id] (--proof-only | [depot-id] [denom] [minimum-total])", Args: cobra.RangeArgs(1, 4), Short: "Compute a reusable proof or sell a ship for a positive minimum total in base units", RunE: func(cmd *cobra.Command, a []string) error {
		if stride == 0 || proofOnly && len(a) != 1 || !proofOnly && len(a) != 4 {
			return fmt.Errorf("supply a Struct ID with --proof-only or all four arguments")
		}
		var floor uint64
		if !proofOnly {
			n, err := strconv.ParseUint(a[3], 10, 64)
			if err != nil || n == 0 {
				return fmt.Errorf("positive minimum required")
			}
			floor = n
		}
		c, err := client.GetClientTxContext(cmd)
		if err != nil {
			return err
		}
		q := types.NewQueryClient(c)
		load := func() (*types.QueryFleetDepotSellWorkResponse, error) {
			return readDepotWork(cmd.Context(), func(ctx context.Context) (*types.QueryFleetDepotSellWorkResponse, error) {
				return q.FleetDepotSellWork(ctx, &types.QueryFleetDepotSellWorkRequest{StructId: a[0], ReferenceHeight: ref})
			})
		}
		w, err := load()
		if err != nil {
			return err
		}
		header, err := hex.DecodeString(w.Header)
		if err != nil {
			return err
		}
		challenge, err := types.DepotChallenge(c.ChainID, w.PlayerId, a[0], w.TypeId, w.ReferenceHeight, header)
		if err != nil || w.Version != types.FleetDepotProofVersion || w.StructId != a[0] ||
			w.Work != types.DepotWork(w.TypeId) || w.Work == 0 || w.Limit != math.MaxUint64/w.Work ||
			w.Challenge != hex.EncodeToString(challenge) || ref != 0 && ref != w.ReferenceHeight {
			return fmt.Errorf("invalid commercial challenge, check chain ID")
		}
		ref = w.ReferenceHeight
		var input [40]byte
		copy(input[:], challenge)
		tick := time.NewTicker(7 * time.Second)
		defer tick.Stop()
		for n, i := start, 0; ; n, i = n+stride, i+1 {
			if i%4096 == 0 {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-tick.C:
					latest, e := load()
					if e != nil {
						return e
					}
					if latest.Challenge != w.Challenge {
						return fmt.Errorf("reference changed")
					}
				default:
				}
			}
			h := types.WorkDigest(&input, n)
			if binary.BigEndian.Uint64(h[:8]) <= w.Limit {
				proof, nonce := hex.EncodeToString(h[:]), strconv.FormatUint(n, 10)
				latest, e := load()
				if e != nil {
					return e
				}
				if latest.Challenge != w.Challenge {
					return fmt.Errorf("reference changed")
				}
				if proofOnly {
					fmt.Fprintf(cmd.OutOrStdout(), `{"referenceHeight":"%d","proof":"%s","nonce":"%s"}`+"\n", ref, proof, nonce)
					return nil
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "Reference %d proof %s nonce %s\n", ref, proof, nonce)
				if latest.BlockedReason != "" {
					return fmt.Errorf("shipment blocked: %s", latest.BlockedReason)
				}
				return tx.GenerateOrBroadcastTxCLI(c, cmd.Flags(), &types.MsgFleetDepotSell{
					Creator: c.GetFromAddress().String(), StructId: a[0], DepotId: a[1], Denom: a[2],
					MinimumTotal: floor, ReferenceHeight: ref, Proof: proof, Nonce: nonce,
				})
			}
			if n > math.MaxUint64-stride {
				return fmt.Errorf("nonce range exhausted")
			}
		}
	}}
	flags.AddTxFlagsToCmd(cmd)
	cmd.Example = "  structsd tx structs fleet-depot-sell-compute 5-123 --proof-only\n" +
		"  structsd tx structs fleet-depot-sell-compute 5-123 12-42 uguild.0-42 90 --from player_2"
	cmd.Flags().Uint64Var(&ref, "reference-height", 0, "Committed block reference, zero uses latest")
	cmd.Flags().Uint64Var(&start, "nonce-start", 0, "First nonce for this worker")
	cmd.Flags().Uint64Var(&stride, "nonce-stride", 1, "Stride across disjoint worker ranges")
	cmd.Flags().BoolVar(&proofOnly, "proof-only", false, "Print a reusable proof without signing a sale")
	return cmd
}
