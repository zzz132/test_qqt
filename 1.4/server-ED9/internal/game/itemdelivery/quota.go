// Package itemdelivery owns the workbook's conserved per-round item quota.
// Physical delivery is performed by the paired native/server adapters, not
// inferred from the planner, timers or transport acknowledgements.
package itemdelivery

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"qqtang/internal/clientdata/sceneelement"
)

const Version = 2
const MaxDelayedItems = 64
const MaxBrawlDelayedItems = 128
const MaxDelayedPerPass = 32
const MaxCombinedPerPass = 64

// These are native scene IDs, not account inventory IDs. Transparent bubbles
// (4), red question marks (5), bananas (23), forks (24), glue (25), darts (27),
// transformations (115), rewards and objectives are never doubled.
func BossDoubles(sceneID uint32) bool {
	return sceneID == 1 || sceneID == 2 || sceneID == 3 || sceneID == 6 || sceneID == 7 || sceneID == 8
}

type Count struct {
	SceneID  uint32 `json:"scene_id"`
	Quantity int    `json:"quantity"`
}
type Range struct {
	SceneID uint32 `json:"scene_id"`
	Minimum int    `json:"minimum"`
	Maximum int    `json:"maximum"`
}
type Map struct {
	ID             uint32
	Family         string
	NativeRule     uint32
	Hash           [32]byte
	HiddenCapacity int
	BossAvailable  bool
	// BaseQuota is the already rolled ordinary configured pool for C10 maps
	// outside C7/C8/C9. Objectives are excluded and must stay on their own path.
	BaseQuota []Count
	// Zero retains the original policy. A doubled supply may reduce its quota
	// to the unchanged wall plus delayed-delivery capacity.
	QuantityMultiplier          int
	BrawlWithoutTransformations bool
}
type Options struct {
	ItemSeed     uint32
	Participants int
	BossActive   bool
}
type PendingItem struct {
	Ordinal uint32 `json:"ordinal"`
	SceneID uint32 `json:"scene_id"`
	DueMS   uint32 `json:"due_ms"`
}
type Plan struct {
	Version        int           `json:"version"`
	MapID          uint32        `json:"map_id"`
	MapHash        [32]byte      `json:"map_hash"`
	Seed           uint32        `json:"seed"`
	Boss           bool          `json:"boss"`
	Participants   int           `json:"participants"`
	HiddenCapacity int           `json:"hidden_capacity"`
	WorkbookCell   string        `json:"workbook_cell,omitempty"`
	Quota          []Count       `json:"quota"`
	Hidden         []Count       `json:"hidden"`
	Pending        []PendingItem `json:"pending"`
	// Digest binds checkpoints to the exact immutable authored plan.
	Digest [32]byte `json:"digest"`
}

// WorkbookRanges replaces only pig maps, native rule 4, and maps 212/216.
// Ordinary town maps retain their older 18..27 policy.
// C8's scene 101 range denotes the aggregate transformation count; Build
// distributes it over the seven existing scene constructors before splitting.
func WorkbookRanges(m Map) (string, []Range) {
	if m.ID == 212 || m.ID == 216 {
		return "C9", []Range{{1, 10, 10}, {2, 9, 10}, {3, 10, 10}, {6, 5, 5}, {7, 5, 5}, {8, 4, 5}, {25, 2, 2}, {23, 5, 5}, {4, 1, 2}}
	}
	if m.Family == "pig" && m.ID >= 901 && m.ID <= 923 {
		return "C7", []Range{{115, 2, 4}, {24, 1, 2}, {23, 2, 3}, {25, 1, 2}, {27, 2, 4}, {1, 8, 10}, {2, 8, 10}, {3, 8, 10}, {6, 2, 4}, {7, 2, 4}, {8, 2, 4}, {5, 1, 3}, {4, 1, 2}}
	}
	if m.NativeRule == 4 && ((m.ID >= 1001 && m.ID <= 1026) || m.ID == 4001 || m.ID == 4002) {
		return "C8", []Range{{1, 17, 23}, {2, 18, 23}, {3, 19, 25}, {6, 3, 3}, {7, 2, 2}, {8, 3, 3}, {25, 3, 3}, {23, 3, 3}, {27, 3, 3}, {5, 1, 3}, {4, 1, 3}, {101, 2, 3}}
	}
	return "", nil
}

