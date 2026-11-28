package gm

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestSettingsStoreLoadsAndPersistsClientRegistration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gm-settings.json")
	if err := os.WriteFile(path, []byte(`{"client_registration_enabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.Snapshot().ClientRegistrationEnabled {
		t.Fatal("client registration was enabled unexpectedly")
	}
	if got := store.Snapshot().ClientRegistrationDisabledMessage; got != DefaultClientRegistrationDisabledMessage {
		t.Fatalf("default registration message = %q", got)
	}
	if err := store.Update(Settings{ClientRegistrationEnabled: true, ClientRegistrationDisabledMessage: "请联系管理员开通"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Snapshot().ClientRegistrationEnabled {
		t.Fatal("client registration update was not persisted")
	}
	if got := reloaded.Snapshot().ClientRegistrationDisabledMessage; got != "请联系管理员开通" {
		t.Fatalf("registration message = %q", got)
	}
}

func TestSettingsAPIReadsAndUpdatesClientRegistration(t *testing.T) {
	store := NewSettingsStore("")
	server := &Server{settings: store}
	handler := server.Handler()

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/gm/api/settings", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET settings status = %d: %s", get.Code, get.Body.String())
	}
	var initial Settings
	if err := json.Unmarshal(get.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.ClientRegistrationEnabled {
		t.Fatal("default client registration setting was enabled")
	}
	if initial.ClientRegistrationDisabledMessage != DefaultClientRegistrationDisabledMessage {
		t.Fatalf("default client registration message = %q", initial.ClientRegistrationDisabledMessage)
	}

	put := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(`{"client_registration_enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(put, request)
	if put.Code != http.StatusOK || !store.Snapshot().ClientRegistrationEnabled {
		t.Fatalf("PUT settings status/store = %d/%+v: %s", put.Code, store.Snapshot(), put.Body.String())
	}
	putMessage := httptest.NewRecorder()
	messageRequest := httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(`{"client_registration_disabled_message":"请联系 GM 管理员"}`))
	messageRequest.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(putMessage, messageRequest)
	if putMessage.Code != http.StatusOK || store.Snapshot().ClientRegistrationDisabledMessage != "请联系 GM 管理员" {
		t.Fatalf("PUT registration message status/store = %d/%+v: %s", putMessage.Code, store.Snapshot(), putMessage.Body.String())
	}
	putAgain := httptest.NewRecorder()
	booleanAgainRequest := httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(`{"client_registration_enabled":false}`))
	booleanAgainRequest.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(putAgain, booleanAgainRequest)
	if putAgain.Code != http.StatusOK {
		t.Fatalf("second boolean PUT status = %d: %s", putAgain.Code, putAgain.Body.String())
	}
	if got := store.Snapshot().ClientRegistrationDisabledMessage; got != "请联系 GM 管理员" {
		t.Fatalf("boolean update cleared registration message = %q", got)
	}
}

func TestExperienceMultiplierAPIValidation(t *testing.T) {
	store := NewSettingsStore("")
	handler := (&Server{settings: store}).Handler()
	put := func(body string) int {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return recorder.Code
	}
	if store.Snapshot().ExperienceMultiplier != 1 {
		t.Fatal("default experience multiplier is not 1")
	}
	if code := put(`{"experience_multiplier":2.5}`); code != http.StatusOK || store.Snapshot().ExperienceMultiplier != 2.5 {
		t.Fatalf("update status = %d, multiplier = %v", code, store.Snapshot().ExperienceMultiplier)
	}
	for _, body := range []string{`{"experience_multiplier":0}`, `{"experience_multiplier":100.01}`, `{"experience_multiplier":1.234}`} {
		if code := put(body); code != http.StatusBadRequest {
			t.Fatalf("invalid %s returned %d", body, code)
		}
	}
	if store.Snapshot().ExperienceMultiplier != 2.5 {
		t.Fatal("invalid update changed experience multiplier")
	}
}

func TestCourageExperienceSettingsAreSeparateAndValidated(t *testing.T) {
	store := NewSettingsStore("")
	handler := (&Server{settings: store}).Handler()
	put := func(body string) int {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return recorder.Code
	}
	if store.Snapshot().CourageExperienceMultiplier != 1 {
		t.Fatal("default courage multiplier must be 1")
	}
	if code := put(`{"experience_multiplier":5}`); code != http.StatusOK || store.Snapshot().CourageExperienceMultiplier != 1 {
		t.Fatal("competitive update changed courage", code)
	}
	if code := put(`{"courage_experience_multiplier":2.5}`); code != http.StatusOK || store.Snapshot().ExperienceMultiplier != 5 {
		t.Fatal("courage update changed competitive setting", code)
	}
	for _, body := range []string{`{"courage_experience_multiplier":0}`, `{"courage_experience_multiplier":100.01}`, `{"courage_experience_multiplier":-1}`, `{"courage_experience_multiplier":1.234}`} {
		if code := put(body); code != http.StatusBadRequest {
			t.Fatal(body, code)
		}
	}
	if store.Snapshot().CourageExperienceMultiplier != 2.5 {
		t.Fatal("invalid update changed live courage multiplier")
	}
}

