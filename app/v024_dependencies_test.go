package app_test

import (
	"testing"
	"time"

	cmttime "github.com/cometbft/cometbft/types/time"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	"github.com/stretchr/testify/require"
)

// Keep these behavior checks alongside the version floors. An equal split
// across midnight must select the later time even when the earlier voters
// arrive first or when an absent vote is in the list.
func TestV24MedianTimeAtWindowBoundary(t *testing.T) {
	midnight := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	before := midnight.Add(-time.Nanosecond)
	for _, tc := range []struct {
		early, late int64
		want        time.Time
	}{
		{50, 50, midnight}, {49, 50, midnight}, {51, 49, before},
	} {
		for _, reverse := range []bool{false, true} {
			votes := []*cmttime.WeightedTime{
				cmttime.NewWeightedTime(before, tc.early),
				nil,
				cmttime.NewWeightedTime(midnight, tc.late),
			}
			if reverse {
				votes[0], votes[2] = votes[2], votes[0]
			}
			require.Equal(t, tc.want, cmttime.WeightedMedian(votes, tc.early+tc.late))
		}
	}
}

type expiryTx struct {
	sdk.Tx
	height uint64
	when   time.Time
}

func (tx expiryTx) GetTimeoutHeight() uint64       { return tx.height }
func (tx expiryTx) GetTimeoutTimeStamp() time.Time { return tx.when }

func TestV24TimeoutAtAdmissionAndExecution(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	block := sdk.Context{}.WithBlockHeight(100).WithBlockTime(now)
	check := block.WithIsCheckTx(true)
	for _, tc := range []struct {
		name   string
		ctx    sdk.Context
		height uint64
		when   time.Time
		want   error
	}{
		{"disabled", check, 0, time.Time{}, nil},
		{"future", check, 101, now.Add(time.Nanosecond), nil},
		{"last height", check, 100, time.Time{}, sdkerrors.ErrTxTimeoutHeight},
		{"last instant", check, 0, now, sdkerrors.ErrTxTimeout},
		{"recheck height", check.WithIsReCheckTx(true), 100, time.Time{}, sdkerrors.ErrTxTimeoutHeight},
		{"recheck time", check.WithIsReCheckTx(true), 0, now, sdkerrors.ErrTxTimeout},
		{"initial block", check.WithIsInitialBlock(true), 100, now, nil},
		{"initial expired", check.WithIsInitialBlock(true), 99, now, sdkerrors.ErrTxTimeoutHeight},
		{"execute inclusive", block, 100, now, nil},
		{"execute expired height", block, 99, now, sdkerrors.ErrTxTimeoutHeight},
		{"execute expired time", block, 100, now.Add(-time.Nanosecond), sdkerrors.ErrTxTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
				called = true
				return ctx, nil
			}
			tx := expiryTx{height: tc.height, when: tc.when}
			_, err := ante.NewTxTimeoutHeightDecorator().AnteHandle(tc.ctx, tx, false, next)
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, tc.want == nil, called)
		})
	}
}
