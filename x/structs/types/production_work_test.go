package types

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProductionWireVectors(t *testing.T) {
	for _, tc := range []struct {
		kind, step             uint32
		id, nonce, seed, proof string
	}{
		{1, 1, "5-31", "24258", "879ca5f58008ccc782e6622f45e9209601d09c65c20319b021a678460c77f005", "0000b42cf43edec03a788ba0f7dab46f73d3a14b4107846174d05e8f12eff837"},
		{2, 6, "5-32", "7933", "9524bace7104fc9bf3f80c50b81f41e014837d98c958b8696fd8f353222614ad", "0000d7da858bf518f33db1a8b2d464db65618514685baa1a44d806790aafd5f4"},
	} {
		j := &ProductionJob{Day: 20801, Step: tc.step, Version: 1, StartHeight: 321, Work: 65536, Header: make([]byte, 32)}
		for i := range j.Header {
			j.Header[i] = byte(i)
		}
		s := &ProductionSlot{StructId: tc.id, PlanetId: "2-9", Attempt: 1, Job: j}
		seed, err := ProductionChallenge("structs-test", "1-7", tc.kind, s)
		require.NoError(t, err)
		require.Equal(t, tc.seed, hex.EncodeToString(seed))
		j.Challenge = seed
		require.True(t, CheckProductionProof(j, tc.proof, tc.nonce))
		for _, bad := range []string{"", "-1", "+1", "0" + tc.nonce, " " + tc.nonce, tc.nonce + " ", "18446744073709551616", strings.Repeat("7", 500)} {
			require.False(t, CheckProductionProof(j, tc.proof, bad))
		}
		require.False(t, CheckProductionProof(j, strings.ToUpper(tc.proof), tc.nonce))
		require.False(t, CheckProductionProof(j, tc.proof[:63], tc.nonce))
		s.Attempt++
		replacement, err := ProductionChallenge("structs-test", "1-7", tc.kind, s)
		require.NoError(t, err)
		require.NotEqual(t, seed, replacement)
		j.Challenge = replacement
		require.False(t, CheckProductionProof(j, tc.proof, tc.nonce))
	}
	for _, n := range []uint64{0, 1<<53 + 1, math.MaxUint64} {
		var buf [40]byte
		sum := WorkDigest(&buf, n)
		j := &ProductionJob{Challenge: buf[:32], Work: 1}
		require.True(t, CheckProductionProof(j, hex.EncodeToString(sum[:]), strconv.FormatUint(n, 10)))
	}
	for _, id := range []string{"", "5-", "5-0", "5-01", "5-+1", "5-1/", "2-1", "5-18446744073709551616"} {
		require.False(t, IsCanonicalObjectID(id, ObjectType_struct))
	}
	require.True(t, IsCanonicalObjectID("5-18446744073709551615", ObjectType_struct))
}
