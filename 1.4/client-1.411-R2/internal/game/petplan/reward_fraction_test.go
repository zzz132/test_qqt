package petplan

import (
	"math"
	"math/big"
	"testing"
)

func TestPetAdditiveWideArithmeticAndOneFifth(t *testing.T) {
	for _, base := range []uint32{0, 1, 3, 100, math.MaxUint32} {
		for _, bps := range []int64{math.MinInt64, -20000, -15000, -5000, 0, 2500, 7500, math.MaxInt64} {
			for _, doubled := range []bool{false, true} {
				for _, remainder := range []uint32{0, 9999} {
					bonus := big.NewInt(bps)
					if doubled {
						bonus.Add(bonus, big.NewInt(10000))
					}
					if bonus.Cmp(big.NewInt(-10000)) < 0 {
						bonus.SetInt64(-10000)
					}
					if bonus.Cmp(big.NewInt(math.MaxInt64-10000)) > 0 {
						bonus.SetInt64(math.MaxInt64 - 10000)
					}
					factor := new(big.Int).Add(bonus, big.NewInt(10000))
					wide := new(big.Int).Mul(new(big.Int).SetUint64(uint64(base)), factor)
					wide.Add(wide, new(big.Int).SetUint64(uint64(remainder)))
					quotient, rest := new(big.Int), new(big.Int)
					quotient.QuoRem(wide, big.NewInt(10000), rest)
					want := uint32(math.MaxUint32)
					if quotient.Cmp(new(big.Int).SetUint64(math.MaxUint32)) <= 0 {
						want = uint32(quotient.Uint64())
					}
					got, r := RewardWithRemainder(base, bps, doubled, remainder)
					if got != want || r != uint32(rest.Uint64()) {
						t.Fatalf("base=%d bps=%d double=%t rem=%d: got %d/%d want %d/%d", base, bps, doubled, remainder, got, r, want, rest.Uint64())
					}
				}
			}
		}
	}
	if EffectiveCodexBasisPoints("亲密", 7500) != 1500 || EffectiveCodexBasisPoints("材料", 7500) != 7500 {
		t.Fatal("wrong one-fifth target")
	}
}
