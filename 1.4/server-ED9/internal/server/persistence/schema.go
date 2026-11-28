package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"qqtang/internal/protocol/game"
)

const moderationActionsSchema = `CREATE TABLE IF NOT EXISTS moderation_actions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	actor_uin INTEGER NOT NULL,
	actor_authority TEXT NOT NULL CHECK (actor_authority IN ('inspector', 'senior_gm', 'system', 'net_admin', 'patrol')),
	action TEXT NOT NULL CHECK (length(action) > 0 AND length(action) <= 32),
	target_uin INTEGER NOT NULL DEFAULT 0,
	room_id INTEGER NOT NULL DEFAULT 0,
	duration_seconds INTEGER NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 200),
	created_unix INTEGER NOT NULL
)`

// normalize ensures that a new database has the final player-store schema.
// PlayerID is retained only as a legacy profile field; online client IDs are
// allocated by the session layer and require no database migration.
func (store *PlayerStore) normalize(ctx context.Context) error {
	for _, statement := range []string{
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := store.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("configure SQLite player store (%s): %w", statement, err)
		}
	}

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin SQLite player-store normalization: %w", err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS competitive_settlement_receipts (
	 run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,payload TEXT NOT NULL,
	 PRIMARY KEY(run_nonce,game_id,uin))`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS room_settlement_batches (
	 run_nonce TEXT NOT NULL,game_id INTEGER NOT NULL,owner TEXT NOT NULL,plan_digest TEXT NOT NULL,completion_key TEXT NOT NULL,
	 recipients INTEGER NOT NULL,created_unix INTEGER NOT NULL,PRIMARY KEY(run_nonce,game_id))`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS match_task_outbox (
	 id INTEGER PRIMARY KEY AUTOINCREMENT, run_nonce TEXT NOT NULL, game_id INTEGER NOT NULL, uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
	 payload TEXT NOT NULL, completion_key TEXT NOT NULL, ready INTEGER NOT NULL DEFAULT 0, UNIQUE(run_nonce,game_id,uin))`); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE INDEX IF NOT EXISTS match_task_outbox_ready ON match_task_outbox(ready,id)`,
		`CREATE INDEX IF NOT EXISTS match_task_outbox_account_order ON match_task_outbox(uin,id)`,
	} {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}

	for _, statement := range []string{
		chatFilterTermsSchema,
		chatFilterStateSchema,
		dailyAdventureSchema,
		dailyCompetitiveSchema,
		dailyRotationScheduleSchema,
		teamStepBansSchema,
		adventureGuardSchema,
		petCardSalesSchema,
		petEggClaimsSchema,
		adventureCoinClaimsSchema,
		roomPetOperationsSchema,
		petFeedBatchSchema,
		combineBatchSchema,
		gmHistorySchema,
		gmCollectionResetSchema,
		`CREATE INDEX IF NOT EXISTS gm_collection_resets_uin_id ON gm_collection_resets(uin, id DESC)`,
		`CREATE INDEX IF NOT EXISTS gm_operation_history_kind_id ON gm_operation_history(kind, id DESC)`,
		`CREATE TABLE IF NOT EXISTS local_players (
			uin INTEGER PRIMARY KEY CHECK (uin > 0 AND uin <= 4294967295),
			profile_json TEXT NOT NULL,
			created_utc TEXT NOT NULL,
			updated_utc TEXT NOT NULL
		)`,
		playerLoginActivitySchema,
		purplePurchaseSchema,
		purpleCardUseSchema,
		`CREATE TABLE IF NOT EXISTS registration_requests (
			uin INTEGER PRIMARY KEY,
			ip TEXT NOT NULL,
			profile_json TEXT NOT NULL,
			iterations INTEGER NOT NULL,
			salt BLOB NOT NULL,
			stored_key BLOB NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')),
			created_utc TEXT NOT NULL,
			reviewed_utc TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS registration_requests_ip ON registration_requests(ip, status)`,
		`CREATE TABLE IF NOT EXISTS player_inventory (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			item_id INTEGER NOT NULL CHECK (item_id > 0 AND item_id <= 65535),
			quantity INTEGER NOT NULL CHECK (quantity >= 0 AND quantity <= 4294967295),
			item_status INTEGER NOT NULL CHECK (item_status >= 0 AND item_status <= 255),
			item_role_id INTEGER NOT NULL CHECK (item_role_id >= 0 AND item_role_id <= 255),
			item_effect INTEGER NOT NULL CHECK (item_effect >= 0 AND item_effect <= 255),
			item_color INTEGER NOT NULL CHECK (item_color >= 0 AND item_color <= 255),
			buy_time INTEGER NOT NULL CHECK (buy_time >= 0 AND buy_time <= 4294967295),
			available_period INTEGER NOT NULL CHECK (available_period >= 0 AND available_period <= 4294967295),
			PRIMARY KEY (uin, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS player_loadouts (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			role_id INTEGER NOT NULL CHECK (role_id > 0 AND role_id <= 255),
			slot TEXT NOT NULL CHECK (length(slot) > 0 AND length(slot) <= 32),
			item_id INTEGER NOT NULL CHECK (item_id > 0 AND item_id <= 65535),
			PRIMARY KEY (uin, role_id, slot)
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS player_loadouts_unique_item ON player_loadouts(uin, item_id)`,
		`CREATE TABLE IF NOT EXISTS friend_remarks (
			owner_uin INTEGER NOT NULL,
			friend_uin INTEGER NOT NULL,
			remark TEXT NOT NULL,
			PRIMARY KEY (owner_uin, friend_uin),
			FOREIGN KEY (owner_uin, friend_uin) REFERENCES friendships(owner_uin, friend_uin) ON DELETE CASCADE
		)`,
		`CREATE TABLE IF NOT EXISTS player_seed_history (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			seed_key TEXT NOT NULL CHECK (length(seed_key) > 0 AND length(seed_key) <= 128),
			applied_utc TEXT NOT NULL,
			PRIMARY KEY (uin, seed_key)
		)`,
		`CREATE TABLE IF NOT EXISTS player_welcome_claims (
			-- Keep the claim after account deletion so the same UIN cannot
			-- reclaim a high-value opening package by re-registering.
			uin INTEGER NOT NULL CHECK (uin > 0 AND uin <= 4294967295),
			campaign_id TEXT NOT NULL CHECK (length(campaign_id) > 0 AND length(campaign_id) <= 128),
			claimed_unix INTEGER NOT NULL CHECK (claimed_unix >= 0),
			pet_pending INTEGER NOT NULL DEFAULT 0 CHECK (pet_pending IN (0, 1)),
			PRIMARY KEY (uin, campaign_id)
		)`,
		`CREATE TABLE IF NOT EXISTS player_welcome_notices (
			uin INTEGER NOT NULL,
			campaign_id TEXT NOT NULL,
			nonce TEXT NOT NULL CHECK (length(nonce) = 32),
			last_sent_unix INTEGER NOT NULL DEFAULT 0 CHECK (last_sent_unix >= 0),
			acknowledged_unix INTEGER CHECK (acknowledged_unix >= 0),
			PRIMARY KEY (uin, campaign_id),
			FOREIGN KEY (uin, campaign_id) REFERENCES player_welcome_claims(uin, campaign_id)
		)`,
		// Timed campaign identity is separate from the permanent profile bit. In
		// particular, expiration must never clear a GM-granted permanent bit.
		`CREATE TABLE IF NOT EXISTS player_timed_purple_diamond (
			uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			expires_unix INTEGER NOT NULL CHECK (expires_unix > 0)
		)`,
		`CREATE TABLE IF NOT EXISTS player_tasks (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			day_key TEXT NOT NULL CHECK (length(day_key) = 10),
			task_id INTEGER NOT NULL CHECK (task_id > 0 AND task_id <= 65535),
			state INTEGER NOT NULL CHECK (state BETWEEN 0 AND 3),
			progress_json TEXT NOT NULL CHECK (length(progress_json) <= 128),
			accepted_unix INTEGER NOT NULL DEFAULT 0 CHECK (accepted_unix BETWEEN 0 AND 4294967295),
			deadline_unix INTEGER NOT NULL DEFAULT 0 CHECK (deadline_unix BETWEEN 0 AND 4294967295),
			created_utc TEXT NOT NULL,
			updated_utc TEXT NOT NULL,
			claimed_utc TEXT,
			PRIMARY KEY (uin, day_key, task_id)
		)`,
		`CREATE INDEX IF NOT EXISTS player_tasks_current ON player_tasks(uin, day_key, state, task_id)`,
		`CREATE TABLE IF NOT EXISTS player_moderation (
			uin INTEGER PRIMARY KEY,
			warnings INTEGER NOT NULL DEFAULT 0,
			ban_count INTEGER NOT NULL DEFAULT 0,
			banned_until INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS player_authorities (
			uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			authority TEXT NOT NULL DEFAULT 'player' CHECK (authority IN ('player', 'inspector', 'senior_gm')),
			updated_utc TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS player_manual_moderation (
			uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			warnings INTEGER NOT NULL DEFAULT 0 CHECK (warnings >= 0),
			muted_until INTEGER NOT NULL DEFAULT 0 CHECK (muted_until >= 0),
			banned_until INTEGER NOT NULL DEFAULT 0 CHECK (banned_until >= 0),
			permanent_ban INTEGER NOT NULL DEFAULT 0 CHECK (permanent_ban IN (0, 1)),
			updated_utc TEXT NOT NULL
		)`,
		moderationActionsSchema,
		`CREATE INDEX IF NOT EXISTS moderation_actions_created ON moderation_actions(created_unix DESC, id DESC)`,
		`CREATE TABLE IF NOT EXISTS ip_bans (
			ip TEXT PRIMARY KEY,
			banned_until INTEGER NOT NULL CHECK (banned_until >= 0),
			permanent INTEGER NOT NULL CHECK (permanent IN (0, 1)),
			reason TEXT NOT NULL CHECK (length(reason) <= 200),
			created_unix INTEGER NOT NULL,
			updated_unix INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ip_ban_actions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ip TEXT NOT NULL,
			action TEXT NOT NULL CHECK (action IN ('ban', 'unban')),
			actor TEXT NOT NULL,
			banned_until INTEGER NOT NULL,
			permanent INTEGER NOT NULL CHECK (permanent IN (0, 1)),
			reason TEXT NOT NULL CHECK (length(reason) <= 200),
			created_unix INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS player_daily_points (
			uin INTEGER NOT NULL,
			day TEXT NOT NULL,
			points INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (uin, day)
		)`,
		`CREATE TABLE IF NOT EXISTS match_money_receipts (run_nonce TEXT NOT NULL, stage_game_id INTEGER NOT NULL, uin INTEGER NOT NULL, bucket TEXT NOT NULL, day TEXT NOT NULL, requested INTEGER NOT NULL, awarded INTEGER NOT NULL, daily_limit INTEGER NOT NULL, daily_total INTEGER NOT NULL, PRIMARY KEY(run_nonce,stage_game_id,uin))`,
		// Bounds the auxiliary-retention scan to expired business days instead of
		// reading every historical receipt on each maintenance round.
		`CREATE INDEX IF NOT EXISTS match_money_receipts_day ON match_money_receipts(day)`,
		`CREATE TABLE IF NOT EXISTS player_daily_adventure_money (uin INTEGER NOT NULL, day TEXT NOT NULL, money INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(uin,day))`,
		`CREATE TABLE IF NOT EXISTS player_daily_money (
			uin INTEGER NOT NULL,
			day TEXT NOT NULL,
			money INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (uin, day)
		)`,
		`CREATE TABLE IF NOT EXISTS player_daily_chat_idle (
			uin INTEGER NOT NULL,
			day TEXT NOT NULL,
			seconds INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (uin, day)
		)`,
		`CREATE TABLE IF NOT EXISTS player_timed_effects ` + timedEffectsSchemaColumns,
		chatTomeDailyStateSchema,
		chatTomeDailyBonusSchema,
		`CREATE TABLE IF NOT EXISTS player_credentials (
			uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			iterations INTEGER NOT NULL CHECK (iterations >= 100000 AND iterations <= 2000000),
			salt BLOB NOT NULL CHECK (length(salt) >= 16 AND length(salt) <= 64),
			password_verifier BLOB NOT NULL CHECK (length(password_verifier) = 32),
			updated_utc TEXT NOT NULL
		)`,
		petCardSalesSchema,
		petEggClaimsSchema,
		`CREATE UNIQUE INDEX IF NOT EXISTS pet_card_sales_pending ON pet_card_sales(uin) WHERE completed=0`,
		`CREATE TABLE IF NOT EXISTS player_pets (
			pet_id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (pet_id > 0 AND pet_id <= 4294967295),
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			pet_type_id INTEGER NOT NULL CHECK (pet_type_id > 0 AND pet_type_id <= 4294967295),
			experience INTEGER NOT NULL CHECK (experience >= 0 AND experience <= 4294967295),
			loyalty INTEGER NOT NULL CHECK (loyalty >= 0 AND loyalty <= 4294967295),
			level INTEGER NOT NULL CHECK (level > 0 AND level <= 65535),
			mood INTEGER NOT NULL CHECK (mood >= 0 AND mood <= 65535),
			state INTEGER NOT NULL CHECK (state IN (1, 2)),
			name TEXT NOT NULL CHECK (length(name) <= 12),
			skills BLOB NOT NULL CHECK (length(skills) <= 20),
			UNIQUE (uin, pet_type_id)
		)`,
		`CREATE INDEX IF NOT EXISTS player_pets_uin ON player_pets(uin, pet_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS player_pets_one_active ON player_pets(uin) WHERE state = 1`,
		// The codex is an account achievement, not an inventory view: releasing a
		// pet must not erase the fact that the player obtained it. Store all pet
		// types here and filter the current S-rank catalog when presenting it.
		`CREATE TABLE IF NOT EXISTS player_pet_codex (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			pet_type_id INTEGER NOT NULL CHECK (pet_type_id > 0 AND pet_type_id <= 4294967295),
			acquired_unix INTEGER NOT NULL CHECK (acquired_unix >= 0),
			PRIMARY KEY (uin, pet_type_id)
		)`,
		`CREATE TRIGGER IF NOT EXISTS player_pet_codex_acquired
			AFTER INSERT ON player_pets
			BEGIN
				INSERT OR IGNORE INTO player_pet_codex(uin, pet_type_id, acquired_unix)
				VALUES (NEW.uin, NEW.pet_type_id, CAST(strftime('%s', 'now') AS INTEGER));
			END`,
		// Existing players already possessing a pet predate the insert trigger.
		// A one-time migration cannot recover pets released before this version.
		`INSERT OR IGNORE INTO player_pet_codex(uin, pet_type_id, acquired_unix)
			SELECT uin, pet_type_id, CAST(strftime('%s', 'now') AS INTEGER) FROM player_pets`,
		// Existing collectible adoptions vest at the first Beijing midnight
		// after this database enables their bonuses. Restarts keep that date.
		`CREATE TABLE IF NOT EXISTS pet_codex_collection_policy (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			first_effective_day TEXT NOT NULL
		)`,
		`INSERT OR IGNORE INTO pet_codex_collection_policy(id, first_effective_day)
			VALUES(1, date('now', '+8 hours', '+1 day'))`,
		// Acquisition history is retained for older clients. Only an actual
		// successful release activates the new account bonus; never backfill it
		// from ownership or infer an unrecorded historical release.
		`CREATE TABLE IF NOT EXISTS player_pet_codex_activations (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			pet_type_id INTEGER NOT NULL CHECK (pet_type_id > 0 AND pet_type_id <= 4294967295),
			activated_unix INTEGER NOT NULL CHECK (activated_unix >= 0),
			effective_day TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (uin, pet_type_id)
		)`,
		`CREATE TABLE IF NOT EXISTS player_pet_codex_daily (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			day_key TEXT NOT NULL,
			activated_count INTEGER NOT NULL CHECK (activated_count >= 0),
			point_bps INTEGER NOT NULL CHECK (point_bps >= 0),
			courage_bps INTEGER NOT NULL CHECK (courage_bps >= 0),
			money_bps INTEGER NOT NULL CHECK (money_bps >= 0),
			intimacy_bps INTEGER NOT NULL CHECK (intimacy_bps >= 0),
			material_bps INTEGER NOT NULL CHECK (material_bps >= 0),
			PRIMARY KEY (uin, day_key)
		)`,
		`CREATE TABLE IF NOT EXISTS pet_codex_material_remainders (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			item_id INTEGER NOT NULL CHECK (item_id > 0 AND item_id <= 65535),
			remainder INTEGER NOT NULL CHECK (remainder >= 0 AND remainder < 10000),
			PRIMARY KEY (uin, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS pet_codex_marriage_remainders (
			marriage_id INTEGER PRIMARY KEY REFERENCES marriages(marriage_id) ON DELETE CASCADE,
			remainder INTEGER NOT NULL CHECK (remainder >= 0 AND remainder < 10000)
		)`,
		`CREATE TABLE IF NOT EXISTS pet_care_clock (
			pet_id INTEGER PRIMARY KEY REFERENCES player_pets(pet_id) ON DELETE CASCADE,
			hunger_ms INTEGER NOT NULL CHECK (hunger_ms >= 0 AND hunger_ms < 20000),
			mood_ms INTEGER NOT NULL CHECK (mood_ms >= 0 AND mood_ms < 40000)
		)`,
		`CREATE TABLE IF NOT EXISTS player_recipes (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			book_item_id INTEGER NOT NULL CHECK (book_item_id > 0 AND book_item_id <= 65535),
			product_item_id INTEGER NOT NULL CHECK (product_item_id > 0 AND product_item_id <= 65535),
			learned_utc TEXT NOT NULL,
			PRIMARY KEY (uin, product_item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS kin_families (
			kin_index INTEGER PRIMARY KEY AUTOINCREMENT CHECK (kin_index > 0 AND kin_index <= 4294967295),
			owner_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE RESTRICT,
			name TEXT NOT NULL UNIQUE CHECK (length(name) > 0 AND length(name) <= 17),
			declaration TEXT NOT NULL DEFAULT '' CHECK (length(declaration) <= 257),
			title TEXT NOT NULL DEFAULT '' CHECK (length(title) <= 200),
			notification TEXT NOT NULL DEFAULT '' CHECK (length(notification) <= 200),
			status INTEGER NOT NULL DEFAULT 0 CHECK (status >= 0 AND status <= 4294967295),
			grade INTEGER NOT NULL DEFAULT 1 CHECK (grade > 0 AND grade <= 4294967295),
			kin_section INTEGER NOT NULL DEFAULT 0 CHECK (kin_section >= 0 AND kin_section <= 4294967295),
			flag_id BLOB NOT NULL DEFAULT X'0000000000000001' CHECK (length(flag_id) = 8),
			base_update INTEGER NOT NULL DEFAULT 1 CHECK (base_update >= 0 AND base_update <= 4294967295),
			list_update INTEGER NOT NULL DEFAULT 1 CHECK (list_update >= 0 AND list_update <= 4294967295),
			honor INTEGER NOT NULL DEFAULT 0 CHECK (honor >= 0 AND honor <= 4294967295),
			active_point INTEGER NOT NULL DEFAULT 0 CHECK (active_point >= 0 AND active_point <= 4294967295),
			created_unix INTEGER NOT NULL CHECK (created_unix >= 0 AND created_unix <= 4294967295),
			updated_utc TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS kin_members (
			kin_index INTEGER NOT NULL REFERENCES kin_families(kin_index) ON DELETE CASCADE,
			uin INTEGER NOT NULL UNIQUE REFERENCES local_players(uin) ON DELETE CASCADE,
			joined_unix INTEGER NOT NULL CHECK (joined_unix >= 0 AND joined_unix <= 4294967295),
			status INTEGER NOT NULL DEFAULT 1 CHECK (status >= 0 AND status <= 4294967295),
			status_time INTEGER NOT NULL DEFAULT 0 CHECK (status_time >= 0 AND status_time <= 4294967295),
			grade INTEGER NOT NULL DEFAULT 1 CHECK (grade >= 0 AND grade <= 4294967295),
			authority_id INTEGER NOT NULL DEFAULT 0 CHECK (authority_id >= 0 AND authority_id <= 4294967295),
			custom_title TEXT NOT NULL DEFAULT '' CHECK (length(custom_title) <= 200),
			online_time INTEGER NOT NULL DEFAULT 0 CHECK (online_time >= 0 AND online_time <= 4294967295),
			last_login_time INTEGER NOT NULL DEFAULT 0 CHECK (last_login_time >= 0 AND last_login_time <= 4294967295),
			honor INTEGER NOT NULL DEFAULT 0 CHECK (honor >= 0 AND honor <= 4294967295),
			active_point INTEGER NOT NULL DEFAULT 0 CHECK (active_point >= 0 AND active_point <= 4294967295),
			PRIMARY KEY (kin_index, uin)
		)`,
		`CREATE INDEX IF NOT EXISTS kin_members_family ON kin_members(kin_index, authority_id DESC, joined_unix, uin)`,
		`CREATE TABLE IF NOT EXISTS kin_applications (
			kin_index INTEGER NOT NULL REFERENCES kin_families(kin_index) ON DELETE CASCADE,
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			applied_unix INTEGER NOT NULL CHECK (applied_unix >= 0 AND applied_unix <= 4294967295),
			PRIMARY KEY (kin_index, uin)
		)`,
		`CREATE TABLE IF NOT EXISTS kin_invitations (
			inviter_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			target_uin INTEGER NOT NULL UNIQUE REFERENCES local_players(uin) ON DELETE CASCADE,
			kin_index INTEGER NOT NULL REFERENCES kin_families(kin_index) ON DELETE CASCADE,
			created_unix INTEGER NOT NULL CHECK (created_unix >= 0 AND created_unix <= 4294967295),
			PRIMARY KEY (inviter_uin, target_uin, kin_index),
			CHECK (inviter_uin <> target_uin)
		)`,
		`CREATE INDEX IF NOT EXISTS kin_invitations_family ON kin_invitations(kin_index, created_unix)`,
		`CREATE TABLE IF NOT EXISTS marriages (
			marriage_id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (marriage_id > 0 AND marriage_id <= 4294967295),
			married_unix INTEGER NOT NULL CHECK (married_unix >= 0 AND married_unix <= 4294967295),
			loyalty INTEGER NOT NULL DEFAULT 0 CHECK (loyalty >= 0 AND loyalty <= 4294967295),
			level INTEGER NOT NULL DEFAULT 1 CHECK (level > 0 AND level <= 65535),
			level_value INTEGER NOT NULL DEFAULT 200 CHECK (level_value > 0 AND level_value <= 4294967295),
			love_word TEXT NOT NULL DEFAULT '' CHECK (length(love_word) <= 200),
			ring_id INTEGER NOT NULL DEFAULT 0 CHECK (ring_id >= 0 AND ring_id <= 4294967295)
		)`,
		`CREATE TABLE IF NOT EXISTS marriage_members (
			marriage_id INTEGER NOT NULL REFERENCES marriages(marriage_id) ON DELETE CASCADE,
			uin INTEGER NOT NULL UNIQUE REFERENCES local_players(uin) ON DELETE CASCADE,
			position INTEGER NOT NULL CHECK (position IN (1, 2)),
			loyalty INTEGER NOT NULL DEFAULT 0 CHECK (loyalty >= 0 AND loyalty <= 4294967295),
			level INTEGER NOT NULL DEFAULT 1 CHECK (level > 0 AND level <= 65535),
			level_value INTEGER NOT NULL DEFAULT 200 CHECK (level_value > 0 AND level_value <= 4294967295),
			ring_id INTEGER NOT NULL DEFAULT 0 CHECK (ring_id >= 0 AND ring_id <= 4294967295),
			PRIMARY KEY (marriage_id, position),
			UNIQUE (marriage_id, uin)
		)`,
		`CREATE INDEX IF NOT EXISTS marriage_members_marriage ON marriage_members(marriage_id, position)`,
		`CREATE TRIGGER IF NOT EXISTS marriage_delete_after_member
			AFTER DELETE ON marriage_members
			BEGIN
				DELETE FROM marriages WHERE marriage_id = OLD.marriage_id;
			END`,
		`CREATE TABLE IF NOT EXISTS marriage_proposals (
			proposer_uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
			target_uin INTEGER NOT NULL UNIQUE REFERENCES local_players(uin) ON DELETE CASCADE,
			message TEXT NOT NULL DEFAULT '' CHECK (length(message) <= 200),
			created_unix INTEGER NOT NULL CHECK (created_unix >= 0 AND created_unix <= 4294967295),
			CHECK (proposer_uin <> target_uin)
		)`,
		// Marriage level rewards are paid out once per marriage, per spouse and
		// per level, so replaying an intimacy transaction never duplicates them.
		`CREATE TABLE IF NOT EXISTS marriage_level_rewards (
			marriage_id INTEGER NOT NULL REFERENCES marriages(marriage_id) ON DELETE CASCADE,
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			level INTEGER NOT NULL CHECK (level > 0 AND level <= 65535),
			granted_unix INTEGER NOT NULL CHECK (granted_unix >= 0 AND granted_unix <= 4294967295),
			PRIMARY KEY (marriage_id, uin, level)
		)`,
		`CREATE INDEX IF NOT EXISTS marriage_level_rewards_uin ON marriage_level_rewards(uin, level)`,
		`CREATE TABLE IF NOT EXISTS friendships (
			owner_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			friend_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			created_unix INTEGER NOT NULL CHECK (created_unix >= 0 AND created_unix <= 4294967295),
			PRIMARY KEY (owner_uin, friend_uin),
			CHECK (owner_uin <> friend_uin)
		)`,
		`CREATE INDEX IF NOT EXISTS friendships_friend ON friendships(friend_uin, owner_uin)`,
		`CREATE TABLE IF NOT EXISTS friend_requests (
			requester_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			target_uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			message TEXT NOT NULL DEFAULT '',
			created_unix INTEGER NOT NULL CHECK (created_unix >= 0 AND created_unix <= 4294967295),
			PRIMARY KEY (requester_uin, target_uin),
			CHECK (requester_uin <> target_uin)
		)`,
		`CREATE INDEX IF NOT EXISTS friend_requests_target ON friend_requests(target_uin, requester_uin)`,
		`DROP TABLE IF EXISTS schema_version`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize SQLite player store: %w", err)
		}
	}
	if err := normalizeModerationActionsTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeMatchDirectMoneyColumnsTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeDailyAdventureTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizePlayerTasksTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeTimedEffectsTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizePetCodexDailyTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizePetCardSalesTx(ctx, tx); err != nil {
		return fmt.Errorf("normalize pet card sale quantities: %w", err)
	}
	// Old rented marriage rings become permanent on reopen. A marriage ring
	// cannot disappear from the backpack after purchase or acceptance.
	if _, err := tx.ExecContext(ctx, `UPDATE player_inventory SET buy_time = 0, available_period = ?
		WHERE item_id BETWEEN ? AND ? AND quantity > 0`,
		game.LocalPermanentAvailablePeriod, MarriageRingItemFirst, MarriageRingItemLast); err != nil {
		return fmt.Errorf("restore permanent marriage rings: %w", err)
	}
	if err := normalizeMarriageMembersTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeMarriageProgressTx(ctx, tx); err != nil {
		return err
	}
	if err := ensureAdventureMarriageRewards(ctx, tx); err != nil {
		return err
	}
	if err := ensurePetCardRewardEvents(ctx, tx); err != nil {
		return err
	}
	if err := ensureCompetitiveSettlementRevisions(ctx, tx); err != nil {
		return err
	}
	if err := normalizeContestsTx(ctx, tx); err != nil {
		return err
	}

	if err := normalizeActivitiesTx(ctx, tx); err != nil {
		return err
	}
	if err := normalizeAdventureCoinClaimsTx(ctx, tx); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit SQLite player-store normalization: %w", err)
	}
	return nil
}

