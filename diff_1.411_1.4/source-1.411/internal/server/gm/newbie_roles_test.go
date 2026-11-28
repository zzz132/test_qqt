package gm

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestNewbieRolesGMViewIsReadOnlyAndReturnsRolesAndLeaderboard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gm-newbie.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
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
		`INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,5,'2026-11-02',201,1)`,
		`INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-10-26',201,1)`,
		`INSERT INTO player_newbie_point_ledger(game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after) VALUES(910,1,'2026-10-26',201,1,1,1000000000,201)`,
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{store: store}
	request := httptest.NewRequest(http.MethodGet, "/gm/api/newbie-roles?week=2026-10-26", nil)
	recorder := httptest.NewRecorder()
	server.handleNewbieRoles(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Week        string                               `json:"week"`
		Roles       []persistence.NewbieRoleRecord       `json:"roles"`
		Leaderboard []persistence.NewbieLeaderboardEntry `json:"leaderboard"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Week != "2026-10-26" || len(response.Roles) != 1 || response.Roles[0].Role != uint8(game.NewbieRoleGuardian) || len(response.Leaderboard) != 1 || response.Leaderboard[0].Points != 201 {
		t.Fatalf("response = %+v", response)
	}
	// A client cannot write a role/point through this endpoint.
	post := httptest.NewRequest(http.MethodPost, "/gm/api/newbie-roles", nil)
	recorder = httptest.NewRecorder()
	server.handleNewbieRoles(recorder, post)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d", recorder.Code)
	}
	// Invalid week/non-Monday is rejected.
	bad := httptest.NewRequest(http.MethodGet, "/gm/api/newbie-roles?week=2026-10-27", nil)
	recorder = httptest.NewRecorder()
	server.handleNewbieRoles(recorder, bad)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad week status = %d", recorder.Code)
	}
}
