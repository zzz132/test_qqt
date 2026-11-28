//go:build qqt_release_no_halloween && !qqt_release_activity14

package probe

import (
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestRelease12LuckyStarEntryDrawAndSceneRemainClosed(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	path := filepath.Join(t.TempDir(), "owned-legacy-lottery.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f.server.playerStore = store
	for _, s := range []*connectionSession{f.owner, f.peer} {
		s.Profile.Inventory = nil
		if err = store.Save(t.Context(), s.UIN, s.Profile); err != nil {
			t.Fatal(err)
		}
	}
	cfg := activities.DefaultConfigs()[1]
	now := time.Now()
	cfg.Revision = 7
	cfg.DropEnabled = true
	cfg.StartsAt = now.Add(-time.Hour)
	cfg.EarnEndsAt = now.Add(time.Hour)
	cfg.ClaimEndsAt = now.Add(2 * time.Hour)
	cfg.DropSources = []activities.DropRule{{Source: activities.SourceCompetitive, ItemID: activities.CandyID, ChanceBPS: 10000, Quantity: 1, DailyLimit: 8, MinRealPlayers: 1}}
	raw, _ := json.Marshal(cfg)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, cfg.ID, cfg.Revision, string(raw))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	release12NoteTemplate(t, f.owner)
	writer := recordMatchStartDelivery(t, f.server, f.owner)
	rid := strings.Repeat("3", 32)
	for _, args := range [][]string{{"activity", rid, "lottery-entry"}, {"activity", rid, "lotteries"}, {"activity", rid, "view", cfg.ID}, {"activity", rid, "act", cfg.ID, "draw", "1", "7"}} {
		result := f.server.handleActivitiesCommand(f.owner, nil, args)
		if !result.handled || result.postResponse == nil {
			t.Fatal("request not handled")
		}
		result.postResponse()
	}
	var plain []byte
	for _, p := range matchStartDeliveredPackets(t, f.server, f.owner, writer) {
		if p.Command != game.SectionChatNotifyCommand || len(p.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(p.Payload[4:6]))
		if n > len(p.Payload)-6 {
			t.Fatal("truncated notification")
		}
		parts := strings.Split(string(p.Payload[6:6+n]), "|")
		if len(parts) == 6 && parts[0] == "QQTACT1" {
			b, e := hex.DecodeString(parts[5])
			if e != nil {
				t.Fatal(e)
			}
			plain = append(plain, b...)
		}
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(plain)
	if err != nil {
		t.Fatal(err)
	}
	text := string(decoded)
	if !strings.Contains(text, "lottery-entry\t0\t0") || strings.Contains(text, "activity\t"+cfg.ID) || strings.Contains(text, "state\t"+cfg.ID) || strings.Contains(text, "操作成功") {
		t.Errorf("lottery enabled: %s", text)
	}
	f.start(t, f.peer)
	r := f.server.activityRound(f.owner.CurrentGameID)
	if r == nil {
		t.Fatal("ordinary pet round removed")
	}
	f.server.dropActivity(r, cfg.ID, activities.SourceCompetitive, 0)
	if len(r.items) != 0 {
		t.Fatalf("old lottery authorized scene: %+v", r.items)
	}
}
