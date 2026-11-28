package match

import (
	"fmt"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/protocol/game"
)

// CompetitiveSceneRewards is one player's server-side settlement projection
// of native battlefield reward objects. It deliberately excludes rule-owned
// objectives such as treasure gems and ordinary temporary props.
type CompetitiveSceneRewards struct {
	Money      uint32
	Experience uint32
}

type competitiveRewardPickupKey struct {
	PlayerID   uint16
	ClientTime uint32
	ItemID     uint32
	PosX       uint16
	PosY       uint16
}

func addRewardValue(current, delta uint32) (uint32, error) {
	if ^uint32(0)-current < delta {
		return 0, fmt.Errorf("competitive scene reward counter overflow: %d + %d", current, delta)
	}
	return current + delta, nil
}

// RecordBossSceneDrops validates concrete NOTIFY_NPC_DROPITEM output against
// the registered BOSS_INFO.NormalItems inventory. The native arbitrator owns
// random subset selection and positions; the server owns inventory limits.
func (battle *CompetitiveBattle) RecordBossSceneDrops(objectID uint16, itemIDs []uint32) error {
	if battle == nil {
		return fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.bossVictoryGrace {
		// Drops already in flight when the lethal event was committed belong to
		// the scene we just cleared. They cannot repopulate settlement fallback.
		return nil
	}
	remaining, registered := battle.bossSceneItems[objectID]
	if !registered {
		return fmt.Errorf("competitive Boss %d has no registered scene-item inventory", objectID)
	}
	wanted := make(map[uint32]uint32, len(itemIDs))
	for _, itemID := range itemIDs {
		if itemID == 0 {
			return fmt.Errorf("competitive Boss %d attempted to drop item ID zero", objectID)
		}
		wanted[itemID]++
	}
	for itemID, quantity := range wanted {
		if remaining[itemID] < quantity {
			return fmt.Errorf("competitive Boss %d drop item %d count %d exceeds remaining inventory %d", objectID, itemID, quantity, remaining[itemID])
		}
	}
	for itemID, quantity := range wanted {
		remaining[itemID] -= quantity
		if _, proven := sceneelement.NativeReward(sceneelement.ID(itemID)); proven || sceneelement.IsPermanentInventoryPickup(itemID) {
			battle.droppedSceneItems[itemID] += quantity
			battle.observeRewardFallbackDropLocked(itemID)
		}
	}
	return nil
}

// RecordBossDeathDrops validates the QQT_GAME_ITEM array embedded in the
// native NOTIFY_PLAYER_DIE for a Boss. The lethal rule callback may emit
// remaining NormalItems and OutfitItems entries and recycle up to ten units
// of each native base attribute as SceneID 1/2/3. Transport validation is
// intentionally permissive about omitted inventory entries; it rejects only
// items or quantities that exceed the advertised source pools.
func (battle *CompetitiveBattle) RecordBossDeathDrops(objectID uint16, itemIDs []uint32) error {
	if battle == nil {
		return fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.recordBossDeathDropsLocked(objectID, itemIDs)
}

func (battle *CompetitiveBattle) recordBossDeathDropsLocked(objectID uint16, itemIDs []uint32) error {
	if alive, registered := battle.bossAlive[objectID]; !registered {
		return fmt.Errorf("competitive Boss %d is not a registered objective", objectID)
	} else if !alive {
		// The same native event can be observed on fast and reliable transports.
		// Once RecordBossDeath committed it, the second copy is idempotent.
		return nil
	}
	normalRemaining := battle.bossSceneItems[objectID]
	deathRemaining := battle.bossDeathItems[objectID]
	wanted := make(map[uint32]uint32, len(itemIDs))
	for _, itemID := range itemIDs {
		if itemID == 0 {
			return fmt.Errorf("competitive Boss %d attempted to drop item ID zero on death", objectID)
		}
		if wanted[itemID] == ^uint32(0) {
			return fmt.Errorf("competitive Boss %d death item %d count overflows", objectID, itemID)
		}
		wanted[itemID]++
	}
	for itemID, quantity := range wanted {
		if itemID >= 1 && itemID <= 3 {
			if quantity > 10 {
				return fmt.Errorf("competitive Boss %d recycled base item %d count %d exceeds native limit 10", objectID, itemID, quantity)
			}
			continue
		}
		available := normalRemaining[itemID]
		// The native event may include both unspent normal inventory and
		// death-only inventory. Extra hit-trial points are discarded below.
		if ^uint32(0)-available < deathRemaining[itemID] {
			return fmt.Errorf("competitive Boss %d death item %d inventory overflows", objectID, itemID)
		}
		available += deathRemaining[itemID]
		if available < quantity {
			return fmt.Errorf("competitive Boss %d death item %d count %d exceeds remaining inventory %d", objectID, itemID, quantity, available)
		}
	}
	for itemID, quantity := range wanted {
		if itemID >= 1 && itemID <= 3 {
			continue
		}
		_, fixedDeathPoints := deathRemaining[itemID]
		if itemID == uint32(sceneelement.Experience100) && fixedDeathPoints {
			deathUsed := quantity
			if deathUsed > deathRemaining[itemID] {
				deathUsed = deathRemaining[itemID]
			}
			deathRemaining[itemID] -= deathUsed
			normalRemaining[itemID] -= quantity - deathUsed
			battle.droppedSceneItems[itemID] += deathUsed
			continue
		}
		normalUsed := quantity
		if normalUsed > normalRemaining[itemID] {
			normalUsed = normalRemaining[itemID]
		}
		if normalUsed != 0 {
			normalRemaining[itemID] -= normalUsed
		}
		if deathUsed := quantity - normalUsed; deathUsed != 0 {
			deathRemaining[itemID] -= deathUsed
		}
		if _, proven := sceneelement.NativeReward(sceneelement.ID(itemID)); proven || sceneelement.IsPermanentInventoryPickup(itemID) {
			battle.droppedSceneItems[itemID] += quantity
			battle.observeRewardFallbackDropLocked(itemID)
		}
	}
	return nil
}

// RecordCompetitiveBossDeathEvent accounts the lethal scene list and the Boss
// victory as one transaction. On victory, old scene inventory is retired
// before the death-list inventory becomes the only pickup source during grace.
func (battle *CompetitiveBattle) RecordCompetitiveBossDeathEvent(objectID uint16, clientTime uint32, itemIDs []uint32) (CompetitiveResolution, error) {
	if battle == nil {
		return CompetitiveResolution{}, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.recordCompetitiveBossDeathEventLocked(objectID, clientTime, itemIDs)
}

func (battle *CompetitiveBattle) recordCompetitiveBossDeathEventLocked(objectID uint16, clientTime uint32, itemIDs []uint32) (CompetitiveResolution, error) {
	if alive, registered := battle.bossAlive[objectID]; !registered {
		return CompetitiveResolution{}, fmt.Errorf("competitive Boss %d is not a registered objective", objectID)
	} else if !alive {
		return battle.resolution(false), nil
	}
	fixedDeathPoints := battle.bossDeathItems[objectID][uint32(sceneelement.Experience100)]
	if battle.bossID == GoldenPrinceID {
		if err := battle.validateGoldenPrinceDeathLocked(objectID, itemIDs); err != nil {
			return CompetitiveResolution{}, err
		}
	} else if battle.bossID == jiePrinceID {
		if err := battle.validateJiePrinceDeathLocked(objectID, itemIDs); err != nil {
			return CompetitiveResolution{}, err
		}
	} else if err := battle.recordBossDeathDropsLocked(objectID, itemIDs); err != nil {
		return CompetitiveResolution{}, err
	}
	resolution, err := battle.recordBossDeathLocked(objectID)
	if err != nil || !resolution.NewlyConcluded {
		return resolution, err
	}
	for itemID := range battle.initialSceneItems {
		delete(battle.initialSceneItems, itemID)
	}
	for itemID := range battle.droppedSceneItems {
		delete(battle.droppedSceneItems, itemID)
	}
	battle.bossVictoryClientTime = clientTime
	battle.rewardFallbackSince = make(map[uint32]time.Time)
	battle.bossVictoryItems = make(map[uint32]uint32)
	battle.bossVictoryItemPickups = make(map[uint32]uint32)
	for _, itemID := range itemIDs {
		if itemID == uint32(sceneelement.Experience100) && fixedDeathPoints != 0 &&
			battle.bossVictoryItems[itemID] >= fixedDeathPoints {
			continue
		}
		battle.bossVictoryItems[itemID]++
		reward, proven := sceneelement.NativeReward(sceneelement.ID(itemID))
		if itemID < 1 || itemID > 3 {
			if (proven && reward.Kind != sceneelement.RewardTreasureScore) || sceneelement.IsPermanentInventoryPickup(itemID) {
				battle.droppedSceneItems[itemID]++
				battle.observeRewardFallbackDropLocked(itemID)
			}
		}
	}
	return resolution, nil
}

// RecordBossVictoryScenePickup accounts a post-clear pickup that has no
// settlement-specific handler. The death event's item list is the complete
// scene whitelist for the victory grace; older objects and excess copies are
// ignored.
func (battle *CompetitiveBattle) RecordBossVictoryScenePickup(playerID uint16, clientTime, itemID uint32, posX, posY uint16) (bool, error) {
	if battle == nil {
		return false, fmt.Errorf("competitive battle is nil")
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.pickupCaps[playerID].Blocks(itemID) {
		return false, nil
	}
	if battle.bossVictoryItems == nil {
		return true, nil
	}
	if _, ok := battle.participantByID[playerID]; !ok {
		return false, fmt.Errorf("Boss-victory scene pickup player %d is not a participant", playerID)
	}
	if !battle.bossVictoryGrace || !battle.alive[playerID] {
		return false, nil
	}
	key := competitiveRewardPickupKey{
		PlayerID: playerID, ClientTime: clientTime, ItemID: itemID, PosX: posX, PosY: posY,
	}
	if _, duplicate := battle.rewardPickups[key]; duplicate {
		return false, nil
	}
	if int32(clientTime-battle.bossVictoryClientTime) < 0 ||
		battle.bossVictoryItemPickups[itemID] >= battle.bossVictoryItems[itemID] {
		return false, nil
	}
	battle.bossVictoryItemPickups[itemID]++
	if battle.droppedSceneItems[itemID] > 0 {
		battle.droppedSceneItems[itemID]--
	}
	battle.rewardPickups[key] = struct{}{}
	return true, nil
}

// RecordBossPermanentItemPickup records a normal account item collected from
// the bounded BOSS_INFO.OutfitItems pool. The native arbitrator owns object
// creation, collision, and the final pickup notification; the server only
// deduplicates that notification and persists the resulting ITEM_INFO at
// settlement. A permanent item not present in this match's Boss inventory is
// ignored here so ordinary map props cannot be misclassified as Boss loot.
func (battle *CompetitiveBattle) RecordBossPermanentItemPickup(playerID uint16, clientTime, itemID uint32, posX, posY uint16) (bool, error) {
	if battle == nil {
		return false, fmt.Errorf("competitive battle is nil")
	}
	if !sceneelement.IsPermanentInventoryPickup(itemID) {
		return false, fmt.Errorf("scene item %d is not a native permanent inventory pickup", itemID)
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if _, ok := battle.participantByID[playerID]; !ok {
		return false, fmt.Errorf("Boss-reward player %d is not a participant", playerID)
	}
	if (battle.concluded && !battle.bossVictoryGrace) || !battle.alive[playerID] {
		return false, fmt.Errorf("Boss-reward player %d is not active", playerID)
	}
	if authoreditems.IsTigerArmor(itemID) && !battle.princeEquipmentPickupCellLocked(itemID, posX, posY) {
		return false, nil
	}
	key := competitiveRewardPickupKey{
		PlayerID: playerID, ClientTime: clientTime, ItemID: itemID, PosX: posX, PosY: posY,
	}
	if _, duplicate := battle.rewardPickups[key]; duplicate {
		return false, nil
	}
	victoryInventory := battle.bossVictoryGrace && battle.bossVictoryItems != nil
	isGeneralOrder := battle.bossID == jiePrinceID && itemID == game.GeneralOrderItemID
	if isGeneralOrder && (!victoryInventory || battle.jiePrince == nil || battle.jiePrince.claimedOrders[playerID]) {
		return false, nil
	}
	if victoryInventory {
		if int32(clientTime-battle.bossVictoryClientTime) < 0 ||
			battle.bossVictoryItemPickups[itemID] >= battle.bossVictoryItems[itemID] {
			return false, nil
		}
	} else if battle.bossSceneItemCapacity[itemID] == 0 {
		return false, nil
	} else if battle.bossSceneItemPickups[itemID] >= battle.bossSceneItemCapacity[itemID] {
		return false, fmt.Errorf("Boss-reward item %d exceeds BOSS_INFO inventory %d", itemID, battle.bossSceneItemCapacity[itemID])
	}
	if battle.collectedItems[playerID] == nil {
		battle.collectedItems[playerID] = make(map[uint32]uint32)
	}
	if battle.rewardAvailability[playerID].Allows(time.Now()) {
		battle.collectedItems[playerID][itemID]++
	}
	if victoryInventory {
		battle.bossVictoryItemPickups[itemID]++
		if isGeneralOrder {
			battle.jiePrince.claimedOrders[playerID] = true
		}
	} else {
		battle.bossSceneItemPickups[itemID]++
	}
	if battle.droppedSceneItems[itemID] > 0 {
		battle.droppedSceneItems[itemID]--
	}
	battle.rewardPickups[key] = struct{}{}
	return true, nil
}

// RecordNativeSceneReward records a source-proven currency or experience
// pickup. The item must still exist in GAME_BEGIN.NewItems or in the bounded
// aggregate BOSS_INFO NormalItems/OutfitItems inventory. A native 0x116B or
// lethal 0x0FA7 announcement is
// useful evidence that an object reached the scene, but it is not an ordering
// prerequisite: the final client can author/drop/collect through different
// fast and reliable paths, and the server must not deadlock a valid pickup by
// guessing which one arrives first. The request and notification share an
// event key, so receiving both cannot duplicate the settlement reward.
func (battle *CompetitiveBattle) RecordNativeSceneReward(playerID uint16, clientTime, itemID uint32, posX, posY uint16) (bool, error) {
	if battle == nil {
		return false, fmt.Errorf("competitive battle is nil")
	}
	definition, ok := sceneelement.NativeReward(sceneelement.ID(itemID))
	if !ok {
		return false, fmt.Errorf("scene item %d has no proven native settlement reward", itemID)
	}
	if definition.Kind == sceneelement.RewardTreasureScore {
		return false, fmt.Errorf("scene item %d is a treasure objective, not a settlement reward", itemID)
	}

	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.teamCoinsDirect && definition.Kind == sceneelement.RewardMatchSugar {
		// Includes reliable, fast and replay/snapshot callers of this sink.
		// Direct currency never consumes a client-supplied pickup identity.
		return false, nil
	}
	if _, ok = battle.participantByID[playerID]; !ok {
		return false, fmt.Errorf("scene-reward player %d is not a participant", playerID)
	}
	if (battle.concluded && !battle.bossVictoryGrace) || !battle.alive[playerID] {
		return false, fmt.Errorf("scene-reward player %d is not active", playerID)
	}
	key := competitiveRewardPickupKey{
		PlayerID: playerID, ClientTime: clientTime, ItemID: itemID, PosX: posX, PosY: posY,
	}
	if _, duplicate := battle.rewardPickups[key]; duplicate {
		return false, nil
	}
	victoryInventory := battle.bossVictoryGrace && battle.bossVictoryItems != nil
	fromVictoryInventory := false
	fromInitialScene := false
	fromBossInventory := false
	if victoryInventory {
		if int32(clientTime-battle.bossVictoryClientTime) < 0 ||
			battle.bossVictoryItemPickups[itemID] >= battle.bossVictoryItems[itemID] {
			return false, nil
		}
		fromVictoryInventory = true
	} else {
		fromInitialScene = battle.initialSceneItems[itemID] > 0
		fromBossInventory = battle.bossSceneItemPickups[itemID] < battle.bossSceneItemCapacity[itemID]
		if !fromInitialScene && !fromBossInventory {
			return false, fmt.Errorf("scene-reward item %d exceeds initialized and BOSS_INFO inventory", itemID)
		}
	}
	// Deny before consuming provenance, dedup identities or scene totals.
	if battle.pickupCaps[playerID].Blocks(itemID) {
		return false, nil
	}
	rewards := battle.sceneRewards[playerID]
	switch definition.Kind {
	case sceneelement.RewardMatchSugar:
		next, err := addRewardValue(rewards.Money, definition.Value)
		if err != nil {
			return false, fmt.Errorf("scene-reward money for player %d: %w", playerID, err)
		}
		rewards.Money = next
	case sceneelement.RewardCompetitiveExperience:
		next, err := addRewardValue(rewards.Experience, definition.Value)
		if err != nil {
			return false, fmt.Errorf("scene-reward experience for player %d: %w", playerID, err)
		}
		rewards.Experience = next
	default:
		return false, fmt.Errorf("scene item %d has unsupported reward kind %d", itemID, definition.Kind)
	}
	// Consume provenance only after every accounting check succeeds. An
	// overflow or unsupported definition must leave the scene object available
	// for a valid retry rather than partially committing the transaction.
	if fromInitialScene {
		battle.initialSceneItems[itemID]--
	} else if fromVictoryInventory {
		battle.bossVictoryItemPickups[itemID]++
		// This counter is diagnostic landing state only. A missing or reordered
		// 0x116B must not block the bounded BOSS_INFO-backed pickup above.
		if battle.droppedSceneItems[itemID] > 0 {
			battle.droppedSceneItems[itemID]--
		}
	} else {
		battle.bossSceneItemPickups[itemID]++
		// This counter is diagnostic landing state only. A missing or reordered
		// 0x116B must not block the bounded BOSS_INFO-backed pickup above.
		if battle.droppedSceneItems[itemID] > 0 {
			battle.droppedSceneItems[itemID]--
		}
	}
	if !battle.rewardAvailability[playerID].Allows(time.Now()) {
		// Retain the established currency rules; only EXP and account-item
		// entitlement is governed by observability. Provenance is consumed.
		rewards.Experience = battle.sceneRewards[playerID].Experience
	}
	battle.sceneRewards[playerID] = rewards
	battle.rewardPickups[key] = struct{}{}
	return true, nil
}

// SceneRewards returns a defensive per-player snapshot for the single
// authoritative settlement transaction.
func (battle *CompetitiveBattle) SceneRewards() map[uint16]CompetitiveSceneRewards {
	if battle == nil {
		return nil
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	result := make(map[uint16]CompetitiveSceneRewards, len(battle.sceneRewards))
	for playerID, rewards := range battle.sceneRewards {
		if battle.teamCoinsDirect {
			rewards.Money = 0
		}
		result[playerID] = rewards
	}
	return result
}

// CollectedBossItems returns a defensive per-player snapshot of permanent
// BOSS_INFO items accepted from the original client's pickup authority.
func (battle *CompetitiveBattle) CollectedBossItems() map[uint16]map[uint32]uint32 {
	if battle == nil {
		return nil
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return cloneCollectedBossItems(battle.collectedItems)
}

// CollectedBossItemsForSettlement returns the permanent Boss items that will
// be persisted. Some native client versions consume a final OutfitItems
// object locally without sending NotifyPlayerGetItem. A single-player Boss
// victory has no ownership ambiguity, so award the remaining permanent items
// that the server already confirmed as dropped. Multiplayer rounds remain
// event-driven because the server cannot infer which participant collected an
// unreported object.
func (battle *CompetitiveBattle) CollectedBossItemsForSettlement() map[uint16]map[uint32]uint32 {
	if battle == nil {
		return nil
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	result := cloneCollectedBossItems(battle.collectedItems)
	if battle.objective != CompetitiveObjectiveBoss || !battle.concluded || battle.winnerTeamID == 0 || len(battle.participants) != 1 {
		return result
	}
	playerID := battle.participants[0].PlayerID
	if result[playerID] == nil {
		result[playerID] = make(map[uint32]uint32)
	}
	if battle.rewardFallbackEnd.IsZero() {
		battle.rewardFallbackEnd = time.Now()
	}
	for itemID, quantity := range battle.droppedSceneItems {
		// The prince's authored drops have an explicit reliable pickup bridge;
		// unlike legacy items, leaving one on the floor must not grant ownership.
		if quantity == 0 || !sceneelement.IsPermanentInventoryPickup(itemID) || authoreditems.IsTigerArmor(itemID) {
			continue
		}
		if availability := battle.rewardAvailability[playerID]; availability != nil {
			start, end := battle.rewardFallbackSince[itemID], battle.rewardFallbackEnd
			// A legacy unreported pickup is safe only if its entire possible
			// acquisition interval was observable. Never refill a hidden gap.
			if start.IsZero() || !availability.Allows(end) || availability.Duration(start, end) != end.Sub(start) {
				continue
			}
		}
		current := result[playerID][itemID]
		if ^uint32(0)-current < quantity {
			result[playerID][itemID] = ^uint32(0)
			continue
		}
		result[playerID][itemID] = current + quantity
	}
	return result
}

func cloneCollectedBossItems(source map[uint16]map[uint32]uint32) map[uint16]map[uint32]uint32 {
	result := make(map[uint16]map[uint32]uint32, len(source))
	for playerID, items := range source {
		cloned := make(map[uint32]uint32, len(items))
		for itemID, quantity := range items {
			cloned[itemID] = quantity
		}
		result[playerID] = cloned
	}
	return result
}

// Battle mutex is held; keep the oldest possible acquisition time for each
// still-unreported item. Final-victory inventory resets this together with the
// original droppedSceneItems pool.
func (battle *CompetitiveBattle) observeRewardFallbackDropLocked(itemID uint32) {
	if battle.rewardAvailability == nil || !sceneelement.IsPermanentInventoryPickup(itemID) {
		return
	}
	if battle.rewardFallbackSince == nil {
		battle.rewardFallbackSince = make(map[uint32]time.Time)
	}
	if battle.rewardFallbackSince[itemID].IsZero() {
		battle.rewardFallbackSince[itemID] = time.Now()
	}
}
