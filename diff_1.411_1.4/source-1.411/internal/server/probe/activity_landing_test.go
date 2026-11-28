package probe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
)

func (f *activityProbeFixture) recordEarlyActivityLanding(t *testing.T, player *connectionSession, entry *activitySceneItem) {
	t.Helper()
	early := entry.NotBefore.Add(-time.Millisecond)
	if err := f.server.recordActivityLanding(player, activityLandingArgs(f.round, entry), early); err != nil {
		t.Fatalf("early landing receipt was lost: %v", err)
	}
	if err := f.server.requestActivityPickup(player, "early-pickup", nativePickupArgs(f, entry.Item), early); !errors.Is(err, errActivityPickupNotLanded) {
		t.Fatalf("pickup before deadline: %v", err)
	}
	if entry.ClaimedBy != 0 || len(entry.Candidates) != 0 {
		t.Fatal("early pickup changed the award or queued a native candidate")
	}
}

func TestActivityLandingCommandLogsRejectedReceipts(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.server.dropActivity(f.round, activities.HalloweenID, activities.SourceCompetitive, 0)
	var entry *activitySceneItem
	for _, candidate := range f.round.items {
		entry = candidate
		break
	}
	if entry == nil {
		t.Fatal("missing activity drop")
	}

	var logs bytes.Buffer
	f.server.logMu.Lock()
	f.server.logWriter = &logs
	f.server.logMu.Unlock()

	valid := activityLandingArgs(f.round, entry)
	wrongBatch := append([]string(nil), valid...)
	wrongBatch[4] = fmt.Sprint(entry.DispatchTime + 1)
	badField := append([]string(nil), valid...)
	badField[2] = "unexpected-value"
	oldStage := append([]string(nil), valid...)
	oldStage[0] = fmt.Sprint(f.round.wireID() + 1)
	send := func(player *connectionSession, fields []string) {
		t.Helper()
		result := f.server.handleActivitiesCommand(player, nil, append([]string{"activities", strings.Repeat("a", 32), "landed"}, fields...))
		if !result.handled || result.postResponse != nil {
			t.Fatal("landing receipt did not use the private scene command path")
		}
	}
	send(f.owner, wrongBatch)
	send(f.owner, wrongBatch)
	send(f.peer, wrongBatch)
	send(f.owner, badField)
	send(f.owner, oldStage)
	if len(entry.Landed) != 0 {
		t.Fatal("an invalid receipt was recorded")
	}
	entry.Destroyed = true
	send(f.owner, valid)
	entry.Destroyed = false
	send(f.owner, valid)
	send(f.owner, valid)
	if !entry.Landed[f.owner.UIN] {
		t.Fatal("valid receipt was lost after rejections")
	}

	f.server.logMu.Lock()
	data := bytes.Clone(logs.Bytes())
	f.server.logMu.Unlock()
	if bytes.Contains(data, []byte(badField[2])) {
		t.Fatal("log contains raw input")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	got := map[string]int{}
	for {
		var event logEvent
		if err := decoder.Decode(&event); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if event.Event != "activity_landing_rejected" {
			continue
		}
		got[event.RejectReason]++
		if event.Level != "warn" || event.GameID != f.round.matchID || event.RoomID != fmt.Sprint(f.round.roomID) {
			t.Fatalf("missing match context: %+v", event)
		}
		if event.RejectReason == "dispatch_mismatch" {
			want := fmt.Sprintf("stage_%d_item_%d_row_%d_col_%d_dispatch_%d", f.round.wireID(), entry.Item.ItemID, entry.Item.Row, entry.Item.Col, entry.DispatchTime+1)
			if event.Result != want {
				t.Fatalf("receipt context = %q, want %q", event.Result, want)
			}
		}
	}
	want := map[string]int{"dispatch_mismatch": 2, "invalid_field": 1, "stage_mismatch": 1, "item_destroyed": 1}
	for reason, count := range want {
		if got[reason] != count {
			t.Errorf("reason %s: got %d logs, want %d", reason, got[reason], count)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected rejection reasons: %v", got)
	}
}
