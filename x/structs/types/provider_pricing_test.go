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

func TestProviderImportArithmetic(t *testing.T) {
	p := types.Provider{Id: "10-1", Rate: sdk.NewInt64Coin("ualpha", 1), DurationMinimum: 1, DurationMaximum: 100,
		ProviderCancellationPenalty: sdkmath.LegacyOneDec(), ConsumerCancellationPenalty: sdkmath.LegacyZeroDec()}
	a := types.Agreement{Id: "11-1", ProviderId: p.Id, Capacity: 1, StartBlock: 1, EndBlock: 3}
	for _, tc := range []struct {
		name   string
		mutate func(*types.Provider, *types.Agreement, *types.Agreement)
	}{
		{"duplicate", func(_ *types.Provider, a, b *types.Agreement) { b.Id = a.Id }},
		{"empty", func(_ *types.Provider, a, _ *types.Agreement) { a.Id = "" }},
		{"inverted", func(_ *types.Provider, a, _ *types.Agreement) { a.StartBlock = 4 }},
		{"zero term", func(_ *types.Provider, a, _ *types.Agreement) { a.StartBlock = 3 }},
		{"unreachable", func(_ *types.Provider, a, _ *types.Agreement) { a.EndBlock = math.MaxInt64 + 1 }},
		{"load overflow", func(_ *types.Provider, a, _ *types.Agreement) { a.Capacity = math.MaxUint64 }},
		{"provider penalty", func(p *types.Provider, _, _ *types.Agreement) {
			p.ProviderCancellationPenalty = sdkmath.LegacyNewDec(2)
		}},
		{"consumer penalty", func(p *types.Provider, _, _ *types.Agreement) {
			p.ConsumerCancellationPenalty = sdkmath.LegacyNewDec(-1)
		}},
		{"reserve precision", func(p *types.Provider, _, _ *types.Agreement) { p.CollateralReserve = "1.0000000000000000001" }},
		{"negative reserve", func(p *types.Provider, _, _ *types.Agreement) { p.CollateralReserve = "-2.000000000000000000" }},
		{"pending amount", func(p *types.Provider, _, _ *types.Agreement) { p.PendingEarnings = "-3" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gs := types.GenesisState{ProviderList: []types.Provider{p}, AgreementList: []types.Agreement{a, a}}
			gs.AgreementList[1].Id = "11-2"
			require.NoError(t, gs.ValidateProviderPricing())
			tc.mutate(&gs.ProviderList[0], &gs.AgreementList[0], &gs.AgreementList[1])
			require.Error(t, gs.ValidateProviderPricing())
		})
	}
	// Two quotes fit individually but their sum cannot be represented.
	p.Rate.Amount = sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 254))
	_, _, err := p.ReserveAtCheckpoint([]types.Agreement{a, a}, 1, 1)
	require.ErrorContains(t, err, "overflow")
	// The agreement fits, but a legacy checkpoint covers one extra block.
	p.Rate.Amount = sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 255))
	a.EndBlock = 2
	_, _, err = p.ReserveAtCheckpoint([]types.Agreement{a}, 0, 1)
	require.ErrorContains(t, err, "collateral_overflow")
	p.Rate.Amount = sdkmath.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), 254))
	_, _, err = p.ReserveAtCheckpoint([]types.Agreement{a, a}, 0, 1)
	require.ErrorContains(t, err, "collateral_overflow")
	maximum := sdkmath.NewIntFromBigInt(new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)))
	limit := sdkmath.LegacyNewDecFromInt(maximum)
	p.CollateralReserve = limit.String()
	_, _, err = p.Accounting()
	require.NoError(t, err)
	p.PendingEarnings = "1"
	_, _, err = p.Accounting()
	require.Error(t, err)
	p.PendingEarnings = ""
	p.CollateralReserve = maximum.String() + ".000000000000000001"
	_, _, err = p.Accounting()
	require.Error(t, err)
	_, err = types.AddReserve(limit, sdkmath.LegacySmallestDec())
	require.Error(t, err)
}
