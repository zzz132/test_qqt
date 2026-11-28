//go:build qqt_release_no_halloween

package probe

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func release12NoteTemplate(t *testing.T, session *connectionSession) {
	t.Helper()
	body := binary.BigEndian.AppendUint32(nil, session.UIN)
	body = binary.BigEndian.AppendUint32(body, 1)
	session.notePacket(testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, session.UIN, body))
}

func TestRelease12HalloweenCommandsAndScenesStayDormant(t *testing.T) {
	for _, mode := range []roomstate.GameType{roomstate.GameTypeCompetitiveNoItem, roomstate.GameTypeAdventure} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			mapID := uint32(1)
			if mode == roomstate.GameTypeAdventure {
				mapID = 1601
			}
			f := newMatchStartDeliveryFixtureForMode(t, mode, mapID)
			path := filepath.Join(t.TempDir(), "owned-release12.sqlite")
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
			// Simulate an actual older DB row; never mutate a real player DB.
			legacy := activities.DefaultConfigs()[0]
			now := time.Now()
			legacy.Revision = 7
			legacy.StartsAt = now.Add(-time.Hour)
			legacy.EarnEndsAt = now.Add(24 * time.Hour)
			legacy.ClaimEndsAt = now.Add(48 * time.Hour)
			legacy.CleanupAt = legacy.ClaimEndsAt
			legacy.Convert.StartsAt = now.Add(24 * time.Hour)
			legacy.Convert.EndsAt = legacy.ClaimEndsAt
			for i := range legacy.DropSources {
				legacy.DropSources[i].ChanceBPS = 10000
				legacy.DropSources[i].DelayMinSeconds = 0
				legacy.DropSources[i].DelayMaxSeconds = 0
			}
			raw, _ := json.Marshal(legacy)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, legacy.ID, legacy.Revision, string(raw))
			db.Close()
			if err != nil {
				t.Fatal(err)
			}
			release12NoteTemplate(t, f.owner)
			writer := recordMatchStartDelivery(t, f.server, f.owner)
			rid := strings.Repeat("1", 32)
			for _, args := range [][]string{
				{"activity", rid, "list"},
				{"activity", rid, "view", legacy.ID},
				{"activity", rid, "act", legacy.ID, "signin", "1", "7"},
				{"activity", rid, "act", legacy.ID, "buy-candy", "1", "7"},
			} {
				result := f.server.handleActivitiesCommand(f.owner, nil, args)
				if !result.handled || result.postResponse == nil {
					t.Fatalf("command not handled: %v", args)
				}
				result.postResponse()
			}
			var fragments []string
			for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, writer) {
				if packet.Command != game.SectionChatNotifyCommand {
					continue
				}
				if len(packet.Payload) < 6 {
					t.Fatal("partial section chat")
				}
				n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
				if n > len(packet.Payload)-6 {
					t.Fatal("partial section chat text")
				}
				text := string(packet.Payload[6 : 6+n])
				parts := strings.Split(text, "|")
				if len(parts) == 6 && parts[0] == "QQTACT1" {
					b, e := hex.DecodeString(parts[5])
					if e != nil {
						t.Fatal(e)
					}
					decoded, e := simplifiedchinese.GBK.NewDecoder().Bytes(b)
					if e != nil {
						t.Fatal(e)
					}
					fragments = append(fragments, string(decoded))
				}
			}
			joined := strings.Join(fragments, "")
			if len(fragments) < 4 || strings.Contains(joined, "activity\t"+legacy.ID) || strings.Contains(joined, "state\t"+legacy.ID) || strings.Contains(joined, "操作成功") {
				t.Fatalf("unexpected player response: %s", joined)
			}
			f.start(t, f.peer)
			r := f.server.activityRound(f.owner.CurrentGameID)
			if r == nil {
				t.Fatal("shared pet/activity round was disabled")
			}
			for _, source := range []string{activities.SourceCompetitive, activities.SourceBoss5, activities.SourceBossHigh, activities.SourceAdventureCandy, activities.SourceAdventureBox} {
				f.server.dropActivity(r, legacy.ID, source, 0)
			}
			if len(r.items) != 0 {
				t.Fatalf("excluded scene was authorized: %+v", r.items)
			}
			profile, err := store.Load(context.Background(), f.owner.UIN)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range profile.Inventory {
				if item.ItemID == activities.CandyID || item.ItemID == activities.GiftBoxID {
					t.Fatal("excluded material entered inventory")
				}
			}
		})
	}
}

func TestRelease12OrdinaryActivityCommandStillClaimsOnce(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "ordinary-api.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f.server.playerStore = store
	f.owner.Profile.Inventory = nil
	if err = store.Save(t.Context(), f.owner.UIN, f.owner.Profile); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg := activities.Config{ID: "ordinary-api-control", Title: "Ordinary control", Kind: "gift", Status: "published", DisplayEnabled: true, ClaimEnabled: true,
		StartsAt: now.Add(-time.Hour), EarnEndsAt: now.Add(time.Hour), ClaimEndsAt: now.Add(2 * time.Hour), Login: &activities.LoginRule{ItemID: 20055, Quantity: 1}}
	if cfg, err = store.SaveActivityConfig(t.Context(), cfg, "synthetic-admin"); err != nil {
		t.Fatal(err)
	}
	release12NoteTemplate(t, f.owner)
	writer := recordMatchStartDelivery(t, f.server, f.owner)
	rid := strings.Repeat("2", 32)
	for _, args := range [][]string{
		{"activity", rid, "list"},
		{"activity", rid, "view", cfg.ID},
		{"activity", rid, "act", cfg.ID, "signin", "1", fmt.Sprint(cfg.Revision)},
		{"activity", rid, "act", cfg.ID, "signin", "1", fmt.Sprint(cfg.Revision)},
	} {
		result := f.server.handleActivitiesCommand(f.owner, nil, args)
		if !result.handled || result.postResponse == nil {
			t.Fatal("ordinary command unavailable")
		}
		result.postResponse()
	}
	packets := matchStartDeliveredPackets(t, f.server, f.owner, writer)
	var plain []byte
	for _, p := range packets {
		if p.Command != game.SectionChatNotifyCommand || len(p.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(p.Payload[4:6]))
		if n > len(p.Payload)-6 {
			t.Fatal("truncated notification")
		}
		parts := strings.Split(string(p.Payload[6:6+n]), "|")
		if len(parts) == 6 && parts[0] == "QQTACT1" {
			decoded, e := hex.DecodeString(parts[5])
			if e != nil {
				t.Fatal(e)
			}
			plain = append(plain, decoded...)
		}
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(plain)
	if err != nil || !strings.Contains(string(decoded), "activity\t"+cfg.ID) || !strings.Contains(string(decoded), "state\t"+cfg.ID) || !strings.Contains(string(decoded), "操作成功") {
		t.Fatalf("ordinary API notification absent: %s %v", decoded, err)
	}
	state, err := store.ActivityState(t.Context(), f.owner.UIN, cfg.ID, now)
	if err != nil || state.Inventory[20055] != 1 || state.DailyCounts["login"] != 1 {
		t.Fatalf("ordinary claim/retry %+v %v", state, err)
	}
}
