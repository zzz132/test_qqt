package activities

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestHalloweenAllBossPoolsAndMigration(t *testing.T) {
	c := DefaultConfigs()[0]
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(c.BossDrops.Bosses) != 10 {
		t.Fatal(c.BossDrops)
	}
	for _, b := range c.BossDrops.Bosses {
		if !b.Enabled || len(b.Drops) != 1 {
			t.Fatal(b)
		}
		d, ok := c.Drop(c.BossSources(b.BossID)[0])
		if !ok {
			t.Fatal(b)
		}
		if b.BossID == "sailor" || b.BossID == "thief_griffin" || b.BossID == "little_nian" || b.BossID == "cristiano" {
			if d.ItemID != CandyID || d.ChanceBPS != 4000 || d.DailyLimit != 6 || d.MinElapsedSeconds != 30 {
				t.Fatal(b, d)
			}
		} else if d.ItemID != GiftBoxID || d.ChanceBPS != 6000 || d.DailyLimit != 8 || d.MinElapsedSeconds != 0 {
			t.Fatal(b, d)
		}
		if d.Quantity != 2 || d.MinRealPlayers != 2 {
			t.Fatal(d)
		}
	}
	before, _ := json.Marshal(c)
	if c.UpgradeHalloweenBossPools() {
		t.Fatal("ran twice")
	}
	after, _ := json.Marshal(c)
	if string(before) != string(after) {
		t.Fatal("not idempotent")
	}
	c.BossDrops = nil
	c.DropSources[1].BossIDs = []string{"sailor"}
	c.DropSources[1].ChanceBPS = 1725
	c.DropSources[1].Quantity = 3
	c.DropSources[1].MinRealPlayers = 1
	c.DropSources[1].DailyLimit = 17
	c.DropSources[2].BossIDs = []string{"ghost_griffin"}
	c.DropSources[2].MinRealPlayers = 1
	if !c.UpgradeHalloweenBossPools() {
		t.Fatal("legacy not upgraded")
	}
	d, _ := c.Drop(c.BossSources("sailor")[0])
	if d.ChanceBPS != 1725 || d.Quantity != 3 || d.MinRealPlayers != 1 || d.DailyLimit != 17 {
		t.Fatal(d)
	}
	d, _ = c.Drop(c.BossSources("hook")[0])
	if d.ItemID != GiftBoxID || d.MinRealPlayers != 1 {
		t.Fatal(d)
	}
	// Preserve explicit custom rules, disabled switches and entry-level minimums.
	c = bossTestConfig()
	old := c.BossDrops.Bosses[0]
	old.Enabled = false
	c.BossDrops.Bosses[0] = old
	c.UpgradeHalloweenBossPools()
	if !reflect.DeepEqual(old, c.BossDrops.Bosses[0]) {
		t.Fatal("custom rule overwritten")
	}
	c.ID = "another-event"
	c.BossDrops = nil
	if c.UpgradeHalloweenBossPools() {
		t.Fatal("unrelated event migrated")
	}
}

// Exercise both deployment histories: the local confirmed-rules update may
// already have run, or the remote shared-pool update may have run first.
func TestHalloweenCombinedMigrationsPreserveExplicitRules(t *testing.T) {
	for _, poolsFirst := range []bool{false, true} {
		c := DefaultConfigs()[0]
		c.BossDrops.SchemaVersion = 0
		kept := c.BossDrops.Bosses[:0]
		for _, b := range c.BossDrops.Bosses {
			if b.BossID != "hook" && b.BossID != "rooney" {
				kept = append(kept, b)
			}
		}
		c.BossDrops.Bosses = kept
		c.BossDrops.Bosses[0].Enabled = false
		c.BossDrops.Bosses[0].Drops[0].ChanceBPS = 1725
		c.BossDrops.Bosses[0].Drops[0].Quantity = 4
		c.DropSources[1].PoolName = "自定义糖果池"
		c.DropSources[1].DailyLimit = 17
		c.Notice = &NoticeDocument{Title: "当前公告", Blocks: []NoticeBlock{{Kind: "body", Text: "请查看实际规则"}}}
		c.NoticeDraft = &NoticeDocument{Title: "公告草稿", Blocks: []NoticeBlock{{Kind: "rules", Module: "drops"}}}
		if poolsFirst {
			c.UpgradeHalloweenBossPools()
		}
		c = ApplyHalloween2026Rules(c)
		if len(c.BossDrops.Bosses) != 10 || c.BossDrops.SchemaVersion != 1 {
			t.Fatal("missing bosses", poolsFirst, c.BossDrops)
		}
		first := c.BossDrops.Bosses[0]
		if first.Enabled || first.MinElapsedSeconds != 30 || first.Drops[0].ChanceBPS != 1725 || first.Drops[0].Quantity != 4 {
			t.Fatal("explicit GM rule lost", poolsFirst, first)
		}
		if c.DropSources[1].DailyLimit != 17 || c.PoolLabel(SourceBoss5) != "自定义糖果池" || c.Notice.Title != "当前公告" || c.NoticeDraft.Title != "公告草稿" {
			t.Fatal("config lost", c)
		}
		for _, id := range []string{"hook", "rooney"} {
			sources := c.BossSources(id)
			if len(sources) != 1 || c.QuotaSource(sources[0]) != SourceBossHigh {
				t.Fatal("wrong shared quota", id, sources)
			}
		}
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
		before, _ := json.Marshal(c)
		if c.UpgradeHalloweenBossPools() {
			t.Fatal("migration repeated")
		}
		after, _ := json.Marshal(c)
		if string(before) != string(after) {
			t.Fatal("repeat rewrote config")
		}
	}
}
