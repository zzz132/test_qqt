package gm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMRegistrationRewardTemplateBoundsAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	settings := NewSettingsStore(path)
	server := &Server{settings: settings, itemByID: map[uint32]itemcatalog.Entry{20044: {ID: 20044}, 28047: {ID: 28047}}}
	call := func(method, body string) *httptest.ResponseRecorder {
		result := httptest.NewRecorder()
		server.Handler().ServeHTTP(result, httptest.NewRequest(method, "/gm/api/registration-reward", strings.NewReader(body)))
		return result
	}
	result := call(http.MethodGet, "")
	var initial persistence.RegistrationRewardTemplate
	if result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), &initial) != nil || initial.Enabled || initial.Money != 0 || len(initial.Items) != 0 {
		t.Fatalf("default=%d %s", result.Code, result.Body.String())
	}
	before := settings.Snapshot()
	result = call(http.MethodPut, `{"enabled":true,"money":25,"items":[{"item_id":20044,"quantity":2},{"item_id":28047,"quantity":1}]}`)
	if result.Code != http.StatusOK {
		t.Fatalf("save=%d %s", result.Code, result.Body.String())
	}
	loaded, err := LoadSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	reward := loaded.Snapshot().RegistrationReward
	if !reward.Enabled || reward.Money != 25 || len(reward.Items) != 2 {
		t.Fatalf("persisted=%+v", reward)
	}
	after := settings.Snapshot()
	after.RegistrationReward = before.RegistrationReward
	if !reflect.DeepEqual(before, after) {
		t.Fatal("template endpoint modified unrelated settings")
	}
	valid := settings.Snapshot().RegistrationReward
	for _, body := range []string{`{"enabled":true}`, `{"enabled":true,"money":100000000}`, `{"enabled":true,"items":[{"item_id":19999,"quantity":1}]}`, `{"enabled":true,"items":[{"item_id":20044,"quantity":0}]}`, `{"enabled":true,"items":[{"item_id":20044,"quantity":1},{"item_id":20044,"quantity":2}]}`, `{"enabled":true,"items":[{"item_id":20044,"quantity":100000}]}`} {
		if result := call(http.MethodPut, body); result.Code != http.StatusBadRequest {
			t.Fatalf("invalid=%s status=%d", body, result.Code)
		}
		if !reflect.DeepEqual(settings.Snapshot().RegistrationReward, valid) {
			t.Fatal("invalid write changed template")
		}
	}
	snapshot := settings.Snapshot()
	snapshot.RegistrationReward.Items[0].Quantity = 999
	if settings.Snapshot().RegistrationReward.Items[0].Quantity != 2 {
		t.Fatal("snapshot aliases stored template")
	}
	input := settings.Snapshot()
	if err := settings.Update(input); err != nil {
		t.Fatal(err)
	}
	input.RegistrationReward.Items[0].Quantity = 888
	if settings.Snapshot().RegistrationReward.Items[0].Quantity != 2 {
		t.Fatal("update aliases caller template")
	}
	if result := call(http.MethodPost, `{}`); result.Code != http.StatusMethodNotAllowed {
		t.Fatal("unexpected method accepted")
	}
}

func TestGMRegistrationRewardRejectsCombinedBalanceOverflow(t *testing.T) {
	settings := NewSettingsStore("")
	snapshot := settings.Snapshot()
	snapshot.RegistrationInitial.Money = game.MaxGameMoney
	if err := settings.Update(snapshot); err != nil {
		t.Fatal(err)
	}
	snapshot.RegistrationReward = persistence.RegistrationRewardTemplate{Enabled: true, Money: 1}
	if err := settings.Update(snapshot); err == nil {
		t.Fatal("initial money plus gift overflow accepted")
	}
	if settings.Snapshot().RegistrationReward.Enabled {
		t.Fatal("invalid gift published")
	}
}

func TestGMRegistrationRewardSaveFailureKeepsPublishedTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	settings := NewSettingsStore(path)
	original := persistence.RegistrationRewardTemplate{Enabled: true, Money: 25}
	if err := settings.UpdateRegistrationReward(original); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A regular file cannot become the parent directory of another settings file.
	settings.path = filepath.Join(path, "blocked.json")
	server := &Server{settings: settings}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/gm/api/registration-reward", strings.NewReader(`{"enabled":true,"money":99}`)))
	if response.Code != http.StatusInternalServerError || !reflect.DeepEqual(settings.Snapshot().RegistrationReward, original) {
		t.Fatalf("failed save published template: status=%d value=%+v", response.Code, settings.Snapshot().RegistrationReward)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("failed save changed the original settings file")
	}
}

func TestGMRegistrationRewardInterleavedSettingsPreserveBothDirections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := NewSettingsStore(path)
	first := persistence.RegistrationRewardTemplate{Enabled: true, Money: 10, Items: []persistence.RewardItem{{ItemID: 20044, Quantity: 1}}}
	if err := store.UpdateRegistrationReward(first); err != nil {
		t.Fatal(err)
	}
	// Ordinary settings begin with A; the dedicated editor then commits B.
	// Committing that older ordinary snapshot must preserve B in memory/disk.
	staleGeneral := store.Snapshot()
	staleGeneral.ExperienceMultiplier = 3
	newer := first.Clone()
	newer.Money = 25
	newer.Items[0].Quantity = 2
	if err := store.UpdateRegistrationReward(newer); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateGeneralSettings(staleGeneral); err != nil {
		t.Fatal(err)
	}
	assertState := func(wantMoney uint32, wantXP float64) {
		t.Helper()
		for _, settings := range []Settings{store.Snapshot(), func() Settings {
			loaded, err := LoadSettings(path)
			if err != nil {
				t.Fatal(err)
			}
			return loaded.Snapshot()
		}()} {
			if settings.RegistrationReward.Money != wantMoney || settings.ExperienceMultiplier != wantXP || settings.RegistrationReward.Items[0].Quantity != 2 {
				t.Fatalf("lost interleaved state: %+v", settings)
			}
		}
	}
	assertState(25, 3)
	// Reverse direction: the template editor has an old template snapshot;
	// ordinary settings commit first. Its later template-only commit keeps XP.
	staleTemplate := store.Snapshot().RegistrationReward.Clone()
	latestGeneral := store.Snapshot()
	latestGeneral.ExperienceMultiplier = 4
	if err := store.UpdateGeneralSettings(latestGeneral); err != nil {
		t.Fatal(err)
	}
	staleTemplate.Money = 30
	if err := store.UpdateRegistrationReward(staleTemplate); err != nil {
		t.Fatal(err)
	}
	assertState(30, 4)
	// Exercise the actual ordinary endpoint, which must use the guarded setter.
	server := &Server{settings: store}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPut, "/gm/api/settings", strings.NewReader(`{"experience_multiplier":5}`)))
	if response.Code != http.StatusOK {
		t.Fatalf("settings response=%d %s", response.Code, response.Body.String())
	}
	assertState(30, 5)
}
