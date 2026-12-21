package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

func TestFleetDepotSellComputeHelp(t *testing.T) {
	cmd := GetTxCmd()
	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetArgs([]string{"fleet-depot-sell-compute", "--help"})
	require.NoError(t, cmd.Execute())
	help := output.String()
	require.Contains(t, help, "[struct-id] (--proof-only | [depot-id] [denom] [minimum-total])")
	require.Contains(t, help, "fleet-depot-sell-compute 5-123 --proof-only")
	require.Contains(t, help, "fleet-depot-sell-compute 5-123 12-42 uguild.0-42 90 --from player_2")
}

func TestFleetDepotWorkReadRetry(t *testing.T) {
	for _, initial := range []error{io.EOF, io.ErrUnexpectedEOF, errors.New("post failed: connection reset by peer")} {
		calls := 0
		want := &types.QueryFleetDepotSellWorkResponse{ReferenceHeight: 42}
		got, err := readDepotWork(context.Background(), func(ctx context.Context) (*types.QueryFleetDepotSellWorkResponse, error) {
			calls++
			if calls == 1 {
				return nil, initial
			}
			return want, nil
		})
		require.NoError(t, err)
		require.Same(t, want, got)
		require.Equal(t, 2, calls)
	}
	for _, test := range []struct {
		err    error
		cancel bool
		calls  int
	}{
		{errors.New("missing_reference"), false, 1},
		{io.EOF, false, 2},
		{io.EOF, true, 1},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		_, err := readDepotWork(ctx, func(context.Context) (*types.QueryFleetDepotSellWorkResponse, error) {
			calls++
			if test.cancel {
				cancel()
			}
			return nil, test.err
		})
		cancel()
		require.ErrorIs(t, err, test.err)
		require.Equal(t, test.calls, calls)
	}
}
