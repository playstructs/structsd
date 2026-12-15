package types

import (
	"encoding/hex"
	"math"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkWireFormat(t *testing.T) {
	o := &WorkOpening{StartHeight: 321, Header: make([]byte, 32)}
	for i := range o.Header {
		o.Header[i] = byte(i)
	}
	s := Struct{Id: "5-31", Owner: "1-7", Type: 14, BuildOpening: o}
	p := Planet{Id: "2-9", RaidOpening: o}
	build := s.BuildChallenge("structs-test")
	raid := p.RaidChallenge("structs-test", "9-7")
	require.Equal(t, "c38d81bccb89948cfa9edb848d8dfdaa45aba95c7781c2aacac638293c9d5abd", hex.EncodeToString(build))
	require.Equal(t, "de356aaeba5a939d6c166370a32bd22d8fe14e87ad821f71e896947eb0f7e2c4", hex.EncodeToString(raid))
	const proof = "00036ceb6027a97bc2faa166675044372caa5634c0ce5b4df7664af84ae03e70"
	const nonce = "18446744073709551615"
	require.True(t, CheckWorkProof(raid, 16, proof, nonce))
	require.False(t, CheckWorkProof(raid, 0, proof, nonce))
	require.False(t, CheckWorkProof(raid, 16, proof[:63]+"1", nonce))
	require.NotEqual(t, build, s.BuildChallenge("other"))
	s.Type++
	require.NotEqual(t, build, s.BuildChallenge("structs-test"))
	require.NotEqual(t, raid, p.RaidChallenge("structs-test", "9-8"))
	o.Header[31]++
	require.NotEqual(t, raid, p.RaidChallenge("structs-test", "9-7"))
	o.Header = o.Header[:31]
	require.Nil(t, p.RaidChallenge("structs-test", "9-7"))
	for _, w := range []uint64{16, 1 << 31, ProductionWork, math.MaxUint64} {
		limit := uint64(math.MaxUint64) / w
		require.True(t, ScoreMeetsWork(limit, w))
		require.False(t, ScoreMeetsWork(limit+1, w))
	}
	require.False(t, ScoreMeetsWork(0, 0))
}

func TestTimedTargets(t *testing.T) {
	require.Equal(t, 31, OpeningBits)
	for _, v := range [][3]uint64{{0, 100, 25}, {100, 99, 25}, {1, 1, 25}, {1, 2, 25}, {1, 500, 1}, {1, 500, 0}} {
		_, w := TimedTarget(v[0], v[1], v[2])
		require.Zero(t, w)
	}
	for i, age := range []uint64{93, 95, 97, 99, 101} {
		b, w := TimedTarget(1, age+1, 160)
		require.Equal(t, uint32(31-i), b)
		require.Equal(t, uint64(1)<<b, w)
	}
	catalog := CreateStructTypeGenesis()
	require.Len(t, catalog, 22)
	for _, s := range catalog {
		r := s.BuildDifficulty
		h := FirstLegalHeight(100, r)
		// Independent linear reference at both edges of the gate.
		for _, height := range []uint64{h - 1, h, 100 + r - 1, 100 + r} {
			a := workPower(height-100, 252)
			p := big.NewInt(1)
			m := new(big.Int).SetUint64(r)
			want := uint32(256)
			for want > 4 && p.Mul(p, m).Cmp(a) <= 0 {
				want--
			}
			got, w := TimedTarget(100, height, r)
			require.Equal(t, want, got, s.Type)
			require.Equal(t, height >= h, w > 0, s.Type)
			if w > 0 {
				require.Equal(t, uint64(1)<<want, w)
			}
		}
	}
	require.Zero(t, FirstLegalHeight(math.MaxUint64, 160))
	require.Equal(t, uint64(30744573456), uint64(math.MaxUint64)/ProductionWork)
}

func BenchmarkTimedTarget(b *testing.B) {
	for b.Loop() {
		TimedTarget(1, 1499, 3600)
	}
}

func TestRaidBalance(t *testing.T) {
	catalog := CreateStructTypeGenesis()
	require.Equal(t, uint64(160), catalog[CommandStructTypeId-1].BuildDifficulty)
	require.Equal(t, uint64(5), catalog[7].PrimaryWeaponCharge)
	require.Equal(t, uint64(305), catalog[7].BuildDifficulty)
	for _, tc := range [][2]uint64{
		{0, 0}, {24, 0}, {25, 25}, {26, 25}, {29, 28}, {212, 165},
		{224, 174}, {225, 175}, {226, 176}, {275, 225}, {math.MaxUint64, math.MaxUint64 - 50},
	} {
		require.Equal(t, tc[1], RaidRange(tc[0]))
	}
	// Earliest possible restoration is age 98 including the five-block sweep.
	require.Equal(t, uint64(99), FirstLegalHeight(1+StructSweepDelay, CommandBuildRange))
	require.Equal(t, uint64(97), FirstLegalHeight(1, RaidRange(212)))
	require.Equal(t, uint64(102), FirstLegalHeight(1, RaidRange(225)))
}

func BenchmarkWorkDigest(b *testing.B) {
	var input [40]byte
	var nonce uint64
	for b.Loop() {
		WorkDigest(&input, nonce)
		nonce++
	}
	b.ReportMetric(float64(nonce)/b.Elapsed().Seconds()/1e6, "MH/s")
}
