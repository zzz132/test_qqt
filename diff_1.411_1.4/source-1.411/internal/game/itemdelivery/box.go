package itemdelivery

import (
	"fmt"
	"sort"
)

const BoxLiveLimit = 7

func IsBoxMap(id uint32) bool { return id >= 1401 && id <= 1409 }

// BoxRanges counts ground pickups, not uses granted by each pickup, native
// fire/ice/bounce boxes, or account inventory items. Scene 2/1 use art 802/801
// under native rule 8. Star glove art 807 (scene 7) is not in this six-item pool.
func BoxRanges() []Range {
	return []Range{{2, 6, 9}, {1, 5, 8}, {27, 3, 5}, {25, 4, 7}, {23, 4, 6}, {115, 2, 4}}
}

func BoxTotalRange(players int) (int, int) {
	if players < 2 {
		players = 2
	}
	if players > 8 {
		players = 8
	}
	if players <= 4 {
		return 8 + (players-2)*3, 14 + (players-2)*4
	}
	return 14 + (players-4)*10/4, 22 + ((players-4)*17+3)/4
}

// BuildBox retains the map unchanged: the entire conserved budget is staged
// onto native free cells rather than being embedded in walls at round start.
func BuildBox(m Map, o Options) (Plan, error) {
	if !IsBoxMap(m.ID) || m.NativeRule != 8 || o.BossActive || o.ItemSeed == 0 || o.Participants < 1 || o.Participants > 8 || m.HiddenCapacity < 0 || m.HiddenCapacity > 195 {
		return Plan{}, fmt.Errorf("invalid box pickup plan")
	}
	rng := newRandom(o.ItemSeed, m.ID, "box-pickups/v1")
	var quota []Count
	total := 0
	for _, r := range BoxRanges() {
		n := r.Minimum + int(rng.bounded(uint32(r.Maximum-r.Minimum+1)))
		quota = append(quota, Count{r.SceneID, n})
		total += n
	}
	if o.Participants < 8 {
		lo, hi := BoxTotalRange(o.Participants)
		target := lo + int(rng.bounded(uint32(hi-lo+1)))
		// Largest remainders preserve the six rolled proportions and exact total.
		type remainder struct{ index, value int }
		fractions := make([]remainder, len(quota))
		// Retain at least one of each type even in a two-player round.
		allocated := len(quota)
		weightTotal := total - len(quota)
		for i := range quota {
			product := (quota[i].Quantity - 1) * (target - len(quota))
			quota[i].Quantity = 1 + product/weightTotal
			allocated += quota[i].Quantity - 1
			fractions[i] = remainder{i, product % weightTotal}
		}
		sort.SliceStable(fractions, func(i, j int) bool { return fractions[i].value > fractions[j].value })
		for i := 0; i < target-allocated; i++ {
			quota[fractions[i].index].Quantity++
		}
	}
	sort.Slice(quota, func(i, j int) bool { return quota[i].SceneID < quota[j].SceneID })
	var scenes []uint32
	for _, c := range quota {
		for n := 0; n < c.Quantity; n++ {
			scenes = append(scenes, c.SceneID)
		}
	}
	p := Plan{Version: Version, MapID: m.ID, MapHash: m.Hash, Seed: o.ItemSeed, Participants: o.Participants,
		HiddenCapacity: m.HiddenCapacity, WorkbookCell: "box", Quota: quota, Pending: ExpandBoxPending(o.ItemSeed, scenes)}
	p.Digest = planDigest(p)
	return p, p.Validate()
}

// ExpandBoxPending is also implemented by box_pickup_schedule.h. GAME_BEGIN
// carries scene-sorted quantities; both peers deterministically shuffle once.
// A small opening batch precedes slow supply. Most supply becomes due after
// 120s, ending at 220s to leave landing time within the unchanged 240s round.
func ExpandBoxPending(seed uint32, scenes []uint32) []PendingItem {
	pool := append([]uint32(nil), scenes...)
	sort.Slice(pool, func(i, j int) bool { return pool[i] < pool[j] })
	state := seed ^ 0xb08b1e55
	if state == 0 {
		state = 0x6d2b79f5
	}
	for i := len(pool) - 1; i > 0; i-- {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		j := int(state % uint32(i+1))
		pool[i], pool[j] = pool[j], pool[i]
	}
	opening := 2
	if len(pool) > 14 {
		opening = 3
	}
	early := len(pool) / 4
	if early < opening+1 {
		early = opening + 1
	}
	result := make([]PendingItem, len(pool))
	for i, scene := range pool {
		var due uint32
		if i >= opening && i < early {
			due = uint32(30+(i-opening)*80/max(1, early-opening-1)) * 1000
		}
		if i >= early {
			due = uint32(120+(i-early)*100/max(1, len(pool)-early-1)) * 1000
		}
		result[i] = PendingItem{uint32(i + 1), scene, due}
	}
	return result
}

func validBoxScene(id uint32) bool {
	for _, r := range BoxRanges() {
		if r.SceneID == id {
			return true
		}
	}
	return false
}
