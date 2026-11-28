package gm

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestSignedCourageGMCanSetDebtAndRejectOverflow(t *testing.T) {
	reloads := 0
	server, store := penaltyTestServer(t, func(uint32) { reloads++ })
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = 100000
	profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	previous := int64(0)
	for _, points := range []int64{-12345, game.MinAdventureExperience, 0, game.MaxAdventureExperience,
		game.MinAdventureExperience - 1, game.MaxAdventureExperience + 1} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/accounts/1000001",
			bytes.NewBufferString(fmt.Sprintf(`{"adventure_points":%d}`, points)))
		request.Header.Set("Content-Type", "application/json")
		server.Handler().ServeHTTP(response, request)
		valid := points >= game.MinAdventureExperience && points <= game.MaxAdventureExperience
		want := http.StatusBadRequest
		if valid {
			want, previous = http.StatusOK, points
		}
		loaded, err := store.Load(t.Context(), uin)
		if response.Code != want || err != nil || loaded.GameInfo.ExtPoint != previous || loaded.GameInfo.Point != 100000 {
			t.Fatalf("GM %d: status%d, balance%+v, %v, body%s", points, response.Code, loaded.GameInfo, err, response.Body.String())
		}
	}
	if reloads != 4 {
		t.Fatalf("successful changes must reload online profile once: %d", reloads)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1/gm/api/accounts/1000001", bytes.NewBufferString(`{"points":-1}`))
	request.Header.Set("Content-Type", "application/json")
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatal("competitive points unexpectedly became signed")
	}
}

func TestSignedCourageRegistrationStillRejectsNegativeInitialValue(t *testing.T) {
	settings := Settings{RegistrationInitial: RegistrationInitial{AdventurePoints: -1}}
	if _, err := normalizeSettings(settings); err == nil {
		t.Fatal("registration granted a negative initial courage")
	}
}
