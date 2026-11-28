package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	_ "modernc.org/sqlite"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/chatfilter"
	"qqtang/internal/protocol/game"
)

var (
	ErrAccountExists               = errors.New("player account already exists")
	ErrInsufficientGameMoney       = errors.New("insufficient game money")
	ErrInventoryItemOwned          = errors.New("non-stackable inventory item is already owned")
	ErrInventoryItemMissing        = errors.New("inventory item is missing or exhausted")
	ErrAvatarForgeMaterialMissing  = errors.New("avatar forge material is missing or insufficient")
	ErrInventoryKindLimitReached   = errors.New("inventory kind limit is reached")
	ErrPetAlreadyOwned             = errors.New("pet type is already owned")
	ErrPetCapacityReached          = errors.New("pet capacity is reached")
	ErrPetCapacityReduction        = errors.New("pet capacity cannot be reduced below the owned pet count")
	ErrPetNotFound                 = errors.New("pet is not owned by the player")
	ErrPetSkillKnown               = errors.New("pet already knows this skill")
	ErrPetSkillLevelOccupied       = errors.New("pet already knows a skill of this level")
	ErrRecipeNotLearned            = errors.New("combine recipe is not learned")
	ErrKinAlreadyMember            = errors.New("player already belongs to a kin")
	ErrKinNotMember                = errors.New("player does not belong to this kin")
	ErrKinNotFound                 = errors.New("kin is not found")
	ErrKinNameOwned                = errors.New("kin name is already in use")
	ErrKinPermissionDenied         = errors.New("kin permission denied")
	ErrKinApplicationMissing       = errors.New("kin application is missing")
	ErrKinInvitationMissing        = errors.New("kin invitation is missing")
	ErrKinMemberLimitReached       = errors.New("kin member limit is reached")
	ErrKinCreationItemMissing      = errors.New("kin creation qualification item is missing")
	ErrMarriageNotFound            = errors.New("marriage is not found")
	ErrMarriageAlreadyExists       = errors.New("player is already married")
	ErrMarriageProposalBusy        = errors.New("player already has a pending marriage proposal")
	ErrMarriageProposalMissing     = errors.New("marriage proposal is missing")
	ErrMarriageProposalItemMissing = errors.New("marriage proposal qualification item is missing")
	ErrMarriageSameGender          = errors.New("marriage requires two players of different gender")
	ErrFriendNotFound              = errors.New("friend relation is not found")
	ErrFriendAlreadyExists         = errors.New("friend relation already exists")
	ErrFriendRequestMissing        = errors.New("friend request is missing")
	ErrFriendLimitReached          = errors.New("friend limit is reached")
)

type PlayerStore struct {
	contentPetPrice func(uint16) (uint32, bool) // Installed once during server construction; callback reads an immutable release.

	lobbyReadMu           sync.Mutex
	lobbyRead             atomic.Pointer[LobbyReadView]
	lobbyReadClosed       bool
	diskPath              string
	db                    *sql.DB
	chatFilter            *chatfilter.Filter
	chatFilterMu          sync.Mutex // Serialize DB commits and publication to the live filter.
	contestArchiveRoot    string
	contestBestMu         sync.Mutex
	contestReplayChecks   map[string]contestReplayCheck
	dailyExperiencePolicy atomic.Pointer[competitiveDailyExperiencePolicy]
	chatTomeDay           atomic.Int64
}

