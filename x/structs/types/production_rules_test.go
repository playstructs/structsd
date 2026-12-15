package types

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProductionRulesLimits(t *testing.T) {
	legacy := DefaultParams()
	legacy.Production = nil
	require.NoError(t, legacy.Validate())
	require.Equal(t, DefaultProductionRules(), legacy.Production.WithDefaults())
	for _, bad := range []ProductionRules{
		{}, {0, 60, 3, 6}, {1<<44 + 1, 60, 3, 6}, {1, 0, 3, 6},
		{1, 60, 0, 6}, {1, 60, 3, 0}, {1, 60, 256, 6}, {1, 60, 3, 256},
	} {
		p := DefaultParams()
		p.Production = &bad
		require.Error(t, p.Validate())
	}
	for _, seconds := range []uint32{1, 60, 3600, 86400} {
		rules := DefaultProductionRules()
		rules.WindowSeconds = seconds
		at := time.Unix(int64(seconds)*20, 0)
		before, err := rules.WindowIndex(at.Add(-time.Nanosecond))
		require.NoError(t, err)
		after, err := rules.WindowIndex(at)
		require.NoError(t, err)
		require.Equal(t, uint64(19), before)
		require.Equal(t, uint64(20), after)
		require.False(t, rules.ValidWindow(math.MaxUint64))
		require.True(t, rules.ValidWindow(after))
	}
}
