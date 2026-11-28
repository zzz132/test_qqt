//go:build qqt_release_activity14

package probe

import (
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func activity14NoteTemplate(t *testing.T, session *connectionSession) {
	t.Helper()
	body := binary.BigEndian.AppendUint32(nil, session.UIN)
	body = binary.BigEndian.AppendUint32(body, 1)
	session.notePacket(testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, session.UIN, body))
}

// The v1.4 opt-in profile must reopen the real player entries of the Lucky Star
// period (list, view, free draw) and keep the Starfleece period untouched, while
// the Halloween period stays unreachable through the same commands.
func TestActivity14ProfilePlayerEntries(t *testing.T) {
	f := newMatchStartDeliveryFixture(t)
	path := filepath.Join(t.TempDir(), "owned-activity14.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f.server.playerStore = store
	f.owner.Profile.Inventory = nil
	f.owner.Profile.GameInfo.Money = 50000
	if err = store.Save(t.Context(), f.owner.UIN, f.owner.Profile); err != nil {
		t.Fatal(err)
	}
	// An older database row keeps a GM revision; the profile must reuse it.
	lucky := activities.DefaultConfigs()[1]
	lucky.Revision = 7
	lucky.Lottery.FirstRarePity = 1
	now := time.Now()
	lucky.StartsAt, lucky.EarnEndsAt, lucky.ClaimEndsAt = now.Add(-time.Hour), now.Add(24*time.Hour), now.Add(48*time.Hour)
	raw, _ := json.Marshal(lucky)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, lucky.ID, lucky.Revision, string(raw))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	starFixture, err := store.GetActivityConfig(t.Context(), activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	starFixture.StartsAt, starFixture.EarnEndsAt, starFixture.ClaimEndsAt = now.Add(-time.Hour), now.Add(24*time.Hour), now.Add(48*time.Hour)
	starFixture.CleanupAt = starFixture.ClaimEndsAt
	if _, err = store.SaveActivityConfig(t.Context(), starFixture, "owned-fixture-clock"); err != nil {
		t.Fatal(err)
	}
	activity14NoteTemplate(t, f.owner)
	writer := recordMatchStartDelivery(t, f.server, f.owner)
	run := func(tag string, args ...string) string {
		t.Helper()
		request := strings.Repeat(tag, 32)
		result := f.server.handleActivitiesCommand(f.owner, nil, append([]string{"activity", request}, args...))
		if !result.handled || result.postResponse == nil {
			t.Fatalf("command not handled: %v", args)
		}
		result.postResponse()
		var plain []byte
		for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, writer) {
			if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
				continue
			}
			n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
			if n > len(packet.Payload)-6 {
				t.Fatal("truncated notification")
			}
			parts := strings.Split(string(packet.Payload[6:6+n]), "|")
			if len(parts) == 6 && parts[0] == "QQTACT1" && parts[2] == request {
				decoded, e := hex.DecodeString(parts[5])
				if e != nil {
					t.Fatal(e)
				}
				plain = append(plain, decoded...)
			}
		}
		text, err := simplifiedchinese.GBK.NewDecoder().String(string(plain))
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	// "list" carries exchange periods and "lotteries" the lottery periods; both
	// must expose what the v1.4 profile enables and never Halloween.
	listed := run("a", "list")
	if !strings.Contains(listed, "activity\t"+activities.StarfleeceActivityID) {
		t.Fatalf("v1.4 list is missing Starfleece: %s", listed)
	}
	if strings.Contains(listed, "activity\t"+activities.HalloweenID) {
		t.Fatalf("v1.4 list exposed Halloween: %s", listed)
	}
	lotteries := run("b", "lotteries")
	if !strings.Contains(lotteries, "activity\t"+activities.LuckyStarID) {
		t.Fatalf("v1.4 lottery list is missing Lucky Star: %s", lotteries)
	}
	if got := run("c", "view", activities.HalloweenID); strings.Contains(got, "state\t"+activities.HalloweenID) || !strings.Contains(got, "result\t0\t") {
		t.Fatalf("Halloween view answered: %s", got)
	}
	view := run("d", "view", activities.LuckyStarID, "ui2")
	if !strings.Contains(view, "state\t"+activities.LuckyStarID) || !strings.Contains(view, "lottery\t5000\t") || !strings.Contains(view, "lottery-free\t0\t") {
		t.Fatalf("v1.4 Lucky Star view: %s", view)
	}
	rev := strconv.FormatUint(7, 10)
	free := run("e", "act", activities.LuckyStarID, "free-draw", "1", rev, "ui2")
	if !strings.Contains(free, "result\t1\t操作成功") || !strings.Contains(free, "lottery-free\t1\t") || !strings.Contains(free, "wallet\t50000\t") {
		t.Fatalf("v1.4 Lucky Star free draw: %s", free)
	}
	again := run("f", "act", activities.LuckyStarID, "free-draw", "1", rev, "ui2")
	if !strings.Contains(again, "result\t0\t") || strings.Contains(again, "操作成功") {
		t.Fatalf("second free draw was accepted: %s", again)
	}
	state, err := store.ActivityState(t.Context(), f.owner.UIN, activities.LuckyStarID, now)
	if err != nil || state.DrawCount != 1 || state.Balance != 50000 || state.Revision != 7 {
		t.Fatalf("v1.4 free draw mutated stored revision/balance: %+v %v", state, err)
	}
	starCfg, err := store.GetActivityConfig(t.Context(), activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	star := run("9", "act", activities.StarfleeceActivityID, "signin", "1", strconv.FormatUint(starCfg.Revision, 10), "ui2")
	if !strings.Contains(star, "result\t1\t操作成功") {
		t.Fatalf("Starfleece login in v1.4: %s", star)
	}
	// Halloween must also stay out of the scene drop path. A fresh fixture keeps
	// the drop assertion independent of the activity-command session state above.
	scene := newMatchStartDeliveryFixture(t)
	scenePath := filepath.Join(t.TempDir(), "owned-activity14-scene.sqlite")
	sceneStore, err := persistence.OpenPlayerStore(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sceneStore.Close() })
	scene.server.playerStore = sceneStore
	for _, participant := range []*connectionSession{scene.owner, scene.peer} {
		participant.Profile.Inventory = nil
		if err = sceneStore.Save(t.Context(), participant.UIN, participant.Profile); err != nil {
			t.Fatal(err)
		}
	}
	legacy := activities.DefaultConfigs()[0]
	legacyAwareNow := time.Now()
	legacy.Revision = 7
	legacy.StartsAt = legacyAwareNow.Add(-time.Hour)
	legacy.EarnEndsAt = legacyAwareNow.Add(24 * time.Hour)
	legacy.ClaimEndsAt = legacyAwareNow.Add(48 * time.Hour)
	legacy.CleanupAt = legacy.ClaimEndsAt
	legacy.Convert.StartsAt = legacyAwareNow.Add(24 * time.Hour)
	legacy.Convert.EndsAt = legacy.ClaimEndsAt
	for i := range legacy.DropSources {
		legacy.DropSources[i].ChanceBPS = 10000
		legacy.DropSources[i].DelayMinSeconds = 0
		legacy.DropSources[i].DelayMaxSeconds = 0
	}
	legacyRaw, _ := json.Marshal(legacy)
	legacyDB, err := sql.Open("sqlite", scenePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacyDB.Exec(`INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, legacy.ID, legacy.Revision, string(legacyRaw))
	legacyDB.Close()
	if err != nil {
		t.Fatal(err)
	}
	activity14NoteTemplate(t, scene.owner)
	scene.start(t, scene.peer)
	r := scene.server.activityRound(scene.owner.CurrentGameID)
	if r == nil {
		t.Fatal("shared pet/activity round was disabled")
	}
	for _, source := range []string{activities.SourceCompetitive, activities.SourceBoss5, activities.SourceBossHigh} {
		scene.server.dropActivity(r, legacy.ID, source, 0)
	}
	if len(r.items) != 0 {
		t.Fatalf("v1.4 authorized a Halloween scene drop: %+v", r.items)
	}
}