func OpenPlayerStore(path string) (*PlayerStore, error) {
	if path == "" {
		return nil, fmt.Errorf("SQLite database path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create SQLite directory: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open SQLite player store: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &PlayerStore{diskPath: path, db: db, chatFilter: chatfilter.Default(), contestArchiveRoot: filepath.Join(filepath.Dir(path), "contest-recordings")}
	if err := store.normalize(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.normalizeRankings(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.normalizeAdventureRewards(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.normalizeNewbieRoles(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	if err := store.normalizeStaffPolicies(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

// LoadOrCreate keeps JSON as the editable seed format while making SQLite the
// runtime source of truth after the first login for a local UIN. PlayerID in
// the saved profile is a legacy/offline field; the online client actor ID is
// assigned by the server session layer.
func (store *PlayerStore) LoadOrCreate(ctx context.Context, uin uint32, seed game.PlayerProfile) (game.PlayerProfile, error) {
	profile, err := store.Load(ctx, uin)
	if err == nil {
		if err := store.EnsureDefaultPassword(ctx, uin); err != nil {
			return game.PlayerProfile{}, err
		}
		return profile, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return game.PlayerProfile{}, err
	}
	seed.MigrateLegacyPatternModes()
	seed.EnsurePatternModeRecords()
	if err := seed.Validate(); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("validate seed profile: %w", err)
	}
	if err := store.CreateAccount(ctx, uin, seed, accountauth.DefaultPassword); err != nil {
		if errors.Is(err, ErrAccountExists) {
			return store.Load(ctx, uin)
		}
		return game.PlayerProfile{}, err
	}
	return store.Load(ctx, uin)
}

// CreateAccount inserts profile, inventory and credentials together. The
// unique UIN is claimed before saveProfileTx can update any existing rows.
func (store *PlayerStore) CreateAccount(ctx context.Context, uin uint32, profile game.PlayerProfile, password string) error {
	verifier, err := accountauth.NewVerifier(password)
	if err != nil {
		return err
	}
	return store.CreateAccountWithVerifier(ctx, uin, profile, verifier)
}

// CreateAccountWithVerifier is the registration boundary used by remote
// clients. The password is derived client-side; only the salted verifier is
// accepted here, so plaintext credentials never cross the network.
func (store *PlayerStore) CreateAccountWithVerifier(ctx context.Context, uin uint32, profile game.PlayerProfile, verifier accountauth.Verifier) error {
	if err := store.validatePublicName(profile.Nickname); err != nil {
		return err
	}
	if err := validateNewAccount(uin, profile, verifier); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin account creation for UIN %d: %w", uin, err)
	}
	defer tx.Rollback()
	if err := createAccountTx(ctx, tx, uin, profile, verifier); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit account creation for UIN %d: %w", uin, err)
	}
	return nil
}

func (store *PlayerStore) SetChatFilter(filter *chatfilter.Filter) {
	if filter != nil {
		store.chatFilter = filter
	}
}

func (store *PlayerStore) validatePublicName(name string) error {
	if store.chatFilter == nil {
		return nil
	}
	return store.chatFilter.ValidateName(name)
}

func validateNewAccount(uin uint32, profile game.PlayerProfile, verifier accountauth.Verifier) error {
	if uin == 0 {
		return fmt.Errorf("player UIN must be non-zero")
	}
	// New accounts use the chosen 16-byte display limit, below the native
	// 19-byte NUL-terminated maximum. This is not a wire-format restriction
	// and must not reject existing profiles when they are loaded or saved.
	nickname, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(profile.Nickname))
	if err != nil {
		return fmt.Errorf("昵称无法编码为 GBK: %w", err)
	}
	if maximum := 16; len(nickname) > maximum {
		return fmt.Errorf("昵称最多 %d 个 GBK 字节（汉字通常占 2 字节），当前为 %d 字节", maximum, len(nickname))
	}
	if err := profile.Validate(); err != nil {
		return err
	}
	if err := verifier.Validate(); err != nil {
		return err
	}
	return nil
}

func createAccountTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, verifier accountauth.Verifier) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `INSERT INTO local_players(uin, profile_json, created_utc, updated_utc)
		VALUES(?, '{}', ?, ?) ON CONFLICT(uin) DO NOTHING`, uin, now, now)
	if err != nil {
		return fmt.Errorf("create account UIN %d: %w", uin, err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		return ErrAccountExists
	}
	if err := saveProfileTx(ctx, tx, uin, profile); err != nil {
		return err
	}
	if err := insertCredential(ctx, tx, uin, verifier, false); err != nil {
		return err
	}
	return nil
}

// PlayerLabel contains only the persisted fields needed by the online list.
type PlayerLabel struct {
	Nickname string
	PlayerID uint16
}

func (store *PlayerStore) LoadPlayerLabels(ctx context.Context, uins []uint32) (map[uint32]PlayerLabel, error) {
	labels := make(map[uint32]PlayerLabel, len(uins))
	if len(uins) == 0 {
		return labels, nil
	}
	placeholders := make([]string, len(uins))
	args := make([]any, len(uins))
	for i, uin := range uins {
		placeholders[i] = "?"
		args[i] = uin
	}
	rows, err := store.db.QueryContext(ctx, `SELECT uin,
		COALESCE(json_extract(profile_json, '$.nickname'), ''),
		COALESCE(json_extract(profile_json, '$.player_id'), 0)
		FROM local_players WHERE uin IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("load player labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var uin uint32
		var label PlayerLabel
		if err := rows.Scan(&uin, &label.Nickname, &label.PlayerID); err != nil {
			return nil, fmt.Errorf("scan player label: %w", err)
		}
		labels[uin] = label
	}
	return labels, rows.Err()
}

func (store *PlayerStore) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	return store.loadProfile(ctx, uin, true)
}

// LoadPublicProfile is a display-only projection. It preserves profile, family,
// marriage and public-field validation. Unused inventory corruption must not
// suppress unrelated players' public listings. Never use for login or mutation.
func (store *PlayerStore) LoadPublicProfile(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	return store.loadProfile(ctx, uin, false)
}

func (store *PlayerStore) loadProfile(ctx context.Context, uin uint32, inventory bool) (game.PlayerProfile, error) {
	profile, err := loadProfileBase(ctx, store.db, uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	var items []game.ItemInfo
	if inventory {
		items, err = store.loadInventory(ctx, uin)
	}
	if err != nil {
		return game.PlayerProfile{}, err
	}
	profile.Inventory = items
	if err := profile.Validate(); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("validate persisted profile for UIN %d: %w", uin, err)
	}
	return profile, nil
}

// ListUINs returns every locally managed account in stable numeric order.
// Profiles are loaded separately so callers choose how much detail to expose.
func (store *PlayerStore) ListUINs(ctx context.Context) ([]uint32, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("player store is nil")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT uin FROM local_players ORDER BY uin`)
	if err != nil {
		return nil, fmt.Errorf("list player UINs: %w", err)
	}
	defer rows.Close()
	var result []uint32
	for rows.Next() {
		var uin uint32
		if err := rows.Scan(&uin); err != nil {
			return nil, fmt.Errorf("scan player UIN: %w", err)
		}
		result = append(result, uin)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate player UINs: %w", err)
	}
	return result, nil
}

// Delete removes one local account and all inventory/loadout rows through the
// schema's cascading foreign keys. It never touches editable JSON seeds.
func (store *PlayerStore) Delete(ctx context.Context, uin uint32) (bool, error) {
	if store == nil || store.db == nil {
		return false, fmt.Errorf("player store is nil")
	}
	if uin == 0 {
		return false, fmt.Errorf("player UIN must be non-zero")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin delete player UIN %d: %w", uin, err)
	}
	defer tx.Rollback()
	var ownedKin uint32
	if queryErr := tx.QueryRowContext(ctx, `SELECT kin_index FROM kin_families WHERE owner_uin = ?`, uin).Scan(&ownedKin); queryErr == nil {
		rows, listErr := tx.QueryContext(ctx, `SELECT uin FROM kin_members WHERE kin_index = ? AND uin <> ?`, ownedKin, uin)
		if listErr != nil {
			return false, fmt.Errorf("list kin %d members before deleting owner: %w", ownedKin, listErr)
		}
		var members []uint32
		for rows.Next() {
			var memberUIN uint32
			if scanErr := rows.Scan(&memberUIN); scanErr != nil {
				rows.Close()
				return false, fmt.Errorf("scan kin %d member before deleting owner: %w", ownedKin, scanErr)
			}
			members = append(members, memberUIN)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			return false, fmt.Errorf("iterate kin %d members before deleting owner: %w", ownedKin, rowsErr)
		}
		rows.Close()
		for _, memberUIN := range members {
			if updateErr := updateProfileKinTx(ctx, tx, memberUIN, 0, "", game.KinFlagID{}); updateErr != nil {
				return false, updateErr
			}
		}
		if _, deleteErr := tx.ExecContext(ctx, `DELETE FROM kin_families WHERE kin_index = ?`, ownedKin); deleteErr != nil {
			return false, fmt.Errorf("dismiss kin %d before deleting owner: %w", ownedKin, deleteErr)
		}
	} else if !errors.Is(queryErr, sql.ErrNoRows) {
		return false, fmt.Errorf("check owned kin for UIN %d: %w", uin, queryErr)
	}
	var memberKin uint32
	memberQueryErr := tx.QueryRowContext(ctx, `SELECT kin_index FROM kin_members WHERE uin = ?`, uin).Scan(&memberKin)
	result, err := tx.ExecContext(ctx, `DELETE FROM local_players WHERE uin = ?`, uin)
	if err != nil {
		return false, fmt.Errorf("delete player UIN %d: %w", uin, err)
	}
	if memberQueryErr == nil && memberKin != ownedKin {
		if _, err = tx.ExecContext(ctx, `UPDATE kin_families SET list_update = list_update + 1, updated_utc = ? WHERE kin_index = ?`, time.Now().UTC().Format(time.RFC3339Nano), memberKin); err != nil {
			return false, fmt.Errorf("advance kin %d member list after deleting UIN %d: %w", memberKin, uin, err)
		}
	} else if memberQueryErr != nil && !errors.Is(memberQueryErr, sql.ErrNoRows) {
		return false, fmt.Errorf("check kin membership for UIN %d: %w", uin, memberQueryErr)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read deleted player count for UIN %d: %w", uin, err)
	}
	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("commit delete player UIN %d: %w", uin, err)
	}
	return count != 0, nil
}

func readProfileRecordTx(ctx context.Context, tx *sql.Tx, uin uint32) (game.PlayerProfile, error) {
	var encoded string
	if err := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin = ?`, uin).Scan(&encoded); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("load profile for UIN %d: %w", uin, err)
	}
	var profile game.PlayerProfile
	if err := json.Unmarshal([]byte(encoded), &profile); err != nil {
		return game.PlayerProfile{}, fmt.Errorf("decode profile for UIN %d: %w", uin, err)
	}
	profile.MigrateLegacyPatternModes()
	profile.EnsurePatternModeRecords()
	profile.GameInfo.RoleID = 0
	return profile, nil
}

func writeProfileRecordTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile) error {
	return writeProfileRecordTxAt(ctx, tx, uin, profile, time.Time{})
}

func writeProfileRecordTxAt(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, at time.Time) error {
	if err := protectAdventureGuardBanTx(ctx, tx, uin, &profile); err != nil {
		return err
	}
	if err := applyStaffProfilePolicyTx(ctx, tx, uin, &profile); err != nil {
		return err
	}
	profile.Inventory = nil
	profile.GameInfo.RoleID = 0
	encoded, err := json.Marshal(profile)
	if err != nil {
		return fmt.Errorf("encode profile for UIN %d: %w", uin, err)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	if _, err = tx.ExecContext(ctx, `UPDATE local_players SET profile_json = ?, updated_utc = ? WHERE uin = ?`,
		string(encoded), at.Format(time.RFC3339Nano), uin); err != nil {
		return fmt.Errorf("persist profile for UIN %d: %w", uin, err)
	}
	return nil
}

func (store *PlayerStore) Save(ctx context.Context, uin uint32, profile game.PlayerProfile) error {
	if uin == 0 {
		return fmt.Errorf("player UIN must be non-zero")
	}
	if err := profile.Validate(); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin save for UIN %d: %w", uin, err)
	}
	defer tx.Rollback()
	if err = saveProfileTx(ctx, tx, uin, profile); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit save for UIN %d: %w", uin, err)
	}
	return nil
}

// SaveProfiles persists an absolute profile set atomically. Match settlement
// uses the event-keyed variant below to reject additive reward replays.
func (store *PlayerStore) SaveProfiles(ctx context.Context, profiles map[uint32]game.PlayerProfile) error {
	return store.SaveProfilesWithPetGrowth(ctx, profiles, nil)
}

// SaveProfilesWithPetGrowth commits player rewards and carried-pet growth in
// the same transaction: a failed room settlement grants neither reward.
func (store *PlayerStore) SaveProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, baseRankings ...map[uint32]BaseRankingChange) error {
	return store.saveProfilesWithPetGrowth(ctx, profiles, growth, nil, "", nil, baseRankings)
}

// SaveMatchProfilesWithPetGrowth is the additive match-settlement boundary.
// A process nonce plus each player's stage game ID claims one durable event
// before any profile is written. Replaying it aborts the whole transaction,
// including points, pet cards, currency and carried-pet growth.
func (store *PlayerStore) SaveMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, stageGameIDs map[uint32]uint32, runNonce string, baseRankings ...map[uint32]BaseRankingChange) error {
	if len(runNonce) != 32 {
		return fmt.Errorf("match settlement requires a 128-bit process nonce")
	}
	return store.saveProfilesWithPetGrowth(ctx, profiles, growth, stageGameIDs, runNonce, nil, baseRankings)
}

func (store *PlayerStore) saveProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, stageGameIDs map[uint32]uint32, runNonce string, adventureRewards []AdventureReward, baseRankings []map[uint32]BaseRankingChange, experienceAwards ...competitiveExperienceCommit) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("player store is nil")
	}
	if len(profiles) == 0 {
		return fmt.Errorf("profile batch is empty")
	}
	if len(baseRankings) > 1 {
		return fmt.Errorf("profile batch has multiple base ranking maps")
	}
	if len(experienceAwards) > 1 {
		return fmt.Errorf("profile batch has multiple competitive experience maps")
	}
	var commit competitiveExperienceCommit
	if len(experienceAwards) != 0 {
		commit = experienceAwards[0]
	}
	for _, reward := range adventureRewards {
		if reward.Final && reward.MoneyAward != nil {
			award, ok := commit.money[reward.UIN]
			if !ok || award != *reward.MoneyAward {
				return fmt.Errorf("final adventure team money requires an atomic credit")
			}
		}
	}
	awards := commit.awards
	if len(awards) != 0 {
		if len(commit.revisions) != len(profiles) {
			return fmt.Errorf("competitive settlement requires a revision for every profile")
		}
		for uin := range profiles {
			if _, exists := commit.revisions[uin]; !exists {
				return fmt.Errorf("competitive settlement requires revision for UIN %d", uin)
			}
		}
	}
	for uin, award := range awards {
		if _, exists := profiles[uin]; !exists || uin == 0 {
			return fmt.Errorf("competitive experience award has no profile for UIN %d", uin)
		}
		if len(runNonce) != 32 || stageGameIDs[uin] == 0 || len(adventureRewards) != 0 {
			return fmt.Errorf("competitive experience award requires a non-adventure match event for UIN %d", uin)
		}
		if err := award.validate(); err != nil {
			return fmt.Errorf("validate competitive experience award UIN %d: %w", uin, err)
		}
	}
	for uin, pet := range growth {
		if pet.VictoryMood && (len(runNonce) != 32 || stageGameIDs[uin] == 0) {
			return fmt.Errorf("pet victory mood requires a match event for UIN %d", uin)
		}
	}
	uins := make([]uint32, 0, len(profiles))
	for uin, profile := range profiles {
		if uin == 0 {
			return fmt.Errorf("profile batch contains zero UIN")
		}
		if err := profile.Validate(); err != nil {
			return fmt.Errorf("validate profile batch UIN %d: %w", uin, err)
		}
		uins = append(uins, uin)
	}
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin profile batch save: %w", err)
	}
	defer tx.Rollback()
	if runNonce != "" {
		for _, reward := range adventureRewards {
			if err = writeAdventureRewardTx(ctx, tx, runNonce, reward); err != nil {
				return err
			}
		}
		for _, uin := range uins {
			if stageGameID := stageGameIDs[uin]; stageGameID != 0 {
				if err = claimMatchRewardEventTx(ctx, tx, uin, stageGameID, runNonce); err != nil {
					return err
				}
			}
		}
	}
	for uin, revision := range commit.revisions {
		if err := checkCompetitiveSettlementRevisionTx(ctx, tx, uin, revision); err != nil {
			return err
		}
	}
	var rewardTime time.Time
	codexTime := time.Now()
	var limit uint32
	if len(awards) != len(profiles) {
		// Fully snapshotted non-Boss batches must not re-read live policy.
		// Mixed/legacy batches still use the historical provider for entries
		// that have no explicit competitive award snapshot.
		limit = store.CompetitiveDailyExperienceLimit()
	}
	if runNonce != "" && limit != 0 {
		// Check and update the counter using one calendar instant per batch.
		rewardTime = time.Now().UTC()
	}
	for _, uin := range uins {
		var base []BaseRankingChange
		if len(baseRankings) != 0 {
			if value, exists := baseRankings[0][uin]; exists {
				base = append(base, value)
			}
		}
		profile := profiles[uin]
		requestedPoints := profile.GameInfo.Point
		if a, ok := commit.money[uin]; ok {
			var credit MoneyCredit
			profile, credit, err = capMoneyRewardTx(ctx, tx, uin, profile, a)
			if err != nil {
				return err
			}
			commit.credits[uin] = credit
			if _, err = tx.ExecContext(ctx, `INSERT INTO match_money_receipts(run_nonce,stage_game_id,uin,bucket,day,requested,awarded,daily_limit,daily_total,direct_requested,direct_awarded) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, runNonce, commit.moneyEventIDs[uin], uin, a.Bucket, a.Day, a.Requested, credit.Awarded, a.DailyLimit, credit.DailyTotal, a.DirectRequested, credit.DirectAwarded); err != nil {
				return err
			}
		}
		profileTime := rewardTime
		if award, exists := awards[uin]; exists {
			profileTime = award.At.UTC()
			var applied uint32
			profile, applied, err = capCompetitiveExperienceBucketTx(ctx, tx, uin, profile, award)
			commit.applied[uin] = applied
			if err != nil {
				return fmt.Errorf("cap bucket competitive EXP UIN %d: %w", uin, err)
			}
		} else if !rewardTime.IsZero() {
			profile, err = capCompetitiveRewardProfileTx(ctx, tx, uin, profile, limit, rewardTime)
			if err != nil {
				return fmt.Errorf("cap final competitive EXP UIN %d: %w", uin, err)
			}
		}
		if runNonce != "" && stageGameIDs[uin] != 0 && len(growth[uin].CodexMaterials) != 0 {
			at := growth[uin].CodexAt
			if at.IsZero() {
				at = codexTime
			}
			profile, err = applyPetMaterialBonusesTx(ctx, tx, uin, profile, growth[uin].CodexMaterials, growth[uin].MaterialEffects, at)
			if err != nil {
				return fmt.Errorf("save codex material bonus UIN %d: %w", uin, err)
			}
		}
		if err = saveProfileTxAtMode(ctx, tx, uin, profile, profileTime, len(awards) != 0 && len(adventureRewards) == 0, base...); err != nil {
			return fmt.Errorf("save profile batch UIN %d: %w", uin, err)
		}
		if err = applyPetGrowthTx(ctx, tx, uin, growth[uin]); err != nil {
			return fmt.Errorf("save pet growth UIN %d: %w", uin, err)
		}
		if plan := growth[uin].MatchTasks; plan != nil {
			if err = enqueueMatchTasksTx(ctx, tx, runNonce, stageGameIDs[uin], uin, profile, *plan); err != nil {
				return err
			}
		}
		if _, ok := awards[uin]; ok {
			receipt := CompetitiveSettlementReceipt{Points: commit.applied[uin], TotalPoints: profile.GameInfo.Point, Money: commit.credits[uin].Awarded, TotalMoney: profile.GameInfo.Money, DailyPointsCapped: profile.GameInfo.Point < requestedPoints}
			if credit, ok := commit.credits[uin]; ok {
				receipt.MoneyReceipt = &CompetitiveMoneyReceipt{MoneyCredit: credit, DailyLimit: commit.money[uin].DailyLimit}
			}
			if plan := growth[uin].MatchTasks; plan != nil {
				receipt.CompletionKey = plan.CompletionKey
			}
			encoded, encodeErr := json.Marshal(receipt)
			if encodeErr != nil {
				return encodeErr
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO competitive_settlement_receipts(run_nonce,game_id,uin,payload) VALUES(?,?,?,?)`, runNonce, stageGameIDs[uin], uin, string(encoded)); err != nil {
				return err
			}
		}
	}
	// Freeze the complete expanded final party and its bonuses in the same
	// transaction as its final ledger/profile writes, before the room can close.
	if err = enqueueAdventureMarriageRewardsTx(ctx, tx, runNonce, adventureRewards, time.Now(), growth); err != nil {
		return fmt.Errorf("queue adventure marriage rewards: %w", err)
	}
	if len(adventureRewards) == 0 {
		if err = enqueueCompetitiveMarriageRewardsTx(ctx, tx, runNonce, growth, stageGameIDs, codexTime); err != nil {
			return fmt.Errorf("queue competitive marriage rewards: %w", err)
		}
	}
	// The room-wide credential is committed atomically with the reward/profile
	// rows above. A missing row therefore proves this batch did not commit; it
	// is written for zero-reward/no-award batches too because it rides the same
	// growth scope instead of the awards branch.
	claim, claimErr := roomSettlementClaimFromGrowth(growth)
	if claimErr != nil {
		return claimErr
	}
	if err = commitNewbieAwardEntitlementsTx(ctx, tx, runNonce, newbieAwardsFromGrowth(growth), profiles, adventureRewards); err != nil {
		return fmt.Errorf("write newbie point entitlement: %w", err)
	}
	if claim != nil {
		if err = writeRoomSettlementClaimTx(ctx, tx, runNonce, claim, profiles, stageGameIDs); err != nil {
			return fmt.Errorf("write room settlement credential: %w", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit profile batch save: %w", err)
	}
	return nil
}

func saveProfileTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile) error {
	return saveProfileTxAt(ctx, tx, uin, profile, time.Time{})
}

func saveProfileTxAt(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, at time.Time, baseRankings ...BaseRankingChange) error {
	return saveProfileTxAtMode(ctx, tx, uin, profile, at, false, baseRankings...)
}

func saveProfileTxAtMode(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, at time.Time, incrementalInventory bool, baseRankings ...BaseRankingChange) error {
	if err := protectAdventureGuardBanTx(ctx, tx, uin, &profile); err != nil {
		return err
	}
	items := profile.ToLocalLoginConfig().Items
	profileRecord := profile
	profileRecord.Inventory = nil
	profileRecord.GameInfo.RoleID = 0
	// A live session carries its temporary client actor ID in PlayerID. Keep
	// that value out of durable storage so logout releases it and a later login
	// can receive another free ID without changing the account record.
	var storedEncoded string
	var previousInfo game.GameInfo
	queryErr := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin = ?`, uin).Scan(&storedEncoded)
	if queryErr == nil {
		var stored game.PlayerProfile
		if err := json.Unmarshal([]byte(storedEncoded), &stored); err != nil {
			return fmt.Errorf("decode existing profile for UIN %d: %w", uin, err)
		}
		previousInfo = stored.GameInfo
		if stored.PlayerID != 0 {
			profileRecord.PlayerID = stored.PlayerID
		}
	} else if !errors.Is(queryErr, sql.ErrNoRows) {
		return fmt.Errorf("load existing profile for UIN %d: %w", uin, queryErr)
	}
	if errors.Is(queryErr, sql.ErrNoRows) && profileRecord.Identity&staffRoleMask != 0 {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.ExecContext(ctx, `INSERT INTO local_players(uin,profile_json,created_utc,updated_utc) VALUES(?,'{}',?,?)`, uin, now, now); err != nil {
			return err
		}
	}
	if err := applyStaffProfilePolicyTx(ctx, tx, uin, &profileRecord); err != nil {
		return err
	}
	encoded, err := json.Marshal(profileRecord)
	if err != nil {
		return fmt.Errorf("encode profile for UIN %d: %w", uin, err)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	now := at.Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, `INSERT INTO local_players(uin, profile_json, created_utc, updated_utc)
		VALUES(?, ?, ?, ?)
		ON CONFLICT(uin) DO UPDATE SET profile_json = excluded.profile_json, updated_utc = excluded.updated_utc`,
		uin, string(encoded), now, now); err != nil {
		return fmt.Errorf("save profile for UIN %d: %w", uin, err)
	}
	if queryErr == nil && len(baseRankings) != 0 {
		if err = correctRecentBaseRankingTx(ctx, tx, uin, at, previousInfo, profileRecord.GameInfo, baseRankings[0]); err != nil {
			return fmt.Errorf("save base ranking for UIN %d: %w", uin, err)
		}
	}
	if incrementalInventory {
		if err := saveSettlementInventoryTx(ctx, tx, uin, items); err != nil {
			return err
		}
	} else {
		if _, err = tx.ExecContext(ctx, `DELETE FROM player_inventory WHERE uin = ?`, uin); err != nil {
			return fmt.Errorf("replace inventory for UIN %d: %w", uin, err)
		}
		for _, item := range items {
			if err := insertInventoryItem(ctx, tx, uin, item, false); err != nil {
				return fmt.Errorf("save inventory for UIN %d: %w", uin, err)
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM player_recipes
		WHERE uin = ? AND NOT EXISTS (
			SELECT 1 FROM player_inventory
			WHERE player_inventory.uin = player_recipes.uin
			  AND player_inventory.item_id = player_recipes.book_item_id
			  AND player_inventory.quantity > 0
			  AND player_inventory.item_status = ?
		)`, uin, game.ItemStatusLearnedRecipe); err != nil {
		return fmt.Errorf("reconcile learned recipes for UIN %d: %w", uin, err)
	}
	if err = validatePlayerPetCapacityTx(ctx, tx, uin); err != nil {
		return err
	}
	return nil
}

func (store *PlayerStore) Close() error {
	if store == nil || store.db == nil {
		return nil
	}
	store.lobbyReadMu.Lock()
	store.lobbyReadClosed = true
	view := store.lobbyRead.Swap(nil)
	store.lobbyReadMu.Unlock()
	var viewErr error
	if view != nil {
		viewErr = view.Close()
	}
	var busy, logFrames, checkpointedFrames int
	checkpointErr := store.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointedFrames)
	if checkpointErr == nil && busy != 0 {
		checkpointErr = fmt.Errorf("SQLite WAL checkpoint remained busy (%d of %d frames checkpointed)", checkpointedFrames, logFrames)
	}
	closeErr := store.db.Close()
	return errors.Join(checkpointErr, closeErr, viewErr)
}

// AccountListFilter 定义账号列表查询的过滤和分页参数
type AccountListFilter struct {
	Page                 int
	PageSize             int
	SearchTerm           string
	SortBy               string
	Order                string
	MinPoints            *uint32
	MaxPoints            *uint32
	MinDegree            *uint16
	MaxDegree            *uint16
	Identity             *uint32
	ExcludePermanentBans bool
}

// AccountSummary 账号摘要信息，用于列表展示
type AccountSummary struct {
	UIN             uint32 `json:"uin"`
	Nickname        string `json:"nickname"`
	PlayerID        uint16 `json:"player_id"`
	Gender          byte   `json:"gender"`
	IconID          byte   `json:"icon_id"`
	Degree          uint16 `json:"degree"`
	Points          uint32 `json:"points"`
	AdventurePoints int64  `json:"adventure_points"`
	Money           uint32 `json:"money"`
	Identity        uint32 `json:"identity"`
	InventoryCount  int    `json:"inventory_count"`
	CreatedAt       string `json:"created_at"`
	RegistrationIP  string `json:"registration_ip,omitempty"`
}

// AccountListResult 分页查询结果
type AccountListResult struct {
	Accounts   []AccountSummary `json:"accounts"`
	TotalCount int              `json:"total_count"`
	Page       int              `json:"page"`
	PageSize   int              `json:"page_size"`
	TotalPages int              `json:"total_pages"`
}

// ListAccountsPaginated 分页查询账号列表，支持搜索、过滤和排序
func (store *PlayerStore) ListAccountsPaginated(ctx context.Context, filter AccountListFilter) (AccountListResult, error) {
	if store == nil || store.db == nil {
		return AccountListResult{}, fmt.Errorf("player store is nil")
	}

	// 验证和规范化参数
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.PageSize < 1 {
		filter.PageSize = 20
	}
	if filter.PageSize > 100 {
		filter.PageSize = 100
	}

	// 构建 WHERE 子句
	whereClause := "WHERE 1=1"
	args := []interface{}{}
	if filter.ExcludePermanentBans {
		whereClause += " AND CASE WHEN json_valid(profile_json) THEN COALESCE(CAST(json_extract(profile_json, '$.banned_until') AS INTEGER), 0) ELSE 0 END < ?"
		args = append(args, game.BannedUntilForever)
	}
	nowUnix := time.Now().Unix()
	const effectiveIdentitySQL = `(COALESCE(CAST(json_extract(profile_json, '$.identity') AS INTEGER), 0) |
		COALESCE((SELECT ? FROM player_timed_purple_diamond
			WHERE player_timed_purple_diamond.uin = local_players.uin AND expires_unix > ?), 0))`

	if filter.SearchTerm != "" {
		whereClause += " AND (CAST(uin AS TEXT) LIKE ? OR json_extract(profile_json, '$.nickname') LIKE ?)"
		searchPattern := "%" + filter.SearchTerm + "%"
		args = append(args, searchPattern, searchPattern)
	}
	if filter.Identity != nil {
		whereClause += " AND " + effectiveIdentitySQL + " = ?"
		args = append(args, uint32(game.IdentityPurpleDiamond), nowUnix, *filter.Identity)
	}

	if filter.MinPoints != nil {
		whereClause += " AND CAST(json_extract(profile_json, '$.game_info.points') AS INTEGER) >= ?"
		args = append(args, *filter.MinPoints)
	}

	if filter.MaxPoints != nil {
		whereClause += " AND CAST(json_extract(profile_json, '$.game_info.points') AS INTEGER) <= ?"
		args = append(args, *filter.MaxPoints)
	}

	if filter.MinDegree != nil {
		whereClause += " AND CAST(json_extract(profile_json, '$.game_info.degree') AS INTEGER) >= ?"
		args = append(args, *filter.MinDegree)
	}

	if filter.MaxDegree != nil {
		whereClause += " AND CAST(json_extract(profile_json, '$.game_info.degree') AS INTEGER) <= ?"
		args = append(args, *filter.MaxDegree)
	}

	// 查询总数
	countQuery := "SELECT COUNT(*) FROM local_players " + whereClause
	var totalCount int
	if err := store.db.QueryRowContext(ctx, countQuery, args...).Scan(&totalCount); err != nil {
		return AccountListResult{}, fmt.Errorf("count accounts: %w", err)
	}

	// 计算总页数
	totalPages := (totalCount + filter.PageSize - 1) / filter.PageSize

	// Only select from this fixed list. The sort expression cannot be supplied
	// directly by the caller because identifiers cannot use SQL parameters.
	sortExpression := "uin"
	switch filter.SortBy {
	case "nickname":
		sortExpression = "json_extract(profile_json, '$.nickname')"
	case "points":
		sortExpression = "CAST(json_extract(profile_json, '$.game_info.points') AS INTEGER)"
	case "degree":
		sortExpression = "CAST(json_extract(profile_json, '$.game_info.degree') AS INTEGER)"
	case "money":
		sortExpression = "CAST(json_extract(profile_json, '$.game_info.money') AS INTEGER)"
	case "created_at":
		sortExpression = "created_utc"
	}

	direction := "ASC"
	if filter.Order == "desc" {
		direction = "DESC"
	}
	orderClause := "ORDER BY " + sortExpression + " " + direction
	if sortExpression != "uin" {
		orderClause += ", uin " + direction
	}

	// 计算 OFFSET
	offset := (filter.Page - 1) * filter.PageSize

	// 查询数据
	query := `SELECT
		uin,
		json_extract(profile_json, '$.nickname') as nickname,
		CAST(json_extract(profile_json, '$.player_id') AS INTEGER) as player_id,
		CAST(json_extract(profile_json, '$.gender') AS INTEGER) as gender,
		CAST(json_extract(profile_json, '$.icon_id') AS INTEGER) as icon_id,
		CAST(json_extract(profile_json, '$.game_info.degree') AS INTEGER) as degree,
		CAST(json_extract(profile_json, '$.game_info.points') AS INTEGER) as points,
		CAST(json_extract(profile_json, '$.game_info.extended_points') AS INTEGER) as adventure_points,
		CAST(json_extract(profile_json, '$.game_info.money') AS INTEGER) as money,
		` + effectiveIdentitySQL + ` as identity,
		(SELECT COUNT(*) FROM player_inventory
			WHERE player_inventory.uin = local_players.uin AND quantity > 0) as inventory_count,
		created_utc,
		COALESCE((SELECT ip FROM registration_requests r WHERE r.uin = local_players.uin AND r.status = 'approved'), '')
	FROM local_players ` + whereClause + ` ` + orderClause + ` LIMIT ? OFFSET ?`

	queryArgs := append([]interface{}{uint32(game.IdentityPurpleDiamond), nowUnix}, args...)
	queryArgs = append(queryArgs, filter.PageSize, offset)
	rows, err := store.db.QueryContext(ctx, query, queryArgs...)
	if err != nil {
		return AccountListResult{}, fmt.Errorf("query accounts: %w", err)
	}
	defer rows.Close()

	accounts := make([]AccountSummary, 0, filter.PageSize)
	for rows.Next() {
		var summary AccountSummary
		var nickname sql.NullString
		var playerID, gender, iconID sql.NullInt32
		var degree, points, adventurePoints, money sql.NullInt64

		if err := rows.Scan(
			&summary.UIN, &nickname, &playerID, &gender, &iconID, &degree,
			&points, &adventurePoints, &money, &summary.Identity, &summary.InventoryCount, &summary.CreatedAt, &summary.RegistrationIP,
		); err != nil {
			return AccountListResult{}, fmt.Errorf("scan account: %w", err)
		}

		if nickname.Valid {
			summary.Nickname = nickname.String
		}
		if playerID.Valid {
			summary.PlayerID = uint16(playerID.Int32)
		}
		if gender.Valid {
			summary.Gender = byte(gender.Int32)
		}
		if iconID.Valid {
			summary.IconID = byte(iconID.Int32)
		}
		if degree.Valid {
			summary.Degree = uint16(degree.Int64)
		}
		if points.Valid {
			summary.Points = uint32(points.Int64)
		}
		if adventurePoints.Valid {
			summary.AdventurePoints = adventurePoints.Int64
		}
		if money.Valid {
			summary.Money = uint32(money.Int64)
		}

		accounts = append(accounts, summary)
	}

	if err := rows.Err(); err != nil {
		return AccountListResult{}, fmt.Errorf("iterate accounts: %w", err)
	}

	return AccountListResult{
		Accounts:   accounts,
		TotalCount: totalCount,
		Page:       filter.Page,
		PageSize:   filter.PageSize,
		TotalPages: totalPages,
	}, nil
}
