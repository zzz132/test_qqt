package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	MarriageProposalItemID    uint16 = 9020 // 水晶之恋：原始物品说明为“求婚必备道具”。
	MarriageRingItemFirst     uint16 = 9021 // RingID 9021: 水晶戒指
	MarriageRingItemLast      uint16 = 9026 // RingID 9026: 永恒爱神之戒
	MarriageTextMaximum              = 200
	MarriageInitialLevel      uint16 = 1
	MarriageInitialLevelValue uint32 = 350
	MarriageMaximumLevel      uint16 = 14
	MarriageMaximumLoyalty    uint32 = 21000
	MarriageProposalLifetime         = 10 * time.Minute
)

// Cumulative intimacy needed to open levels 2 through 14. At an assumed
// 90-second competitive round, a couple earning the base 1/2/3 intimacy
// per loss/draw/win reaches level 14 after roughly 525/262.5/175 hours. Rings
// and love cards increase intimacy by design, so they can shorten that time.
// The intermediate thresholds preserve the prior curve at 1.75x scale.
var marriageLevelThresholds = [...]uint32{
	0, 350, 875, 1575, 2450, 3500, 4900, 6475, 8225, 10150, 12250, 14700, 17500, MarriageMaximumLoyalty,
}

func marriageLevelForLoyalty(loyalty uint32) uint16 {
	level := MarriageInitialLevel
	for next := uint16(2); next <= MarriageMaximumLevel; next++ {
		if loyalty < marriageLevelThresholds[next-1] {
			break
		}
		level = next
	}
	return level
}

func marriageLevelValue(level uint16) uint32 {
	if level < MarriageInitialLevel {
		level = MarriageInitialLevel
	}
	if level >= MarriageMaximumLevel {
		return MarriageMaximumLoyalty
	}
	return marriageLevelThresholds[level]
}

// Marriage is the authoritative relation shared by exactly two local players.
// Nicknames are projections from local_players rather than duplicated state.
type Marriage struct {
	ID             uint32
	UIN            uint32
	SpouseUIN      uint32
	Nickname       string
	SpouseNickname string
	MarriedUnix    uint32
	Loyalty        uint32
	Level          uint16
	LevelValue     uint32
	LoveWord       string
	RingID         uint32
}

type MarriageProposal struct {
	ProposerUIN      uint32
	TargetUIN        uint32
	ProposerNickname string
	TargetNickname   string
	Message          string
	CreatedUnix      uint32
}

func (store *PlayerStore) projectMarriage(ctx context.Context, uin uint32, profile *game.PlayerProfile) error {
	return projectMarriageFrom(ctx, store.db, uin, profile)
}

func projectMarriageFrom(ctx context.Context, db *sql.DB, uin uint32, profile *game.PlayerProfile) error {
	if profile == nil {
		return fmt.Errorf("profile is nil")
	}
	var spouseUIN uint32
	err := db.QueryRowContext(ctx, `SELECT other.uin
		FROM marriage_members self
		JOIN marriage_members other ON other.marriage_id = self.marriage_id AND other.uin <> self.uin
		WHERE self.uin = ?`, uin).Scan(&spouseUIN)
	if errors.Is(err, sql.ErrNoRows) {
		profile.SpouseUIN = 0
		return nil
	}
	if err != nil {
		return fmt.Errorf("load spouse projection for UIN %d: %w", uin, err)
	}
	profile.SpouseUIN = spouseUIN
	return nil
}

func (store *PlayerStore) LoadMarriage(ctx context.Context, uin uint32) (Marriage, error) {
	if store == nil || store.db == nil || uin == 0 {
		return Marriage{}, ErrMarriageNotFound
	}
	marriage, err := loadMarriageQuery(ctx, store.db, uin)
	if err != nil {
		return Marriage{}, err
	}
	// The stored selection survives expiry for renewal, but the profile and
	// marriage panel must not project an expired ring as still worn.
	ringID, err := store.EquippedMarriageRing(ctx, uin)
	if err != nil {
		return Marriage{}, err
	}
	marriage.RingID = uint32(ringID)
	return marriage, nil
}

