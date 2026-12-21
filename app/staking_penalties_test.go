package app

import (
	"testing"

	"cosmossdk.io/math"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/stretchr/testify/require"
)

func TestCappedSlashShares(t *testing.T) {
	// Work in integer coin units and 18-place SDK shares. Include the
	// final-share redemption branch and share prices above and below one.
	for _, tc := range []struct {
		name, shares, limit string
		tokens, due, want   int64
	}{
		{"zero", "100", "100", 100, 0, 0},
		{"last share allowed", "9", "9", 5, 5, 5},
		{"last share capped", "9", "9", 5, 4, 4},
		{"prior loss", "7", "6", 3, 1, 1},
		{"share ceiling", "100", "10", 50, 9, 5},
		{"fractional", "11.14", "5.5", 17, 6, 6},
		{"indivisible share", "0.000000000000000001", "0.000000000000000001", 2, 1, 0},
		{"price gap", "0.000000000000000003", "0.000000000000000003", 9, 7, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := stakingtypes.Validator{Tokens: math.NewInt(tc.tokens), DelegatorShares: math.LegacyMustNewDecFromStr(tc.shares)}
			limit := math.LegacyMustNewDecFromStr(tc.limit)
			charged := cappedSlashShares(v, limit, math.NewInt(tc.due))
			require.False(t, charged.IsNegative())
			require.True(t, charged.LTE(limit))
			_, actual := v.RemoveDelShares(charged)
			require.Equal(t, tc.want, actual.Int64())
		})
	}
}

// Enumerate every representable redemption on small validators. The oracle
// uses only integer arithmetic and never inverts the validator exchange rate.
// With denominators <= 16, SDK decimal rounding cannot cross an integer.
func TestRedelegationCapAgainstExhaustiveRedemptions(t *testing.T) {
	for units := int64(1); units <= 16; units++ {
		for tokens := int64(1); tokens <= 20; tokens++ {
			v := stakingtypes.Validator{
				Tokens:          math.NewInt(tokens),
				DelegatorShares: math.LegacyNewDecWithPrec(units, math.LegacyPrecision),
			}
			for limit := int64(1); limit <= units; limit++ {
				ceiling := math.LegacyNewDecWithPrec(limit, math.LegacyPrecision)
				for due := int64(0); due <= tokens; due++ {
					var want int64
					for candidate := int64(0); candidate <= limit; candidate++ {
						if pay := tokens * candidate / units; pay <= due {
							want = pay
						}
					}
					shares := cappedSlashShares(v, ceiling, math.NewInt(due))
					if shares.IsNegative() || shares.GT(ceiling) || (due == 0 && !shares.IsZero()) {
						t.Fatalf("units=%d tokens=%d limit=%d due=%d invalid shares=%s", units, tokens, limit, due, shares)
					}
					_, burn := v.RemoveDelShares(shares)
					if burn.Int64() != want {
						t.Fatalf("units=%d tokens=%d limit=%d due=%d burned=%s want=%d", units, tokens, limit, due, burn, want)
					}
				}
			}
		}
	}
}
