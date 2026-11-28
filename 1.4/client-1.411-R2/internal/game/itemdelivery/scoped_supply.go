package itemdelivery

import (
	"crypto/sha256"
	"encoding/binary"

	"qqtang/internal/clientdata/sceneelement"
)

// The authored total is per entire map, after Boss/field quantity scaling.
// Each picked transformation is independent and equally likely. These are
// existing client constructors: panda, duck, king, demon, sword, crab, ghost.
var scopedTransformations = [...]uint32{109, 104, 108, 110, 101, 114, 107}

func HasScopedSupply(m Map) bool {
	return m.ID == 411 || m.Family == "snow" || m.Family == "field"
}

func IsScopedSupplyItem(m Map, id uint32) bool {
	return HasScopedSupply(m) && (sceneelement.IsTransformationPickup(sceneelement.ID(id)) || (m.ID == 411 && id == 24))
}

func ApplyScopedSupply(m Map, seed uint32, quota []Count) []Count {
	if !HasScopedSupply(m) {
		return quota
	}
	result := make([]Count, 0, len(quota)+8)
	for _, c := range quota {
		if !IsScopedSupplyItem(m, c.SceneID) {
			result = append(result, c)
		}
	}
	minimum, maximum := 3, 6
	if m.ID == 411 {
		minimum, maximum = 2, 3
	}
	next := newScopedSupplyRandom(seed, m.ID)
	counts := [7]int{}
	for n := minimum + int(scopedSupplyBounded(next, uint32(maximum-minimum+1))); n > 0; n-- {
		counts[scopedSupplyBounded(next, uint32(len(counts)))]++
	}
	for i, n := range counts {
		if n > 0 {
			result = append(result, Count{scopedTransformations[i], n})
		}
	}
	if m.ID == 411 {
		result = append(result, Count{24, 2 + int(scopedSupplyBounded(next, 2))})
	}
	return result
}

// Use a separate deterministic stream so changing this supply cannot perturb
// any unrelated map roll. SHA-256 words include zero, unlike a nonzero-state
// xorshift cycle. Every draw has its own counter and fixed domain.
func newScopedSupplyRandom(seed, mapID uint32) func() uint32 {
	var counter uint32
	return func() uint32 {
		var input [12]byte
		binary.BigEndian.PutUint32(input[0:4], seed)
		binary.BigEndian.PutUint32(input[4:8], mapID)
		binary.BigEndian.PutUint32(input[8:12], counter)
		counter++
		sum := sha256.Sum256(append([]byte("qqt-scoped-wall-supply/20261016\x00"), input[:]...))
		return binary.BigEndian.Uint32(sum[:4])
	}
}

// The accepted interval contains exactly floor(2^32/bound) copies of each
// residue. Reject the incomplete tail instead of biasing the seven choices.
func scopedSupplyBounded(next func() uint32, bound uint32) uint32 {
	if bound <= 1 {
		return 0
	}
	limit := (uint64(1) << 32) / uint64(bound) * uint64(bound)
	for {
		value := next()
		if uint64(value) < limit {
			return value % bound
		}
	}
}