// bestOwnedMarriageRing returns the strongest ring this married player still
// owns. Rings are durable decorations, so owning one is enough for the native
// marriage panel to display it. Only the holder's own inventory is consulted.
func bestOwnedMarriageRing(ctx context.Context, queryer marriageQueryer, uin uint32) (uint32, error) {
	return bestOwnedMarriageRingAt(ctx, queryer, uin, time.Now())
}

func bestOwnedMarriageRingAt(ctx context.Context, queryer marriageQueryer, uin uint32, at time.Time) (uint32, error) {
	var itemID uint32
	err := queryer.QueryRowContext(ctx, `SELECT COALESCE(MAX(inventory.item_id), 0)
		FROM player_inventory inventory
		JOIN marriage_members member ON member.uin = inventory.uin
		WHERE inventory.uin = ? AND inventory.item_id BETWEEN ? AND ?
		  AND inventory.quantity > 0 AND inventory.available_period <> 0
		  AND (inventory.buy_time = 0 OR inventory.available_period = ?
		       OR inventory.buy_time + inventory.available_period > ?)`,
		uin, MarriageRingItemFirst, MarriageRingItemLast,
		game.LocalPermanentAvailablePeriod, at.Unix()).Scan(&itemID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("resolve owned marriage ring for UIN %d: %w", uin, err)
	}
	return itemID, nil
}

