package types_test

import (
	"math"
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"structs/x/structs/types"
)

func TestProviderPricingExactUnits(t *testing.T) {
	for _, tc := range []struct {
		unit, capacity, duration uint64
		price                    int64
		want                     string
	}{
		{0, 1000000, 50000, 1, "50000000000"},
		{1, 1000000, 50000, 1, "50000000000"},
		{1000000, 1000000, 50000, 1, "50000"},
		{1000000, 3000000, 50000, 5, "750000"},
		{7, 21, 5, 0, "0"},
		{math.MaxUint64, math.MaxUint64, math.MaxUint64, 2, "36893488147419103230"},
		{3, math.MaxUint64, 3, 1, "18446744073709551615"},
	} {
		p := types.Provider{Rate: sdk.NewInt64Coin("ualpha", tc.price), RateCapacity: tc.unit}
		coin, err := p.Quote(tc.capacity, tc.duration)
		require.NoError(t, err)
		require.Equal(t, "ualpha", coin.Denom)
		require.Equal(t, tc.want, coin.Amount.String())
		require.Equal(t, tc.want, p.ServiceCost(tc.capacity, tc.duration).String())
		require.True(t, p.ServiceCost(0, tc.duration).IsZero())
	}

	for _, rate := range []int64{0, 3} {
		p := types.Provider{Rate: sdk.NewInt64Coin("ualpha", rate), RateCapacity: 1000}
		for _, capacity := range []uint64{0, 1, 999, 1001, 1500, math.MaxUint64} {
			_, err := p.Quote(capacity, 1000)
			require.ErrorContains(t, err, "not_rate_capacity_multiple")
		}
	}
	huge := sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 255))
	p := types.Provider{Rate: sdk.NewCoin("ualpha", huge), RateCapacity: 1000}
	coin, err := p.Quote(1000, 1)
	require.NoError(t, err)
	require.True(t, huge.Equal(coin.Amount))
	_, err = p.Quote(1000, 2)
	require.ErrorContains(t, err, "collateral_overflow")
}

func TestProviderPricingBounds(t *testing.T) {
	p := types.Provider{RateCapacity: 1000}
	require.NoError(t, p.SetCapacityRange(1500, 2500)) // only 2000 is purchasable
	before := p
	require.ErrorContains(t, p.SetCapacityMinimum(2001), "no_whole_increment_in_range")
	require.ErrorContains(t, p.SetCapacityMaximum(1999), "no_whole_increment_in_range")
	require.ErrorContains(t, p.SetCapacityRange(1, 999), "no_whole_increment_in_range")
	require.Equal(t, before, p)
	require.NoError(t, p.SetCapacityRange(2000, 2000))
	p.RateCapacity = math.MaxUint64
	require.NoError(t, p.SetCapacityRange(math.MaxUint64, math.MaxUint64))
	p.RateCapacity = 2
	require.Error(t, p.SetCapacityRange(math.MaxUint64, math.MaxUint64))
	require.NoError(t, p.SetCapacityRange(math.MaxUint64-1, math.MaxUint64))
}
