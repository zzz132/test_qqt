package itemdelivery

import "slices"

const DesertSupplyFlag uint32 = 1 << 30

// The desert uses the ordinary transformation constructors. Its replacement
// pool excludes the sword-hat and crab slots.
const desertTransformMask uint32 = 1<<3 | 1<<6 | 1<<7 | 1<<8 | 1<<9 | 1<<14

func UsesDesertRecycling(mapID uint32, boss bool) bool {
	if boss {
		return mapID == 310 || mapID == 311
	}
	return mapID >= 301 && mapID <= 329
}

var desertPVPRanges = [...]Range{
	{1, 16, 25}, {2, 17, 23}, {3, 19, 25},
	{6, 5, 8}, {7, 4, 6}, {8, 4, 7},
	{25, 2, 3}, {23, 2, 3}, {27, 1, 3},
	{101, 1, 3}, {5, 1, 3}, {4, 1, 2},
}

func rollDesertPVP(m Map, seed uint32) []Count {
	rng := newRandom(seed, m.ID, "desert-pvp")
	counts := make([]Count, len(desertPVPRanges))
	total, minimum := 0, 0
	for i, r := range desertPVPRanges {
		count := r.Minimum + int(rng.bounded(uint32(r.Maximum-r.Minimum+1)))
		counts[i] = Count{r.SceneID, count}
		total += count
		minimum += r.Minimum
	}
	// Preserve the specialist items first. On the smallest boards only the
	// three basic attributes can fall below their requested minimum.
	for _, group := range [][2]int{{0, 3}, {3, len(counts)}} {
		for total > max(minimum, m.HiddenCapacity) {
			largest := -1
			for i := group[0]; i < group[1]; i++ {
				if counts[i].Quantity > desertPVPRanges[i].Minimum && (largest < 0 || counts[i].Quantity > counts[largest].Quantity) {
					largest = i
				}
			}
			if largest < 0 {
				break
			}
			counts[largest].Quantity--
			total--
		}
	}
	if total > m.HiddenCapacity {
		const basicMinimum = 16 + 17 + 19
		basic := m.HiddenCapacity - (minimum - basicMinimum)
		counts[0].Quantity = (basic*16 + basicMinimum/2) / basicMinimum
		counts[2].Quantity = (basic*19 + basicMinimum/2) / basicMinimum
		counts[1].Quantity = basic - counts[0].Quantity - counts[2].Quantity
	}
	transformations := counts[9].Quantity
	counts = slices.Delete(counts, 9, 10)
	var kinds []uint32
	for scene := uint32(101); scene <= 115; scene++ {
		if desertTransformMask&(1<<(scene-101)) != 0 {
			kinds = append(kinds, scene)
		}
	}
	for range transformations {
		scene := kinds[rng.bounded(uint32(len(kinds)))]
		i := slices.IndexFunc(counts, func(c Count) bool { return c.SceneID == scene })
		if i < 0 {
			counts = append(counts, Count{scene, 1})
		} else {
			counts[i].Quantity++
		}
	}
	return counts
}

func applyDesertBossSupply(m Map, seed uint32, quota []Count) []Count {
	quota = slices.DeleteFunc(quota, func(c Count) bool { return isMaxStatScene(c.SceneID) })
	rng := newRandom(seed, m.ID, "desert-prince-supply")
	for id := uint32(6); id <= 8; id++ {
		quota = append(quota, Count{id, 5 + int(rng.bounded(3))})
	}
	darts := 1 + int(rng.bounded(2))
	if i := slices.IndexFunc(quota, func(c Count) bool { return c.SceneID == 27 }); i >= 0 {
		quota[i].Quantity += darts
	} else {
		quota = append(quota, Count{27, darts})
	}
	total := 0
	for _, c := range quota {
		total += c.Quantity
	}
	for total > m.HiddenCapacity {
		largest := -1
		for i, c := range quota {
			if c.SceneID <= 3 && c.Quantity > 1 && (largest < 0 || c.Quantity > quota[largest].Quantity) {
				largest = i
			}
		}
		if largest < 0 {
			break
		}
		quota[largest].Quantity--
		total--
	}
	return quota
}
