package cli

import (
	"context"
	"github.com/stretchr/testify/require"
	"structs/x/structs/types"
	"testing"
)

func TestTimedWorker(t *testing.T) {
	v := &types.WorkView{Status: "waiting", OpeningBits: types.OpeningBits, ProofVersion: 1, Challenge: make([]byte, 32), StartHeight: 10, Height: 11, WorkRange: 2}
	reads := 0
	proof, nonce, err := grindTimed(t.Context(), v, func() (*types.WorkView, error) {
		reads++
		next := *v
		next.WorkRange = 3
		next.Height = 12
		return &next, nil
	}, 0, false)
	require.NoError(t, err)
	require.Equal(t, 2, reads)
	require.True(t, types.CheckWorkProof(v.Challenge, 16, proof, nonce))
	_, _, err = grindTimed(t.Context(), v, func() (*types.WorkView, error) {
		next := *v
		next.Challenge = []byte{1}
		return &next, nil
	}, 0, false)
	require.ErrorContains(t, err, "replaced")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = grindTimed(ctx, v, nil, 0, false)
	require.ErrorIs(t, err, context.Canceled)
}
