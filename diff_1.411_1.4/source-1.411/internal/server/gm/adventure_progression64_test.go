package gm

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestGMEditCourageAboveDWORDAndRejectFortyLevelOverflow(t *testing.T) {
	server, store := penaltyTestServer(t, nil)
	const uin uint32 = 1000001
	if err := store.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	for _, points := range []int64{game.AdventureRanks()[35].MinPoints, game.FinalAdventureLevelPoints, game.FinalAdventureLevelPoints + 1, game.MaxAdventureExperience, game.MaxAdventureExperience + 1} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/accounts/1000001",
			bytes.NewBufferString(fmt.Sprintf(`{"adventure_points":%d}`, points)))
		request.Header.Set("Content-Type", "application/json")
		server.Handler().ServeHTTP(response, request)
		want := http.StatusOK
		if points > game.MaxAdventureExperience {
			want = http.StatusBadRequest
		}
		if response.Code != want {
			t.Fatalf("GM courage %d status %d: %s", points, response.Code, response.Body.String())
		}
		loaded, err := store.Load(t.Context(), uin)
		expectPoints := min(points, game.MaxAdventureExperience)
		if err != nil || loaded.GameInfo.ExtPoint != expectPoints {
			t.Fatalf("GM courage truncated/invalid mutation: %d / %v", loaded.GameInfo.ExtPoint, err)
		}
	}
}