// Build rolls each configured range exactly once and doubles six stat types
// for an admitted Boss, then applies final scoped supplies (including the
// 3..7 maximum-stat totals) before splitting. The
// hidden subset is seeded sampling without replacement; native wall placement
// still uses the original map's ItemSeed coordinate shuffle.
func Build(m Map, o Options) (Plan, error) {
	if m.ID == 0 || o.ItemSeed == 0 || o.Participants < 1 || o.Participants > 8 || m.HiddenCapacity < 0 || m.HiddenCapacity > 195 {
		return Plan{}, fmt.Errorf("invalid map, seed, participants or hidden capacity")
	}
	multiplier := m.QuantityMultiplier
	if multiplier == 0 {
		multiplier = 1
	}
	if multiplier != 1 && multiplier != 2 {
		return Plan{}, fmt.Errorf("unsupported item quantity multiplier %d", multiplier)
	}
	if o.BossActive && (!m.BossAvailable || o.Participants >= 6) {
		return Plan{}, fmt.Errorf("Boss requires an eligible map and at most five participants")
	}
	cell, ranges := WorkbookRanges(m)
	desert := m.NativeRule == 1 && m.Family == "desert" && UsesDesertRecycling(m.ID, o.BossActive)
	if desert && !o.BossActive {
		cell = "desert-pvp"
	}
	if m.NativeRule == 5 && !o.BossActive {
		cell = "treasure"
	}
	if cell == "" && !o.BossActive {
		return Plan{}, fmt.Errorf("map %d is outside workbook C7-C10 scope", m.ID)
	}
	if (cell == "C7" || cell == "C9") && m.NativeRule != 1 {
		return Plan{}, fmt.Errorf("workbook map %d has unexpected native rule %d", m.ID, m.NativeRule)
	}
	random := newRandom(o.ItemSeed, m.ID, "quota/"+cell)
	quota := append([]Count(nil), m.BaseQuota...)
	if cell == "desert-pvp" {
		quota = rollDesertPVP(m, o.ItemSeed)
	}
	if len(ranges) != 0 {
		quota = nil
		for _, r := range ranges {
			quantity := r.Minimum + int(random.bounded(uint32(r.Maximum-r.Minimum+1)))
			if quantity > 0 {
				quota = append(quota, Count{r.SceneID, quantity})
			}
		}
	}
	if cell == "C8" && !m.BrawlWithoutTransformations {
		quota = rollBrawlTransformations(quota, o.ItemSeed, m.ID)
	}
	seen := map[uint32]bool{}
	total := 0
	for i := range quota {
		count := &quota[i]
		if !sceneelement.IsClientID(count.SceneID) || count.SceneID >= 150 || count.Quantity <= 0 || count.Quantity > 32767 || seen[count.SceneID] {
			return Plan{}, fmt.Errorf("invalid or duplicate scene quota %d/%d", count.SceneID, count.Quantity)
		}
		seen[count.SceneID] = true
		if o.BossActive && BossDoubles(count.SceneID) {
			if count.Quantity > 32767/2 {
				return Plan{}, fmt.Errorf("doubled scene %d exceeds int16", count.SceneID)
			}
			count.Quantity *= 2
		}
		if count.Quantity > 32767/multiplier {
			return Plan{}, fmt.Errorf("scaled scene %d exceeds int16", count.SceneID)
		}
		count.Quantity *= multiplier
		total += count.Quantity
	}
	quota = ApplyScopedSupply(m, o.ItemSeed, quota)
	quota = applyBossMaxStatSupply(m, o, quota)
	quota = applyBossForkSupply(m, o, quota)
	quota = applyBossTransformations(m, o, quota)
	if desert && o.BossActive {
		quota = applyDesertBossSupply(m, o.ItemSeed, quota)
	}
	if cell == "C8" && m.BrawlWithoutTransformations {
		quota = slices.DeleteFunc(quota, func(count Count) bool { return isTransformation(count.SceneID) })
	}
	total = 0
	for _, count := range quota {
		total += count.Quantity
	}
	delayedLimit := MaxDelayedItems
	if cell == "C8" {
		delayedLimit = MaxBrawlDelayedItems
	}
	if total-m.HiddenCapacity > delayedLimit {
		if multiplier == 1 {
			return Plan{}, fmt.Errorf("map %d quota %d minus hidden capacity %d exceeds %d delayed items", m.ID, total, m.HiddenCapacity, delayedLimit)
		}
		// Preserve proportions with integer largest-remainder allocation. Only
		// the explicitly enlarged supply permits this capacity reduction.
		capacity := m.HiddenCapacity + MaxDelayedItems
		protected := 0
		for _, count := range quota {
			if isFixedSupplyItem(m, o, count.SceneID) {
				protected += count.Quantity
			}
		}
		if protected > capacity {
			return Plan{}, fmt.Errorf("map %d cannot fit its fixed item supply", m.ID)
		}
		allocated := 0
		remainders := make([]int, len(quota))
		for i := range quota {
			if isFixedSupplyItem(m, o, quota[i].SceneID) {
				remainders[i] = -1
			} else {
				product := quota[i].Quantity * (capacity - protected)
				quota[i].Quantity, remainders[i] = product/(total-protected), product%(total-protected)
			}
			allocated += quota[i].Quantity
		}
		for allocated < capacity {
			best := 0
			for i := range remainders {
				if remainders[i] > remainders[best] {
					best = i
				}
			}
			quota[best].Quantity++
			remainders[best] = -1
			allocated++
		}
		kept := quota[:0]
		for _, count := range quota {
			if count.Quantity > 0 {
				kept = append(kept, count)
			}
		}
		quota, total = kept, capacity
	}
	sort.Slice(quota, func(i, j int) bool { return quota[i].SceneID < quota[j].SceneID })
	expanded := make([]uint32, 0, total)
	for _, count := range quota {
		for n := 0; n < count.Quantity; n++ {
			expanded = append(expanded, count.SceneID)
		}
	}
	splitRandom := newRandom(o.ItemSeed, m.ID, "split/"+cell)
	for i := len(expanded) - 1; i > 0; i-- {
		j := int(splitRandom.bounded(uint32(i + 1)))
		expanded[i], expanded[j] = expanded[j], expanded[i]
	}
	// Reserve real walls for every initial BOSS transformation. Randomizing the
	// whole quota before splitting used to defer even all of them to the bird.
	if hasBossTransformations(m, o) || cell == "C8" && !m.BrawlWithoutTransformations {
		reserved := make([]uint32, 0, 3)
		rest := make([]uint32, 0, len(expanded))
		for _, id := range expanded {
			if isTransformation(id) {
				reserved = append(reserved, id)
			} else {
				rest = append(rest, id)
			}
		}
		if len(reserved) > m.HiddenCapacity {
			return Plan{}, fmt.Errorf("map %d cannot hide its initial transformations", m.ID)
		}
		expanded = append(reserved, rest...)
	}
	hiddenCount := m.HiddenCapacity
	if hiddenCount > total {
		hiddenCount = total
	}
	if cell == "treasure" {
		expanded = splitTreasureQuota(quota, hiddenCount, o.ItemSeed, m.ID)
	}
	hidden := map[uint32]int{}
	for _, id := range expanded[:hiddenCount] {
		hidden[id]++
	}
	p := Plan{Version: Version, MapID: m.ID, MapHash: m.Hash, Seed: o.ItemSeed, Boss: o.BossActive, Participants: o.Participants, HiddenCapacity: m.HiddenCapacity, WorkbookCell: cell, Quota: quota}
	for _, count := range quota {
		if hidden[count.SceneID] > 0 {
			p.Hidden = append(p.Hidden, Count{count.SceneID, hidden[count.SceneID]})
		}
	}
	// GAME_BEGIN.Items expands its quantity table in scene order. Retain that
	// order and the native 0x4522F0 RNG so every transport/practice/replay path
	// assigns the same ordinal and due time without a second random roll.
	pending := append([]uint32(nil), expanded[hiddenCount:]...)
	sort.Slice(pending, func(i, j int) bool { return pending[i] < pending[j] })
	p.Pending = ExpandPending(o.ItemSeed, pending)
	p.Digest = planDigest(p)
	return p, p.Validate()
}

