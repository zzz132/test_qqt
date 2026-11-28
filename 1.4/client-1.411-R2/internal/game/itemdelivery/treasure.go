package itemdelivery

// Reserve one of every rolled kind when space permits, then apportion the
// remaining cells by remaining quota (largest remainder). Seeded tie breaks
// prevent scene order from consistently depriving shoes or action pickups.
// The returned prefix is hidden; the suffix is the conserved bird reserve.
func splitTreasureQuota(quota []Count, capacity int, seed, mapID uint32) []uint32 {
	hidden := make([]int, len(quota))
	order := make([]int, len(quota))
	total := 0
	for i, q := range quota {
		order[i] = i
		total += q.Quantity
	}
	rng := newRandom(seed, mapID, "treasure-wall-split")
	for i := len(order) - 1; i > 0; i-- {
		j := int(rng.bounded(uint32(i + 1)))
		order[i], order[j] = order[j], order[i]
	}
	capacity = min(capacity, total)
	left := capacity
	for _, i := range order {
		if left == 0 {
			break
		}
		hidden[i] = 1
		left--
	}
	if left > 0 {
		remaining := total - len(quota)
		remainders := make([]int, len(quota))
		allocated := 0
		for i, q := range quota {
			product := (q.Quantity - 1) * left
			hidden[i] += product / remaining
			allocated += product / remaining
			remainders[i] = product % remaining
		}
		for n := left - allocated; n > 0; n-- {
			best := -1
			for _, i := range order {
				if hidden[i] < quota[i].Quantity && (best < 0 || remainders[i] > remainders[best]) {
					best = i
				}
			}
			hidden[best]++
			remainders[best] = -1
		}
	}
	result := make([]uint32, 0, total)
	for i, q := range quota {
		for n := 0; n < hidden[i]; n++ {
			result = append(result, q.SceneID)
		}
	}
	for i, q := range quota {
		for n := hidden[i]; n < q.Quantity; n++ {
			result = append(result, q.SceneID)
		}
	}
	return result
}