func TestLegacySettingsPreserveCourageBaselineBeforeIndependentUpdates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"experience_multiplier":5}`), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	current := store.Snapshot()
	if current.ExperienceMultiplier != 5 || current.CourageExperienceMultiplier != 5 {
		t.Fatal("legacy courage baseline changed", current)
	}
	current.ExperienceMultiplier = 2
	if err := store.Update(current); err != nil {
		t.Fatal(err)
	}
	reloaded, err := LoadSettings(path)
	if err != nil || reloaded.Snapshot().ExperienceMultiplier != 2 || reloaded.Snapshot().CourageExperienceMultiplier != 5 {
		t.Fatal("separate settings did not survive reload", err)
	}
}

func TestCompetitivePointCapsAPI(t *testing.T) {
	store := NewSettingsStore("")
	handler := (&Server{settings: store}).Handler()
	initial := store.Snapshot()
	if initial.CompetitiveBossSmallPointCap != 900 || initial.CompetitiveBossLargePointCap != 1800 ||
		initial.CompetitiveOrdinaryPointCap != 300 || initial.CompetitiveDailyPointCap != 9_999_999 {
		t.Fatalf("default competitive caps = %+v", initial)
	}
	put := func(body string) int {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body)))
		return recorder.Code
	}
	if code := put(`{"competitive_boss_small_point_cap":700,"competitive_boss_large_point_cap":1400,"competitive_ordinary_point_cap":250,"competitive_daily_point_cap":9999999}`); code != http.StatusOK {
		t.Fatalf("update status = %d", code)
	}
	updated := store.Snapshot()
	if updated.CompetitiveBossSmallPointCap != 700 || updated.CompetitiveBossLargePointCap != 1400 || updated.CompetitiveOrdinaryPointCap != 250 {
		t.Fatalf("updated competitive caps = %+v", updated)
	}
	for _, body := range []string{`{"competitive_boss_small_point_cap":0}`, `{"competitive_ordinary_point_cap":1000001}`, `{"competitive_daily_point_cap":0}`} {
		if code := put(body); code != http.StatusBadRequest {
			t.Fatalf("invalid %s returned %d", body, code)
		}
	}
}

func TestRegistrationModeAndLimitAPI(t *testing.T) {
	store := NewSettingsStore("")
	handler := (&Server{settings: store}).Handler()
	put := func(body string) int {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(body))
		handler.ServeHTTP(recorder, request)
		return recorder.Code
	}
	if code := put(`{"registration_mode":"approval","registration_ip_limit":3,"registration_approval_message":"等待审核"}`); code != http.StatusOK {
		t.Fatalf("update status = %d", code)
	}
	settings := store.Snapshot()
	if settings.RegistrationMode != RegistrationApproval || settings.RegistrationIPLimit != 3 || settings.RegistrationApprovalMessage != "等待审核" {
		t.Fatalf("updated settings = %+v", settings)
	}
	if code := put(`{"registration_mode":"invalid"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid mode status = %d", code)
	}
	if code := put(`{"registration_ip_limit":1001}`); code != http.StatusBadRequest {
		t.Fatalf("invalid limit status = %d", code)
	}
}

func TestRegistrationInitialValidationAndApply(t *testing.T) {
	store := NewSettingsStore("")
	initial := RegistrationInitial{Degree: 7, Points: 10000, AdventurePoints: 573, Money: 1234,
		Wins: 5, Losses: 3, Draws: 2, BunModeLevel: 2, MatchModeLevel: 3, HeroModeLevel: 7,
		Identity: uint32(game.IdentityPurpleDiamond)}
	if err := store.Update(Settings{RegistrationInitial: initial}); err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	store.Snapshot().RegistrationInitial.Apply(&profile)
	if profile.GameInfo.Degree != 7 || profile.GameInfo.Point != 10000 || profile.GameInfo.ExtPoint != 573 ||
		profile.GameInfo.Money != 1234 || profile.GameInfo.WinNum != 5 || profile.GameInfo.LossNum != 3 ||
		profile.GameInfo.EqualNum != 2 || profile.Identity != initial.Identity {
		t.Fatalf("initial profile = %+v", profile)
	}
	if len(profile.PatternPoints) != 3 || profile.PatternPoints[0].PatternLevel != 2 ||
		profile.PatternPoints[1].PatternLevel != 3 || profile.PatternPoints[2].PatternLevel != 7 {
		t.Fatalf("initial modes = %+v", profile.PatternPoints)
	}
	initial.Points = 0
	if err := store.Update(Settings{RegistrationInitial: initial}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("inconsistent degree and points accepted: %v", err)
	}
}

func TestRegistrationReviewAPI(t *testing.T) {
	players, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer players.Close()
	verifier, err := accountauth.NewVerifierWithReader("register8", bytes.NewReader(bytes.Repeat([]byte{1}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "审批用户"
	if err := players.SubmitRegistration(t.Context(), 1001, "192.0.2.1", profile, verifier, 1, true); err != nil {
		t.Fatal(err)
	}
	handler := (&Server{store: players, settings: NewSettingsStore("")}).Handler()
	list := httptest.NewRecorder()
	handler.ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/gm/api/registrations", nil))
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "审批用户") {
		t.Fatalf("list = %d %s", list.Code, list.Body.String())
	}
	approve := httptest.NewRecorder()
	handler.ServeHTTP(approve, httptest.NewRequest(http.MethodPost, "/gm/api/registrations/1001/approve", nil))
	if approve.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", approve.Code, approve.Body.String())
	}
	if _, _, err := players.PasswordParameters(t.Context(), 1001); err != nil {
		t.Fatalf("approved account: %v", err)
	}
	again := httptest.NewRecorder()
	handler.ServeHTTP(again, httptest.NewRequest(http.MethodPost, "/gm/api/registrations/1001/approve", nil))
	if again.Code != http.StatusConflict {
		t.Fatalf("duplicate approval = %d", again.Code)
	}
}
