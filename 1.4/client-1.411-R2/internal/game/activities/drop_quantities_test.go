package activities

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestActivityDropQuantityBeijingAndJSON(t *testing.T) {
	var rule DropRule
	if err := json.Unmarshal([]byte(`{"quantity":2,"saturday_quantity":0}`), &rule); err != nil {
		t.Fatal(err)
	}
	friday := time.Date(2026, 11, 20, 15, 59, 59, 0, time.UTC)
	for _, test := range []struct {
		at   time.Time
		want uint32
	}{
		{friday, 2},
		{friday.Add(time.Second), 0},
		{friday.Add(24 * time.Hour), 0},
		{friday.Add(24*time.Hour + time.Second), 2},
		{friday.Add(48*time.Hour + time.Second), 2},
	} {
		if got := rule.QuantityAt(test.at); got != test.want {
			t.Fatalf("%v: got %d, want %d", test.at, got, test.want)
		}
	}
	encoded, err := json.Marshal(rule)
	if err != nil || !strings.Contains(string(encoded), `"saturday_quantity":0`) || strings.Contains(string(encoded), "sunday_quantity") {
		t.Fatalf("omitted and explicit zero: %s, %v", encoded, err)
	}
}

func TestStarfleeceActivityAdditionalSourcesDefaultZero(t *testing.T) {
	config := StarfleeceActivity()
	if err := config.Validate(); err != nil {
		t.Fatal(err)
	}
	saturday := time.Date(2026, 11, 21, 0, 0, 0, 0, Beijing)
	check := func(rule DropRule, ok bool) {
		t.Helper()
		if !ok || rule.ItemID != StarfleeceStarID || rule.Quantity != 0 || rule.QuantityAt(saturday) != 0 {
			t.Fatalf("default source: %+v", rule)
		}
	}
	check(config.Drop(SourceCompetitive))
	for _, route := range AdventureRoutes() {
		check(config.AdventureDrop(route.ID, SourceAdventureCandy))
	}
	if config.AddStarfleeceDropSources() {
		t.Fatal("existing rules reseeded")
	}
}
