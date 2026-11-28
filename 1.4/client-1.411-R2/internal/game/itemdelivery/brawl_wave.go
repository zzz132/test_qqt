package itemdelivery

const BrawlSupplyFlag uint32 = 0x80000000
const BrawlTransformMask uint32 = 0x23c9

func IsBrawlMap(id uint32) bool { return id >= 1001 && id <= 1026 || id == 4001 || id == 4002 }

func rollBrawlTransformations(quota []Count, seed, mapID uint32) []Count {
	result := make([]Count, 0, len(quota)+6)
	rng := newRandom(seed, mapID, "brawl-initial-transformations")
	counts := [7]int{}
	for _, c := range quota {
		if c.SceneID != 101 {
			result = append(result, c)
			continue
		}
		for n := 0; n < c.Quantity; n++ {
			counts[rng.bounded(7)]++
		}
	}
	for i, n := range counts {
		if n > 0 {
			result = append(result, Count{scopedTransformations[i], n})
		}
	}
	return result
}

// BrawlWave is replayed from admitted targets and positive landing results.
// Missing cells and authority changes never consume or reroll a group.
type BrawlWave struct {
	Enabled, Fixed                      bool
	Seed, Wave, ExtraBucket, FinishedAt uint32
	Held, Done                          uint8
	ExtraUsed                           int
	LastTripMS                          uint32
	ChoiceSlots                         [4]uint32
}

func NewBrawlWave(seed uint32, fixed bool) BrawlWave {
	return BrawlWave{Enabled: true, Fixed: fixed, Seed: seed, Wave: 1, ChoiceSlots: [4]uint32{0, 1, 1, 1}}
}
func BrawlGroup(scene uint32) int {
	if scene >= 101 && scene <= 115 && BrawlTransformMask&(1<<(scene-101)) != 0 {
		return 0
	}
	switch scene {
	case 23, 25, 27:
		return 1
	case 4, 5:
		return 2
	case 1, 2, 3:
		return 3
	}
	return -1
}
func BrawlChoice(seed, wave uint32, group int) uint32 {
	x := seed ^ wave*0x9e3779b9 ^ uint32(group)*0x85ebca6b
	x ^= x >> 16
	x *= 0x7feb352d
	x ^= x >> 15
	x *= 0x846ca68b
	x ^= x >> 16
	// Reject the incomplete tail before reduction, identically in C++.
	bound := uint32(3)
	if group == 2 {
		bound = 2
	}
	limit := (uint64(1) << 32) / uint64(bound) * uint64(bound)
	for uint64(x) >= limit {
		x = x*1664525 + 1013904223
	}
	switch group {
	case 1:
		return [...]uint32{27, 23, 25}[x%3]
	case 2:
		return [...]uint32{5, 4}[x%2]
	case 3:
		return [...]uint32{1, 2, 3}[x%3]
	}
	return 0
}
func (w BrawlWave) Available(group int, now uint32) bool {
	return w.Enabled && group >= 0 && group < 4 && (!w.Fixed || group != 0) &&
		uint64(now) >= uint64(w.Wave)*30000 && (w.Held|w.Done)&(1<<group) == 0
}
func (w BrawlWave) Extra(now uint32) int {
	used := 0
	if w.ExtraBucket == now/30000 {
		used = w.ExtraUsed
	}
	return max(0, OverflowPerPass(w.Seed, now/30000*30000)-used)
}
func (w *BrawlWave) Admit(scene, ordinal, now uint32) bool {
	if ordinal != 0 {
		if w.Extra(now) == 0 {
			return false
		}
		if w.ExtraBucket != now/30000 {
			w.ExtraBucket = now / 30000
			w.ExtraUsed = 0
		}
		w.ExtraUsed++
		return true
	}
	g := BrawlGroup(scene)
	if !w.Available(g, now) {
		return false
	}
	choiceSlot := w.Wave
	if w.Fixed {
		choiceSlot = w.ChoiceSlots[g]
	}
	if g > 0 && scene != BrawlChoice(w.Seed, choiceSlot, g) {
		return false
	}
	w.Held |= 1 << g
	return true
}
func (w *BrawlWave) Result(scene, ordinal, now uint32, created bool) {
	if ordinal != 0 {
		return
	}
	g := BrawlGroup(scene)
	if g < 0 {
		return
	}
	w.Held &^= 1 << g
	if w.Fixed {
		// Only a landed item earns its group a new draw for the next trip.
		if created {
			w.ChoiceSlots[g] = w.LastTripMS/30000 + 1
		}
		return
	}
	if created {
		w.Done |= 1 << g
		w.FinishedAt = max(w.FinishedAt, now)
	}
	if w.Done == 15 {
		w.Wave = max(w.Wave+1, w.FinishedAt/30000+1)
		w.Held = 0
		w.Done = 0
		w.FinishedAt = 0
	}
}