// SynchronizeMarriageRing validates this player's selected ring before
// projecting it into MarriageInfo.RingID. The original client directly
// formats this wire value as ring%d.img, and its object archive contains
// ring9021.img through ring9026.img, so the wire value is the commodity ID.
func (store *PlayerStore) SynchronizeMarriageRing(ctx context.Context, uin uint32) (Marriage, error) {
	if store == nil || store.db == nil || uin == 0 {
		return Marriage{}, ErrMarriageNotFound
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, fmt.Errorf("begin synchronize marriage ring: %w", err)
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil {
		return Marriage{}, err
	}
	ringID := marriage.RingID
	kept := false
	if ringID != 0 {
		var owned int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_inventory
			WHERE uin = ? AND item_id = ? AND quantity > 0 AND available_period <> 0
			  AND (buy_time = 0 OR available_period = ? OR buy_time + available_period > ?)`,
			uin, ringID, game.LocalPermanentAvailablePeriod, time.Now().Unix()).Scan(&owned); err != nil {
			return Marriage{}, fmt.Errorf("resolve marriage %d ring inventory: %w", marriage.ID, err)
		}
		kept = owned > 0
	}
	if !kept {
		// Either nothing was ever selected or the selected ring left the
		// backpack. Wear the best ring still owned instead of showing the
		// client's "我要戒指" placeholder on a paid item.
		owned, ownedErr := bestOwnedMarriageRing(ctx, tx, uin)
		if ownedErr != nil {
			return Marriage{}, ownedErr
		}
		ringID = owned
	}
	if marriage.RingID != ringID {
		if _, err := tx.ExecContext(ctx, `UPDATE marriage_members SET ring_id = ? WHERE marriage_id = ? AND uin = ?`, ringID, marriage.ID, uin); err != nil {
			return Marriage{}, fmt.Errorf("update marriage %d ring: %w", marriage.ID, err)
		}
		marriage.RingID = ringID
	}
	if err := tx.Commit(); err != nil {
		return Marriage{}, fmt.Errorf("commit marriage ring synchronization: %w", err)
	}
	return marriage, nil
}

type marriageQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// playerGenderTx reads the durable gender byte, the field the official
// marriage rules compare before a proposal may be created.
func playerGenderTx(ctx context.Context, tx *sql.Tx, uin uint32) (byte, error) {
	var profileJSON string
	if err := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin = ?`, uin).Scan(&profileJSON); err != nil {
		return 0, fmt.Errorf("load profile for UIN %d: %w", uin, err)
	}
	var profile game.PlayerProfile
	if err := decodeProfileJSON(profileJSON, &profile); err != nil {
		return 0, fmt.Errorf("decode profile for UIN %d: %w", uin, err)
	}
	return profile.Gender, nil
}

func loadMarriageQuery(ctx context.Context, queryer marriageQueryer, uin uint32) (Marriage, error) {
	var result Marriage
	var ownProfileJSON, spouseProfileJSON string
	err := queryer.QueryRowContext(ctx, `SELECT m.marriage_id, self.uin, other.uin,
		m.married_unix, self.loyalty, self.level, self.level_value, m.love_word, self.ring_id,
		self_player.profile_json, spouse_player.profile_json
		FROM marriage_members self
		JOIN marriage_members other ON other.marriage_id = self.marriage_id AND other.uin <> self.uin
		JOIN marriages m ON m.marriage_id = self.marriage_id
		JOIN local_players self_player ON self_player.uin = self.uin
		JOIN local_players spouse_player ON spouse_player.uin = other.uin
		WHERE self.uin = ?`, uin).Scan(
		&result.ID, &result.UIN, &result.SpouseUIN, &result.MarriedUnix,
		&result.Loyalty, &result.Level, &result.LevelValue, &result.LoveWord, &result.RingID,
		&ownProfileJSON, &spouseProfileJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Marriage{}, ErrMarriageNotFound
	}
	if err != nil {
		return Marriage{}, fmt.Errorf("load marriage for UIN %d: %w", uin, err)
	}
	var own, spouse game.PlayerProfile
	if err := decodeProfileJSON(ownProfileJSON, &own); err != nil {
		return Marriage{}, fmt.Errorf("decode marriage member UIN %d: %w", uin, err)
	}
	if err := decodeProfileJSON(spouseProfileJSON, &spouse); err != nil {
		return Marriage{}, fmt.Errorf("decode marriage spouse UIN %d: %w", result.SpouseUIN, err)
	}
	result.Nickname = own.Nickname
	result.SpouseNickname = spouse.Nickname
	return result, nil
}

func (store *PlayerStore) CreateMarriageProposal(ctx context.Context, proposerUIN, targetUIN uint32, message string) (MarriageProposal, error) {
	message = strings.TrimSpace(message)
	if proposerUIN == 0 || targetUIN == 0 || proposerUIN == targetUIN {
		return MarriageProposal{}, fmt.Errorf("marriage proposal requires two different non-zero UINs")
	}
	if err := validateKinText("marriage proposal", message, MarriageTextMaximum, true); err != nil {
		return MarriageProposal{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return MarriageProposal{}, fmt.Errorf("begin marriage proposal: %w", err)
	}
	defer tx.Rollback()
	if err := requirePlayerTx(ctx, tx, proposerUIN); err != nil {
		return MarriageProposal{}, err
	}
	if err := requirePlayerTx(ctx, tx, targetUIN); err != nil {
		return MarriageProposal{}, err
	}
	// The official rules require two single players of different gender.
	proposerGender, err := playerGenderTx(ctx, tx, proposerUIN)
	if err != nil {
		return MarriageProposal{}, err
	}
	targetGender, err := playerGenderTx(ctx, tx, targetUIN)
	if err != nil {
		return MarriageProposal{}, err
	}
	if proposerGender == targetGender {
		return MarriageProposal{}, ErrMarriageSameGender
	}
	if qualified, err := hasActiveInventoryItemTx(ctx, tx, proposerUIN, MarriageProposalItemID); err != nil {
		return MarriageProposal{}, err
	} else if !qualified {
		return MarriageProposal{}, ErrMarriageProposalItemMissing
	}
	var occupied int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM marriage_members WHERE uin IN (?, ?)`, proposerUIN, targetUIN).Scan(&occupied); err != nil {
		return MarriageProposal{}, fmt.Errorf("check marriage members: %w", err)
	}
	if occupied != 0 {
		return MarriageProposal{}, ErrMarriageAlreadyExists
	}
	now := uint32(time.Now().Unix())
	cutoff := uint32(0)
	if now > uint32(MarriageProposalLifetime/time.Second) {
		cutoff = now - uint32(MarriageProposalLifetime/time.Second)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM marriage_proposals WHERE created_unix < ?`, cutoff); err != nil {
		return MarriageProposal{}, fmt.Errorf("expire marriage proposals: %w", err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM marriage_proposals
		WHERE proposer_uin IN (?, ?) OR target_uin IN (?, ?)`, proposerUIN, targetUIN, proposerUIN, targetUIN).Scan(&occupied); err != nil {
		return MarriageProposal{}, fmt.Errorf("check pending marriage proposals: %w", err)
	}
	if occupied != 0 {
		return MarriageProposal{}, ErrMarriageProposalBusy
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO marriage_proposals(proposer_uin, target_uin, message, created_unix)
		VALUES(?, ?, ?, ?)`, proposerUIN, targetUIN, message, now); err != nil {
		return MarriageProposal{}, fmt.Errorf("save marriage proposal: %w", err)
	}
	proposal, err := loadMarriageProposalQuery(ctx, tx, proposerUIN, targetUIN)
	if err != nil {
		return MarriageProposal{}, err
	}
	if err := tx.Commit(); err != nil {
		return MarriageProposal{}, fmt.Errorf("commit marriage proposal: %w", err)
	}
	return proposal, nil
}

func loadMarriageProposalQuery(ctx context.Context, queryer marriageQueryer, proposerUIN, targetUIN uint32) (MarriageProposal, error) {
	var result MarriageProposal
	var proposerJSON, targetJSON string
	err := queryer.QueryRowContext(ctx, `SELECT p.proposer_uin, p.target_uin, p.message, p.created_unix,
		proposer.profile_json, target.profile_json
		FROM marriage_proposals p
		JOIN local_players proposer ON proposer.uin = p.proposer_uin
		JOIN local_players target ON target.uin = p.target_uin
		WHERE p.proposer_uin = ? AND p.target_uin = ?`, proposerUIN, targetUIN).Scan(
		&result.ProposerUIN, &result.TargetUIN, &result.Message, &result.CreatedUnix,
		&proposerJSON, &targetJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return MarriageProposal{}, ErrMarriageProposalMissing
	}
	if err != nil {
		return MarriageProposal{}, fmt.Errorf("load marriage proposal: %w", err)
	}
	var proposer, target game.PlayerProfile
	if err := decodeProfileJSON(proposerJSON, &proposer); err != nil {
		return MarriageProposal{}, fmt.Errorf("decode proposer profile: %w", err)
	}
	if err := decodeProfileJSON(targetJSON, &target); err != nil {
		return MarriageProposal{}, fmt.Errorf("decode proposal target profile: %w", err)
	}
	result.ProposerNickname = proposer.Nickname
	result.TargetNickname = target.Nickname
	return result, nil
}

func (store *PlayerStore) AnswerMarriageProposal(ctx context.Context, targetUIN, proposerUIN uint32, accepted bool) (Marriage, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, fmt.Errorf("begin answer marriage proposal: %w", err)
	}
	defer tx.Rollback()
	proposal, err := loadMarriageProposalQuery(ctx, tx, proposerUIN, targetUIN)
	if err != nil {
		return Marriage{}, err
	}
	if time.Since(time.Unix(int64(proposal.CreatedUnix), 0)) > MarriageProposalLifetime {
		if _, err := tx.ExecContext(ctx, `DELETE FROM marriage_proposals WHERE proposer_uin = ? AND target_uin = ?`, proposerUIN, targetUIN); err != nil {
			return Marriage{}, fmt.Errorf("expire marriage proposal: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return Marriage{}, fmt.Errorf("commit expired marriage proposal: %w", err)
		}
		return Marriage{}, ErrMarriageProposalMissing
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM marriage_proposals WHERE proposer_uin = ? AND target_uin = ?`, proposerUIN, targetUIN); err != nil {
		return Marriage{}, fmt.Errorf("consume marriage proposal: %w", err)
	}
	if !accepted {
		if err := tx.Commit(); err != nil {
			return Marriage{}, fmt.Errorf("commit rejected marriage proposal: %w", err)
		}
		return Marriage{UIN: targetUIN, SpouseUIN: proposerUIN}, nil
	}
	var occupied int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM marriage_members WHERE uin IN (?, ?)`, proposerUIN, targetUIN).Scan(&occupied); err != nil {
		return Marriage{}, fmt.Errorf("recheck marriage members: %w", err)
	}
	if occupied != 0 {
		return Marriage{}, ErrMarriageAlreadyExists
	}
	// The original item description marks 水晶之恋 as the proposal
	// qualification. Keep it while the proposal is pending or rejected, and
	// debit exactly one only when the marriage is actually created. The debit
	// shares this transaction with the two membership rows so neither a failed
	// marriage nor a database error can consume the item on its own.
	if _, err := consumeInventoryItemTx(ctx, tx, proposerUIN, MarriageProposalItemID); err != nil {
		if errors.Is(err, ErrInventoryItemMissing) {
			return Marriage{}, ErrMarriageProposalItemMissing
		}
		return Marriage{}, fmt.Errorf("consume marriage proposal item %d: %w", MarriageProposalItemID, err)
	}
	now := uint32(time.Now().Unix())
	result, err := tx.ExecContext(ctx, `INSERT INTO marriages(married_unix, loyalty, level, level_value)
		VALUES(?, 0, ?, ?)`, now, MarriageInitialLevel, MarriageInitialLevelValue)
	if err != nil {
		return Marriage{}, fmt.Errorf("create marriage: %w", err)
	}
	id64, err := result.LastInsertId()
	if err != nil || id64 <= 0 || id64 > int64(^uint32(0)) {
		return Marriage{}, fmt.Errorf("read marriage ID: %w", err)
	}
	marriageID := uint32(id64)
	for index, uin := range []uint32{proposerUIN, targetUIN} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO marriage_members(marriage_id, uin, position, loyalty, level, level_value, ring_id) VALUES(?, ?, ?, 0, ?, ?, 0)`, marriageID, uin, index+1, MarriageInitialLevel, MarriageInitialLevelValue); err != nil {
			return Marriage{}, fmt.Errorf("insert marriage member UIN %d: %w", uin, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM marriage_proposals
		WHERE proposer_uin IN (?, ?) OR target_uin IN (?, ?)`, proposerUIN, targetUIN, proposerUIN, targetUIN); err != nil {
		return Marriage{}, fmt.Errorf("clear related marriage proposals: %w", err)
	}
	marriage, err := loadMarriageQuery(ctx, tx, targetUIN)
	if err != nil {
		return Marriage{}, err
	}
	if err := tx.Commit(); err != nil {
		return Marriage{}, fmt.Errorf("commit accepted marriage proposal: %w", err)
	}
	return marriage, nil
}

// EquipMarriageRing selects an owned ring for this spouse. Ring items are
// durable decorations: selection never consumes them, and divorce does not
// remove them from inventory.
func (store *PlayerStore) EquipMarriageRing(ctx context.Context, uin uint32, itemID uint16) (Marriage, error) {
	if store == nil || store.db == nil || uin == 0 || itemID < MarriageRingItemFirst || itemID > MarriageRingItemLast {
		return Marriage{}, fmt.Errorf("invalid marriage ring selection")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, err
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil {
		return Marriage{}, err
	}
	owned, err := hasActiveInventoryItemTx(ctx, tx, uin, itemID)
	if err != nil {
		return Marriage{}, err
	}
	if !owned {
		return Marriage{}, ErrInventoryItemMissing
	}
	if _, err = tx.ExecContext(ctx, `UPDATE marriage_members SET ring_id = ? WHERE marriage_id = ? AND uin = ?`, itemID, marriage.ID, uin); err != nil {
		return Marriage{}, fmt.Errorf("equip marriage ring: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return Marriage{}, err
	}
	return store.LoadMarriage(ctx, uin)
}

// EquippedMarriageRing returns the holder's selected, still-owned ring. Rings
// are worn as soon as they are owned: with no explicit selection the best ring
// in the holder's own backpack applies to the native marriage panel's appearance.
func (store *PlayerStore) EquippedMarriageRing(ctx context.Context, uin uint32) (uint16, error) {
	if store == nil || store.db == nil || uin == 0 {
		return 0, fmt.Errorf("equipped marriage ring lookup is unavailable")
	}
	return equippedMarriageRingAt(ctx, store.db, uin, time.Now())
}

func equippedMarriageRingAt(ctx context.Context, queryer marriageQueryer, uin uint32, at time.Time) (uint16, error) {
	var itemID uint16
	err := queryer.QueryRowContext(ctx, `SELECT COALESCE(MAX(member.ring_id), 0)
		FROM marriage_members member
		JOIN player_inventory inventory ON inventory.uin = member.uin AND inventory.item_id = member.ring_id
		WHERE member.uin = ? AND member.ring_id BETWEEN ? AND ?
		  AND inventory.quantity > 0 AND inventory.available_period <> 0
		  AND (inventory.buy_time = 0 OR inventory.available_period = ?
		       OR inventory.buy_time + inventory.available_period > ?)`,
		uin, MarriageRingItemFirst, MarriageRingItemLast,
		game.LocalPermanentAvailablePeriod, at.Unix()).Scan(&itemID)
	if err != nil {
		return 0, err
	}
	if itemID != 0 {
		return itemID, nil
	}
	owned, err := bestOwnedMarriageRingAt(ctx, queryer, uin, at)
	if err != nil {
		return 0, err
	}
	return uint16(owned), nil
}

// SharedMarriageRing uses the stronger selected ring owned by either spouse.
func (store *PlayerStore) SharedMarriageRing(ctx context.Context, uin, spouseUIN uint32) (uint16, error) {
	marriage, err := store.LoadMarriage(ctx, uin)
	if err != nil {
		return 0, err
	}
	if marriage.SpouseUIN != spouseUIN {
		return 0, ErrMarriageNotFound
	}
	first, err := store.EquippedMarriageRing(ctx, uin)
	if err != nil {
		return 0, err
	}
	second, err := store.EquippedMarriageRing(ctx, spouseUIN)
	if err != nil {
		return 0, err
	}
	if second > first {
		return second, nil
	}
	return first, nil
}

// AddMarriageIntimacy advances both spouses' shared progression once.
func (store *PlayerStore) AddMarriageIntimacy(ctx context.Context, uin, spouseUIN, delta uint32) (Marriage, map[uint32][]game.ItemInfo, error) {
	return store.addMarriageIntimacy(ctx, uin, spouseUIN, delta, false)
}

// Match rewards opt in; direct GM setters, gifts and purchased hammers never
// multiply their explicit intimacy amounts by a collection bonus.
func (store *PlayerStore) AddMarriageIntimacyWithPetCodex(ctx context.Context, uin, spouseUIN, delta uint32) (Marriage, map[uint32][]game.ItemInfo, error) {
	return store.addMarriageIntimacy(ctx, uin, spouseUIN, delta, true)
}

func (store *PlayerStore) AddMarriageIntimacyWithPetCodexAt(ctx context.Context, uin, spouseUIN, delta uint32, at time.Time) (Marriage, map[uint32][]game.ItemInfo, error) {
	return store.addMarriageIntimacyAt(ctx, uin, spouseUIN, delta, true, at)
}

func (store *PlayerStore) addMarriageIntimacy(ctx context.Context, uin, spouseUIN, delta uint32, codex bool) (Marriage, map[uint32][]game.ItemInfo, error) {
	return store.addMarriageIntimacyAt(ctx, uin, spouseUIN, delta, codex, time.Now())
}

func (store *PlayerStore) addMarriageIntimacyAt(ctx context.Context, uin, spouseUIN, delta uint32, codex bool, at time.Time) (Marriage, map[uint32][]game.ItemInfo, error) {
	if delta == 0 {
		marriage, err := store.LoadMarriage(ctx, uin)
		return marriage, nil, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, nil, err
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil || marriage.SpouseUIN != spouseUIN {
		if err == nil {
			err = ErrMarriageNotFound
		}
		return Marriage{}, nil, err
	}
	if codex {
		delta, err = applyPetCodexMarriageBonusTx(ctx, tx, marriage, delta, at)
		if err != nil {
			return Marriage{}, nil, err
		}
	}
	grants, err := addMarriageIntimacyTx(ctx, tx, marriage, delta, time.Now())
	if err != nil {
		return Marriage{}, nil, err
	}
	if err = tx.Commit(); err != nil {
		return Marriage{}, nil, err
	}
	updated, err := store.LoadMarriage(ctx, uin)
	if err != nil {
		return Marriage{}, nil, err
	}
	return updated, grants, nil
}

// addMarriageIntimacyTx is shared by synchronous rewards and durable adventure delivery.
func addMarriageIntimacyTx(ctx context.Context, tx *sql.Tx, marriage Marriage, delta uint32, at time.Time) (map[uint32][]game.ItemInfo, error) {
	previousLevel := marriage.Level
	loyalty := marriage.Loyalty
	if loyalty < MarriageMaximumLoyalty {
		if delta > MarriageMaximumLoyalty-loyalty {
			loyalty = MarriageMaximumLoyalty
		} else {
			loyalty += delta
		}
	}
	level := marriageLevelForLoyalty(loyalty)
	levelValue := marriageLevelValue(level)
	if level == MarriageMaximumLevel && loyalty > levelValue {
		// Preserve pre-existing affinity above the new cap. It can no longer
		// grow, while the native progress bar still displays exactly 100%.
		levelValue = loyalty
	}
	if _, err := tx.ExecContext(ctx, `UPDATE marriage_members
		SET loyalty = ?, level = ?, level_value = ?
		WHERE marriage_id = ?`, loyalty, level, levelValue, marriage.ID); err != nil {
		return nil, fmt.Errorf("add marriage intimacy: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE marriages SET loyalty = ?, level = ?, level_value = ? WHERE marriage_id = ?`, loyalty, level, levelValue, marriage.ID); err != nil {
		return nil, fmt.Errorf("update shared marriage intimacy: %w", err)
	}
	// Every level the couple opens pays out to both spouses.
	grants, err := grantMarriageLevelToSpousesTx(ctx, tx, marriage.UIN, marriage.SpouseUIN, previousLevel+1, level, at)
	if err != nil {
		return nil, err
	}
	return grants, nil
}

// SetMarriageLoyalty overwrites the couple's shared intimacy with an explicit
// value. The GM console uses it so an operator can fast-forward a marriage to
// any level without staging matches. Both spouses are pinned to the same
// loyalty, so the marriage panel reads consistently on either side, and any
// level the couple now clears still pays out once per spouse (the reward rows
// make replay idempotent). Loyalty is clamped to MarriageMaximumLoyalty.
func (store *PlayerStore) SetMarriageLoyalty(ctx context.Context, uin, loyalty uint32) (Marriage, map[uint32][]game.ItemInfo, error) {
	if store == nil || store.db == nil || uin == 0 {
		return Marriage{}, nil, ErrMarriageNotFound
	}
	if loyalty > MarriageMaximumLoyalty {
		loyalty = MarriageMaximumLoyalty
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, nil, fmt.Errorf("begin set marriage loyalty: %w", err)
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil {
		return Marriage{}, nil, err
	}
	previousLevel := marriage.Level
	level := marriageLevelForLoyalty(loyalty)
	levelValue := marriageLevelValue(level)
	if level == MarriageMaximumLevel && loyalty > levelValue {
		// Keep affinity above the new cap so the native bar still shows 100%.
		levelValue = loyalty
	}
	if _, err = tx.ExecContext(ctx, `UPDATE marriage_members
		SET loyalty = ?, level = ?, level_value = ?
		WHERE marriage_id = ?`, loyalty, level, levelValue, marriage.ID); err != nil {
		return Marriage{}, nil, fmt.Errorf("set marriage loyalty: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE marriages SET loyalty = ?, level = ?, level_value = ? WHERE marriage_id = ?`, loyalty, level, levelValue, marriage.ID); err != nil {
		return Marriage{}, nil, fmt.Errorf("set shared marriage loyalty: %w", err)
	}
	// Every level crossed by the new value pays out to both spouses.
	grants, err := grantMarriageLevelToSpousesTx(ctx, tx, marriage.UIN, marriage.SpouseUIN, previousLevel+1, level, time.Now())
	if err != nil {
		return Marriage{}, nil, err
	}
	if err = tx.Commit(); err != nil {
		return Marriage{}, nil, err
	}
	updated, err := store.LoadMarriage(ctx, uin)
	if err != nil {
		return Marriage{}, nil, err
	}
	return updated, grants, nil
}

func (store *PlayerStore) UpdateMarriageLoveWord(ctx context.Context, uin, spouseUIN uint32, loveWord string) (Marriage, error) {
	loveWord = strings.TrimSpace(loveWord)
	if err := validateKinText("marriage love word", loveWord, MarriageTextMaximum, true); err != nil {
		return Marriage{}, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return Marriage{}, fmt.Errorf("begin update marriage love word: %w", err)
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil {
		return Marriage{}, err
	}
	if marriage.SpouseUIN != spouseUIN {
		return Marriage{}, ErrMarriageNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE marriages SET love_word = ? WHERE marriage_id = ?`, loveWord, marriage.ID); err != nil {
		return Marriage{}, fmt.Errorf("update marriage love word: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Marriage{}, fmt.Errorf("commit marriage love word: %w", err)
	}
	return store.LoadMarriage(ctx, uin)
}

func (store *PlayerStore) Divorce(ctx context.Context, uin, spouseUIN uint32) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin divorce: %w", err)
	}
	defer tx.Rollback()
	marriage, err := loadMarriageQuery(ctx, tx, uin)
	if err != nil {
		return err
	}
	if marriage.SpouseUIN != spouseUIN {
		return ErrMarriageNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM marriages WHERE marriage_id = ?`, marriage.ID); err != nil {
		return fmt.Errorf("delete marriage: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit divorce: %w", err)
	}
	return nil
}

func hasActiveInventoryItemTx(ctx context.Context, tx *sql.Tx, uin uint32, itemID uint16) (bool, error) {
	var quantity, buyTime, availablePeriod uint32
	err := tx.QueryRowContext(ctx, `SELECT quantity, buy_time, available_period FROM player_inventory WHERE uin = ? AND item_id = ?`, uin, itemID).Scan(&quantity, &buyTime, &availablePeriod)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load inventory item %d for UIN %d: %w", itemID, uin, err)
	}
	return (game.ItemInfo{NumOfItem: quantity, BuyTime: buyTime, AvailPeriod: availablePeriod}).ActiveAt(time.Now()), nil
}
