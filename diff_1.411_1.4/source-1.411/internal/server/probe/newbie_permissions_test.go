package probe

import (
	"database/sql"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestGuardianGetsReadOnlyWatchButNotModeration(t *testing.T) {
	server, sessions, _, path := adventurePenaltyParty(t, 1)
	uin := sessions[0].UIN
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(?,5,'2026-11-02',201,1)`, uin); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.ReconcileStaffPolicyAccount(t.Context(), uin, time.Now()); err != nil {
		t.Fatal(err)
	}
	authority, err := server.patrolWatchAuthority(uin)
	if err != nil || authority != "newbie_guardian" {
		t.Fatalf("guardian watch authority = %q %v", authority, err)
	}
	if _, err := server.patrolAuthority(uin); err == nil {
		t.Fatal("guardian gained moderation authority")
	}
}

func TestGuardianCannotBeKickedByOwnerButStaffKeepsAuthority(t *testing.T) {
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, 2); err != nil {
		t.Fatal(err)
	}
	memberProfile := game.DefaultPlayerProfile()
	memberProfile.PlayerID = 2
	memberProfile.NewbieRole = uint8(game.NewbieRoleGuardian)
	member := &connectionSession{UIN: 1_000_002, Profile: memberProfile}
	member.setUIN(member.UIN)
	if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, member.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	member.setRoomID(owner.RoomID)
	member.worldUIN = member.UIN
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	server.liveSessions[serverSide] = member

	request := kickOffRequestPacket(t, owner, member)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "owner", request)
	if !result.handled || result.result != "qqt_room_kick_rejected_guardian_protected" {
		t.Fatalf("owner kick of guardian = %+v", result)
	}
	// A patrol remains a higher authority and may still remove the guardian.
	owner.Profile.Identity = uint32(game.IdentityPatrol)
	result = server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "owner", request)
	if !result.handled || result.result == "qqt_room_kick_rejected_guardian_protected" {
		t.Fatalf("patrol lost kick authority over guardian: %+v", result)
	}
}

func TestNewbieCommandShowsRoleAndLeaderboard(t *testing.T) {
	server, sessions, _, path := adventurePenaltyParty(t, 1)
	uin := sessions[0].UIN
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,5,'2026-11-02',201,1)`,
		`INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-10-26',201,1)`,
		`INSERT INTO player_newbie_point_ledger(game_id,uin,week_start,points,newbie_count,awarded_unix,points_after) VALUES(901,1,'2026-10-26',201,1,1,201)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	// Use a player-facing UIN that exists in local_players.
	if _, err := db.ExecContext(t.Context(), `UPDATE player_newbie_roles SET uin=? WHERE uin=1`, uin); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE player_newbie_week_points SET uin=? WHERE uin=1`, uin); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `UPDATE player_newbie_point_ledger SET uin=? WHERE uin=1`, uin); err != nil {
		t.Fatal(err)
	}
	message, _ := server.executeNewbieCommand(sessions[0], []string{"newbie"})
	if !strings.Contains(message, "萌新守护神") || !strings.Contains(message, "萌新周报") {
		t.Fatalf("newbie command message = %q", message)
	}
}

func TestNewbieCommandRejectsClientSuppliedRoleOrPoints(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 1)
	for _, command := range [][]string{
		{"newbie", "set", "guardian"},
		{"newbie", "points", "999"},
	} {
		message, _ := server.executeNewbieCommand(sessions[0], command)
		if !strings.Contains(message, "用法") {
			t.Fatalf("illegal newbie command %v accepted: %q", command, message)
		}
	}
}
