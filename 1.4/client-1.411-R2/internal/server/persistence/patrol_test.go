package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestLegacyPatrolAuditAcceptsStaffSpectatorsAndPreservesHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-patrol.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// This is the pre-staff-spectator schema, deliberately independent of the
	// production definition so a missing upgrade also fails this test.
	_, err = db.Exec(`CREATE TABLE moderation_actions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		actor_uin INTEGER NOT NULL,
		actor_authority TEXT NOT NULL CHECK (actor_authority IN ('inspector', 'senior_gm', 'system')),
		action TEXT NOT NULL CHECK (length(action) > 0 AND length(action) <= 32),
		target_uin INTEGER NOT NULL DEFAULT 0,
		room_id INTEGER NOT NULL DEFAULT 0,
		duration_seconds INTEGER NOT NULL DEFAULT 0,
		reason TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 200),
		created_unix INTEGER NOT NULL
	)`)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	legacy := &PlayerStore{db: db}
	for index, authority := range []string{"inspector", "senior_gm", "system"} {
		if err := legacy.RecordPatrolAction(t.Context(), ModerationAction{
			ActorUIN: uint32(index + 1), ActorAuthority: authority, Action: "spectator_join",
			RoomID: 63, Reason: "保留旧旁观记录", CreatedUnix: 123,
		}); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	before, err := legacy.ModerationActions(t.Context(), 10)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	for _, statement := range []string{
		`INSERT INTO moderation_actions(id, actor_uin, actor_authority, action, reason, created_unix) VALUES(1000, 1, 'system', 'test', 'sequence', 1)`,
		`DELETE FROM moderation_actions WHERE id = 1000`,
	} {
		if _, err := db.Exec(statement); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	after, err := store.ModerationActions(t.Context(), 10)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("old audit records changed: before=%+v after=%+v err=%v", before, after, err)
	}
	for _, authority := range []string{"net_admin", "patrol"} {
		if err := store.RecordPatrolAction(t.Context(), ModerationAction{
			ActorUIN: 4, ActorAuthority: authority, Action: "spectator_join", RoomID: 63, Reason: "只读旁观",
		}); err != nil {
			t.Fatal(err)
		}
	}
	after, err = store.ModerationActions(t.Context(), 10)
	if err != nil || len(after) != 5 || after[0].ID != 1002 || after[1].ID != 1001 {
		t.Fatalf("upgraded audit sequence = %+v, %v", after, err)
	}
	var indexCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'moderation_actions_created'`).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("audit history index missing: %d, %v", indexCount, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reopened, err := store.ModerationActions(t.Context(), 10)
	if err != nil || !reflect.DeepEqual(after, reopened) {
		t.Fatalf("reopening changed audit history: %+v, %v", reopened, err)
	}
}

func TestPatrolAuthorityMuteAndBanPolicy(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "patrol.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, uin := range []uint32{1, 2, 3} {
		if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetAuthority(ctx, 1, AuthorityInspector); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyPatrolMute(ctx, 1, 2, AuthorityInspector, time.Hour, "刷屏"); err == nil {
		t.Fatal("mute without prior warning succeeded")
	}
	if warnings, err := store.RecordPatrolWarning(ctx, 1, 2, AuthorityInspector, "请停止刷屏"); err != nil || warnings != 1 {
		t.Fatalf("warning = %d, %v", warnings, err)
	}
	if _, err := store.ApplyPatrolMute(ctx, 1, 2, AuthorityInspector, 12*time.Hour, "警告后仍刷屏"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyPatrolMute(ctx, 1, 2, AuthorityInspector, 12*time.Hour+time.Second, "过长"); err == nil {
		t.Fatal("mute longer than 12 hours succeeded")
	}
	if _, err := store.ApplyPatrolBan(ctx, 1, 2, AuthorityInspector, 8*24*time.Hour, false, "外挂"); err == nil {
		t.Fatal("inspector ban longer than seven days succeeded")
	}
	if _, err := store.ApplyPatrolBan(ctx, 1, 2, AuthorityInspector, 0, true, "外挂"); err == nil {
		t.Fatal("inspector permanent ban succeeded")
	}
	if err := store.SetAuthority(ctx, 3, AuthoritySeniorGM); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyPatrolBan(ctx, 3, 2, AuthoritySeniorGM, 0, true, "复核确认外挂"); err != nil {
		t.Fatal(err)
	}
	state, err := store.ManualModeration(ctx, 2)
	if err != nil || !state.Permanent || state.MutedUntil == 0 {
		t.Fatalf("manual moderation = %+v, %v", state, err)
	}
	actions, err := store.ModerationActions(ctx, 20)
	if err != nil || len(actions) != 3 {
		t.Fatalf("actions = %+v, %v", actions, err)
	}
}