// SQLite cannot alter a CHECK constraint in place. Replace only this audit
// table within the normalization transaction, preserving rows, IDs and the
// AUTOINCREMENT high-water mark even when the newest records were deleted.
func normalizeModerationActionsTx(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'moderation_actions'`).Scan(&definition); err != nil {
		return fmt.Errorf("inspect moderation action schema: %w", err)
	}
	if strings.Contains(definition, "'net_admin'") && strings.Contains(definition, "'patrol'") {
		return nil
	}
	var sequence int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'moderation_actions'), 0)`).Scan(&sequence); err != nil {
		return fmt.Errorf("read moderation action sequence: %w", err)
	}
	for _, statement := range []string{
		strings.Replace(moderationActionsSchema, "IF NOT EXISTS moderation_actions", "moderation_actions_staff", 1),
		`INSERT INTO moderation_actions_staff (id, actor_uin, actor_authority, action, target_uin, room_id, duration_seconds, reason, created_unix)
			SELECT id, actor_uin, actor_authority, action, target_uin, room_id, duration_seconds, reason, created_unix FROM moderation_actions`,
		`DROP TABLE moderation_actions`,
		`ALTER TABLE moderation_actions_staff RENAME TO moderation_actions`,
		`CREATE INDEX moderation_actions_created ON moderation_actions(created_unix DESC, id DESC)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize staff spectator audit: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sqlite_sequence (name, seq)
		SELECT 'moderation_actions', ? WHERE NOT EXISTS (SELECT 1 FROM sqlite_sequence WHERE name = 'moderation_actions')`, sequence); err != nil {
		return fmt.Errorf("restore moderation action sequence: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sqlite_sequence SET seq = MAX(seq, ?) WHERE name = 'moderation_actions'`, sequence); err != nil {
		return fmt.Errorf("retain moderation action sequence: %w", err)
	}
	return nil
}

func normalizeMarriageMembersTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(marriage_members)`)
	if err != nil {
		return fmt.Errorf("inspect marriage_members schema: %w", err)
	}
	columns := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, pk int
		var defaultValue any
		if err = rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &pk); err != nil {
			rows.Close()
			return err
		}
		columns[name] = true
	}
	rows.Close()
	addedPersonalProgress := false
	for _, column := range []struct{ name, definition string }{
		{"loyalty", "INTEGER NOT NULL DEFAULT 0"},
		{"level", "INTEGER NOT NULL DEFAULT 1"},
		{"level_value", "INTEGER NOT NULL DEFAULT 200"},
		{"ring_id", "INTEGER NOT NULL DEFAULT 0"},
	} {
		if columns[column.name] {
			continue
		}
		if _, err = tx.ExecContext(ctx, `ALTER TABLE marriage_members ADD COLUMN `+column.name+` `+column.definition); err != nil {
			return fmt.Errorf("add marriage_members.%s: %w", column.name, err)
		}
		addedPersonalProgress = true
	}
	if addedPersonalProgress {
		// Older databases stored progression on the marriage row.
		if _, err = tx.ExecContext(ctx, `UPDATE marriage_members
			SET loyalty = COALESCE((SELECT loyalty FROM marriages WHERE marriages.marriage_id = marriage_members.marriage_id), 0),
				level = COALESCE((SELECT level FROM marriages WHERE marriages.marriage_id = marriage_members.marriage_id), 1),
				level_value = COALESCE((SELECT level_value FROM marriages WHERE marriages.marriage_id = marriage_members.marriage_id), 200),
				ring_id = COALESCE((SELECT ring_id FROM marriages WHERE marriages.marriage_id = marriage_members.marriage_id), 0)`); err != nil {
			return fmt.Errorf("seed personal marriage progression: %w", err)
		}
	}
	return nil
}

// Reconcile older personal progress to one shared value on startup. Retain the
// highest earned intimacy so neither spouse loses progress during migration.
func normalizeMarriageProgressTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT m.marriage_id, m.loyalty, m.level, m.level_value,
		MIN(member.loyalty), MAX(member.loyalty), MIN(member.level), MAX(member.level),
		MIN(member.level_value), MAX(member.level_value)
		FROM marriages m JOIN marriage_members member ON member.marriage_id = m.marriage_id
		GROUP BY m.marriage_id`)
	if err != nil {
		return fmt.Errorf("read marriage progression for normalization: %w", err)
	}
	type progress struct {
		marriageID, loyalty, levelValue          uint32
		level                                    uint16
		memberMinLoyalty, memberMaxLoyalty       uint32
		memberMinLevel, memberMaxLevel           uint16
		memberMinLevelValue, memberMaxLevelValue uint32
	}
	var updates []progress
	for rows.Next() {
		var current progress
		if err = rows.Scan(&current.marriageID, &current.loyalty, &current.level, &current.levelValue,
			&current.memberMinLoyalty, &current.memberMaxLoyalty, &current.memberMinLevel, &current.memberMaxLevel,
			&current.memberMinLevelValue, &current.memberMaxLevelValue); err != nil {
			rows.Close()
			return fmt.Errorf("scan marriage progression: %w", err)
		}
		if current.memberMaxLoyalty > current.loyalty {
			current.loyalty = current.memberMaxLoyalty
		}
		level := marriageLevelForLoyalty(current.loyalty)
		value := marriageLevelValue(level)
		if level == MarriageMaximumLevel && current.loyalty > value {
			value = current.loyalty
		}
		if current.level != level || current.levelValue != value ||
			current.memberMinLoyalty != current.loyalty || current.memberMaxLoyalty != current.loyalty ||
			current.memberMinLevel != level || current.memberMaxLevel != level ||
			current.memberMinLevelValue != value || current.memberMaxLevelValue != value {
			updates = append(updates, current)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate marriage progression: %w", err)
	}
	if err = rows.Close(); err != nil {
		return fmt.Errorf("close marriage progression cursor: %w", err)
	}
	for _, update := range updates {
		level := marriageLevelForLoyalty(update.loyalty)
		value := marriageLevelValue(level)
		if level == MarriageMaximumLevel && update.loyalty > value {
			value = update.loyalty
		}
		if _, err = tx.ExecContext(ctx, `UPDATE marriage_members SET loyalty = ?, level = ?, level_value = ? WHERE marriage_id = ?`,
			update.loyalty, level, value, update.marriageID); err != nil {
			return fmt.Errorf("normalize marriage progression for marriage %d: %w", update.marriageID, err)
		}
		if _, err = tx.ExecContext(ctx, `UPDATE marriages SET loyalty = ?, level = ?, level_value = ? WHERE marriage_id = ?`,
			update.loyalty, level, value, update.marriageID); err != nil {
			return fmt.Errorf("normalize shared marriage progression for marriage %d: %w", update.marriageID, err)
		}
	}
	return nil
}

