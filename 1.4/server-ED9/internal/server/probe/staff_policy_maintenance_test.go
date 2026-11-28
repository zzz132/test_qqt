package probe

import (
	"database/sql"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestStaffMaintenancePaysOfflineAndReloadsOnlineMonthlyRole(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "staff.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, uin := range []uint32{1, 2} {
		p := game.DefaultPlayerProfile()
		p.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityStreamer | game.IdentityPatrol))
		p.GameInfo.Money = 0
		if err := store.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := store.Load(t.Context(), 1)
	session := &connectionSession{UIN: 1, Profile: p}
	session.liveUIN.Store(1)
	server := &Server{playerStore: store, playerService: service, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{nil: session}}
	server.reconcileStaffPolicies(time.Now())
	for _, uin := range []uint32{1, 2} {
		got, _ := store.Load(t.Context(), uin)
		if got.GameInfo.Money != 45000 {
			t.Fatalf("online/offline pay %d=%d", uin, got.GameInfo.Money)
		}
	}
	if session.Profile.GameInfo.Money != 45000 {
		t.Fatal("online balance not refreshed")
	}
	server.reconcileStaffPolicies(time.Now().AddDate(0, 1, 0))
	if session.Profile.Identity != game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)) {
		t.Fatal("online streamer identity survived month boundary")
	}
	if session.Profile.GameInfo.Money != 65000 {
		t.Fatal("monthly reset must precede salary")
	}
}

func TestCaptainMaintenanceUpdatesAnOnlineSessionAtBeijingMidnight(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "captain.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain))
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	session := &connectionSession{UIN: 1, Profile: loaded}
	session.liveUIN.Store(1)
	server := &Server{playerStore: store, playerService: service, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{nil: session}}
	monday := game.NewbieWeekStart(time.Now()).AddDate(0, 0, 7)
	server.reconcileStaffPolicies(monday.Add(-time.Second))
	if session.Profile.Identity&uint32(game.IdentityAntiCheatCaptain) == 0 {
		t.Fatal("captain was demoted before the term ended")
	}
	server.reconcileStaffPolicies(monday)
	if want := game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)); session.Profile.Identity != want {
		t.Fatalf("online identity after midnight = %#x, want %#x", session.Profile.Identity, want)
	}
}

func TestNewbieWeeklyMaintenanceProjectsOnlineRoleAndPaysOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newbie-maintenance.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 0
	profile.GameInfo.ExtPoint = 3_000_000_000
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-10-26',201,1)`,
		`INSERT INTO player_newbie_point_ledger(game_id,uin,week_start,points,newbie_count,awarded_unix,points_after) VALUES(900,1,'2026-10-26',201,1,1,201)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	loaded, _ := store.Load(t.Context(), 1)
	session := &connectionSession{UIN: 1, Profile: loaded}
	session.liveUIN.Store(1)
	server := &Server{playerStore: store, playerService: service, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{nil: session}}
	at := time.Date(2026, 11, 2, 0, 0, 30, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	server.reconcileStaffPolicies(at)
	if session.Profile.NewbieRole != uint8(game.NewbieRoleGuardian) || session.Profile.Identity&game.NewbieColorIdentity(game.NewbieRoleGuardian) == 0 {
		t.Fatalf("online guardian projection = role %d identity %#x", session.Profile.NewbieRole, session.Profile.Identity)
	}
	if session.Profile.GameInfo.Money != 10000 {
		t.Fatalf("guardian salary = %d, want 10000", session.Profile.GameInfo.Money)
	}
	server.reconcileStaffPolicies(at.Add(time.Minute))
	if session.Profile.GameInfo.Money != 10000 {
		t.Fatalf("same-day salary repeated: %d", session.Profile.GameInfo.Money)
	}
}

func TestCaptainCanMuteOrdinaryPlayerWithoutGainingAdministratorRank(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "staff.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for uin, role := range map[uint32]game.PlayerIdentity{1: game.IdentityAntiCheatCaptain, 2: 0, 3: game.IdentityNetAdmin} {
		p := game.DefaultPlayerProfile()
		p.Identity = game.IdentityWithStaffPerks(uint32(role))
		if err := store.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := store.Load(t.Context(), 1)
	actor := &connectionSession{UIN: 1, Profile: p}
	server := &Server{playerStore: store, logWriter: io.Discard}
	if !staffCanKickAnyone(p.Identity) || !staffCanModerateChat(p.Identity) {
		t.Fatal("patrol controls not inherited")
	}
	if staffBypassesRoomPassword(p.Identity) {
		t.Fatal("captain inherited administrator-only password bypass")
	}
	if _, err := server.runStaffMuteCommand(staffMuteRequest{TargetUIN: 2, Hours: 1, Reason: "test"}, actor); err != nil {
		t.Fatal(err)
	}
	target, _ := store.Load(t.Context(), 2)
	if target.MutedUntil <= time.Now().Unix() {
		t.Fatal("mute not persisted")
	}
	if _, err := server.runStaffMuteCommand(staffMuteRequest{TargetUIN: 3, Hours: 1, Reason: "test"}, actor); err == nil {
		t.Fatal("captain gained authority over administrator")
	}
}
