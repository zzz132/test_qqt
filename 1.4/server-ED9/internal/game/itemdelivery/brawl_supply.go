package itemdelivery

// Opening quota is independent of room size, including solo practice.
func BrawlTotalRange(_ int) (int, int) { return 75, 97 }

// OverflowPerPass chooses the combined ordinary recycle + initial overflow
// budget. Recycled items have priority. This independent deterministic
// stream does not advance the native scene RNG; retries at the same scene time
// and restored hosts choose the same limit. Keep overflow_supply.h identical.
func OverflowPerPass(seed, sceneMS uint32) int {
	x := seed ^ sceneMS ^ 0x6f766572
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	return 1 + int(x&1)
}
