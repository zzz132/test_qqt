package activities

import (
	"encoding/json"
	"reflect"
	"testing"
)

func bossTestConfig() Config {
	c := DefaultConfigs()[0]
	c.BossDrops = &BossDropConfig{Bosses: []BossDropRule{{BossID: "sailor", Enabled: true, MinRealPlayers: 1, Drops: []BossDropItem{
		{ID: "candy", Enabled: true, QuotaSource: SourceBoss5, ItemID: CandyID, ChanceBPS: 1234, Quantity: 3},
		{ID: "box", Enabled: true, QuotaSource: SourceBossHigh, ItemID: GiftBoxID, ChanceBPS: 6000, Quantity: 2, MinRealPlayers: 2},
	}}}}
	return c
}
func TestActivityBossRulesResolveAndRetainLegacy(t *testing.T) {
	c := DefaultConfigs()[0]
	c.BossDrops = nil
	c.DropSources[1].BossIDs = []string{"sailor"}
	if !reflect.DeepEqual(c.BossSources("sailor"), []string{SourceBoss5}) {
		t.Fatal("legacy changed")
	}
	c = bossTestConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	sources := c.BossSources("sailor")
	if len(sources) != 2 || len(c.BossSources("ghost_griffin")) != 0 {
		t.Fatal(sources)
	}
	d, ok := c.Drop(sources[0])
	if !ok || d.ChanceBPS != 1234 || d.Quantity != 3 || d.DailyLimit != 6 || d.MinRealPlayers != 1 {
		t.Fatal(d, ok)
	}
	d, ok = c.Drop(sources[1])
	if !ok || d.MinRealPlayers != 2 || c.QuotaSource(sources[1]) != SourceBossHigh {
		t.Fatal(d, ok)
	}
	if c.QuotaSource(SourceAdventureCandy) != SourceBoss5 {
		t.Fatal("adventure quota changed")
	}
	c.BossDrops.Bosses[0].Enabled = false
	if len(c.BossSources("sailor")) != 0 {
		t.Fatal("disabled boss fell back to legacy")
	}
	if _, ok = c.Drop(sources[0]); ok {
		t.Fatal("disabled boss resolved")
	}
	c.BossDrops = &BossDropConfig{Bosses: []BossDropRule{}}
	b, _ := json.Marshal(c)
	var restored Config
	if err := json.Unmarshal(b, &restored); err != nil || restored.BossDrops == nil || len(restored.BossSources("sailor")) != 0 {
		t.Fatal("empty table lost", err)
	}
}
func TestActivityBossRulesValidation(t *testing.T) {
	tests := map[string]func(*Config){
		"duplicate boss":    func(c *Config) { c.BossDrops.Bosses = append(c.BossDrops.Bosses, c.BossDrops.Bosses[0]) },
		"duplicate entry":   func(c *Config) { c.BossDrops.Bosses[0].Drops[1].ID = "candy" },
		"ambiguous id":      func(c *Config) { c.BossDrops.Bosses[0].Drops[0].ID = "x:y" },
		"missing quota":     func(c *Config) { c.DropSources = c.DropSources[:1]; c.Adventure = nil },
		"unsupported quota": func(c *Config) { c.BossDrops.Bosses[0].Drops[0].QuotaSource = SourceCompetitive },
		"zero people":       func(c *Config) { c.BossDrops.Bosses[0].MinRealPlayers = 0 },
		"too many people":   func(c *Config) { c.BossDrops.Bosses[0].Drops[0].MinRealPlayers = 9 },
		"probability":       func(c *Config) { c.BossDrops.Bosses[0].Drops[0].ChanceBPS = 10001 },
		"weekend total":     func(c *Config) { saturday := uint32(32); c.BossDrops.Bosses[0].Drops[0].SaturdayQuantity = &saturday },
		"total quantity":    func(c *Config) { c.BossDrops.Bosses[0].Drops[0].Quantity = 32 },
		"lottery":           func(c *Config) { c.Kind = "lottery" },
	}
	for name, fn := range tests {
		t.Run(name, func(t *testing.T) {
			c := bossTestConfig()
			fn(&c)
			if c.Validate() == nil {
				t.Fatal("invalid accepted")
			}
		})
	}
}