// ExpandPending mirrors Client 0x5E2975. No map occupancy is inferred here.
func ExpandPending(seed uint32, scenes []uint32) []PendingItem {
	result := make([]PendingItem, 0, len(scenes))
	for i, id := range scenes {
		first := seed*0x41c64e6d + 0x3039
		second := first*0x41c64e6d + 0x3039
		seed = second*0x41c64e6d + 0x3039
		draw := (((first>>16)%0x800)<<10^((second>>16)%0x400))<<10 ^ ((seed >> 16) % 0x400)
		result = append(result, PendingItem{uint32(i + 1), id, (6 + draw%10) * 10000})
	}
	return result
}

func planDigest(p Plan) [32]byte {
	p.Digest = [32]byte{}
	data, _ := json.Marshal(p)
	return sha256.Sum256(data)
}
func (p Plan) Validate() error {
	limit := MaxDelayedItems
	if p.WorkbookCell == "C8" && IsBrawlMap(p.MapID) {
		limit = MaxBrawlDelayedItems
	}
	if p.Version != Version || p.MapID == 0 || p.Seed == 0 || p.Participants < 1 || p.Participants > 8 || (p.Boss && p.Participants >= 6) || p.HiddenCapacity < 0 || p.HiddenCapacity > 195 || len(p.Pending) > limit || p.Digest != planDigest(p) {
		return fmt.Errorf("invalid plan identity, version, digest or pending capacity")
	}
	left := map[uint32]int{}
	for _, count := range p.Quota {
		if !sceneelement.IsClientID(count.SceneID) || count.SceneID >= 150 || count.Quantity <= 0 || count.Quantity > 32767 || left[count.SceneID] != 0 {
			return fmt.Errorf("invalid plan quota")
		}
		left[count.SceneID] = count.Quantity
	}
	hiddenSeen := map[uint32]bool{}
	hiddenTotal := 0
	for _, count := range p.Hidden {
		if count.Quantity <= 0 || hiddenSeen[count.SceneID] {
			return fmt.Errorf("invalid hidden quantity")
		}
		hiddenSeen[count.SceneID] = true
		hiddenTotal += count.Quantity
		left[count.SceneID] -= count.Quantity
	}
	if hiddenTotal > p.HiddenCapacity {
		return fmt.Errorf("hidden quantity exceeds map grid")
	}
	for i, item := range p.Pending {
		validTime := item.DueMS >= 60000 && item.DueMS <= 150000 && item.DueMS%10000 == 0
		if p.WorkbookCell == "box" {
			validTime = IsBoxMap(p.MapID) && !p.Boss && len(p.Hidden) == 0 && validBoxScene(item.SceneID) && item.DueMS <= 220000 && item.DueMS%1000 == 0
		}
		if item.Ordinal != uint32(i+1) || !validTime {
			return fmt.Errorf("invalid delayed identity or schedule")
		}
		left[item.SceneID]--
	}
	for _, quantity := range left {
		if quantity != 0 {
			return fmt.Errorf("quota is not conserved per scene")
		}
	}
	return nil
}

type random struct{ state uint32 }

func newRandom(seed, mapID uint32, domain string) *random {
	data := make([]byte, 8)
	binary.BigEndian.PutUint32(data, seed)
	binary.BigEndian.PutUint32(data[4:], mapID)
	sum := sha256.Sum256(append(append([]byte("qqt-workbook-item-delivery/v1\x00"), data...), []byte(domain)...))
	state := binary.BigEndian.Uint32(sum[:4])
	if state == 0 {
		state = 0x6d2b79f5
	}
	return &random{state}
}
func (r *random) next() uint32 {
	r.state ^= r.state << 13
	r.state ^= r.state >> 17
	r.state ^= r.state << 5
	return r.state
}
func (r *random) bounded(bound uint32) uint32 {
	if bound <= 1 {
		return 0
	}
	limit := uint64(1) << 32
	limit = limit / uint64(bound) * uint64(bound)
	for {
		value := r.next()
		if uint64(value) < limit {
			return value % bound
		}
	}
}
