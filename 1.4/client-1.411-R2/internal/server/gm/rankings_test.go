package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMPlayerRankingsEndpoint(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	for uin, courage := range map[uint32]uint32{1000001: 200, 1000002: 800, 1000003: 800} {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = "排行榜玩家"
		profile.GameInfo.ExtPoint = int64(courage)
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/gm/api/rankings?limit=2", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("rankings=%d %s", response.Code, response.Body.String())
	}
	var result persistence.PlayerRankings
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Adventure) != 2 || result.Adventure[0].UIN != 1000002 || result.Adventure[1].UIN != 1000003 {
		t.Fatalf("rankings order/limit=%+v", result.Adventure)
	}
	if result.HistoryAvailable || len(result.YesterdayPoints) != 0 || len(result.YesterdayCourage) != 0 || result.HistoryNote == "" {
		t.Fatalf("new database fabricated yesterday: %+v", result)
	}
	if result.Date != time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60)).AddDate(0, 0, -1).Format("2006-01-02") {
		t.Fatalf("wrong ranking date=%q", result.Date)
	}
	start, startErr := time.Parse(time.RFC3339, result.RecentStartUTC)
	end, endErr := time.Parse(time.RFC3339, result.RecentEndUTC)
	if startErr != nil || endErr != nil || end.Sub(start) != 24*time.Hour || len(result.Hourly) < 24 || len(result.Hourly) > 25 || result.RecentHistoryAvailable {
		t.Fatalf("invalid hourly window/coverage: %+v", result)
	}
	cursor := start
	for _, hour := range result.Hourly {
		if hour.StartUTC != cursor.Format(time.RFC3339) || hour.Points == nil || hour.Courage == nil || hour.HistoryAvailable {
			t.Fatalf("invalid newly enabled hour: %+v", hour)
		}
		var parseErr error
		cursor, parseErr = time.Parse(time.RFC3339, hour.EndUTC)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
	}
	if !cursor.Equal(end) {
		t.Fatal("hour intervals do not cover the full window")
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if _, exists := payload["recent_points"]; exists {
		t.Fatal("unexpected 24-hour total board")
	}
	for _, suffix := range []string{"?limit=0", "?limit=501", "?limit=bad"} {
		response = httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/gm/api/rankings"+suffix, nil))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid limit status=%d", response.Code)
		}
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/gm/api/rankings", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("ranking mutation accepted: %d", response.Code)
	}
}