func normalizePlayerTasksTx(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='player_tasks'`).Scan(&definition); err != nil {
		return fmt.Errorf("inspect player_tasks schema: %w", err)
	}
	if strings.Contains(definition, "BETWEEN 0 AND 3") && strings.Contains(definition, "accepted_unix") {
		return nil
	}
	for _, statement := range []string{
		`DROP INDEX IF EXISTS player_tasks_current`,
		`ALTER TABLE player_tasks RENAME TO player_tasks_legacy`,
		`CREATE TABLE player_tasks (
			uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
			day_key TEXT NOT NULL CHECK (length(day_key) = 10),
			task_id INTEGER NOT NULL CHECK (task_id > 0 AND task_id <= 65535),
			state INTEGER NOT NULL CHECK (state BETWEEN 0 AND 3),
			progress_json TEXT NOT NULL CHECK (length(progress_json) <= 128),
			accepted_unix INTEGER NOT NULL DEFAULT 0 CHECK (accepted_unix BETWEEN 0 AND 4294967295),
			deadline_unix INTEGER NOT NULL DEFAULT 0 CHECK (deadline_unix BETWEEN 0 AND 4294967295),
			created_utc TEXT NOT NULL,
			updated_utc TEXT NOT NULL,
			claimed_utc TEXT,
			PRIMARY KEY (uin, day_key, task_id)
		)`,
		`INSERT INTO player_tasks(uin,day_key,task_id,state,progress_json,created_utc,updated_utc,claimed_utc)
		 SELECT uin,day_key,task_id,state,progress_json,created_utc,updated_utc,claimed_utc FROM player_tasks_legacy`,
		`DROP TABLE player_tasks_legacy`,
		`CREATE INDEX player_tasks_current ON player_tasks(uin, day_key, state, task_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("upgrade player_tasks schema: %w", err)
		}
	}
	return nil
}
