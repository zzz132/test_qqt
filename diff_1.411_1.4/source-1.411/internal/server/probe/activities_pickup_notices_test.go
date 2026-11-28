package probe

import (
	"bytes"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestActivityPickupFailuresVisibleToCollectorWithoutActivityPage(t *testing.T) {
	for _, reason := range []string{"landing", "claimed", "destroyed", "inactive"} {
		t.Run(reason, func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			s := f.server
			cleanupTestTCPSenders(t, s)
			items := f.drop(t, activities.SourceCompetitive)
			item := items[0]
			entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
			f.move(t, f.owner, item)
			var wantError error
			switch reason {
			case "landing":
				delete(entry.Landed, f.owner.UIN)
				wantError = errActivityPickupNotLanded
			case "claimed":
				if err := f.pickup(t, f.peer, item, "peer-first"); err != nil {
					t.Fatal(err)
				}
				wantError = activities.ErrPickupClaimed
			case "destroyed":
				entry.Destroyed = true
				wantError = errActivityPickupDestroyed
			case "inactive":
				if _, err := f.round.battle.RecordDeath(1); err != nil {
					t.Fatal(err)
				}
				wantError = activities.ErrInvalid
			}
			before := f.state(t, f.owner)
			wires := []*roundDispatchWrittenConn{recordMatchStartDelivery(t, s, f.owner), recordMatchStartDelivery(t, s, f.peer)}
			for _, p := range []*connectionSession{f.owner, f.peer} {
				p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
			}
			// These are scene commands, with no corresponding pending UI-page
			// operation. A standard room-system packet must carry the reason.
			args := []string{"activities", strings.Repeat("a", 32), "pickup",
				strconv.FormatUint(uint64(f.round.wireID()), 10), strconv.FormatUint(uint64(item.ItemID), 10),
				strconv.Itoa(int(item.Col)*40 + 20), strconv.Itoa(int(item.Row)*40 + 20), "101", strconv.FormatUint(uint64(entry.DispatchTime), 10)}
			for i := 0; i < 3; i++ {
				result := s.handleActivitiesCommand(f.owner, nil, args)
				if !result.handled || result.postResponse == nil {
					t.Fatal("missing scene response")
				}
				result.postResponse()
			}
			after := f.state(t, f.owner)
			if !reflect.DeepEqual(before.Inventory, after.Inventory) || !reflect.DeepEqual(before.DailyCounts, after.DailyCounts) {
				t.Fatal("failed pickup consumed inventory or quota")
			}
			for i, p := range []*connectionSession{f.owner, f.peer} {
				wire, err := game.BuildLocalRoomChatNotification(p.packetTemplate(), game.RoomChatNotification{
					SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: p.Profile.PlayerID,
					Content: activityPickupFailureMessage(wantError),
				})
				if err != nil {
					t.Fatal(err)
				}
				want, _ := game.InspectLocalPacket(wire)
				count := 0
				for _, got := range matchStartDeliveredPackets(t, s, p, wires[i]) {
					if got.Command == want.Command && bytes.Equal(got.Payload, want.Payload) {
						count++
					}
				}
				expected := 0
				if p == f.owner {
					expected = 1
				}
				if count != expected {
					t.Fatalf("player %d got %d warnings, want %d", p.UIN, count, expected)
				}
			}
		})
	}
}

func TestActivityPickupLandingRetryDoesNotConsumeIdentity(t *testing.T) {
	f := newActivityProbeFixture(t, "ghost_griffin")
	items := f.drop(t, activities.SourceBossHigh)
	item := items[0]
	entry := f.round.items[activitySceneKey{item.ItemID, item.Row, item.Col}]
	delete(entry.Landed, f.peer.UIN)
	x, y := uint16(item.Col)*40+20, uint16(item.Row)*40+20
	delete(entry.Landed, f.owner.UIN)
	f.round.positions = nil
	args := []string{strconv.FormatUint(uint64(f.round.wireID()), 10), strconv.FormatUint(uint64(item.ItemID), 10), strconv.Itoa(int(x)), strconv.Itoa(int(y)), "101"}
	if _, err := f.server.pickupActivityCommand(f.owner, "same-attempt", args, time.Now()); !errors.Is(err, errActivityPickupNotLanded) {
		t.Fatal(err)
	}
	if entry.ClaimedBy != 0 || f.state(t, f.owner).DailyCounts["drop:boss_high"] != 0 {
		t.Fatal("rejection consumed item or quota")
	}
	entry.Landed[f.owner.UIN] = true
	for i := 0; i < 2; i++ {
		if _, err := f.server.pickupActivityCommand(f.owner, "same-attempt", args, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	state := f.state(t, f.owner)
	if state.Inventory[activities.GiftBoxID] != 1 || state.DailyCounts["drop:boss_high"] != 1 {
		t.Fatalf("bad retry state: %+v", state)
	}
}

func TestActivityPickupFailureStorageDetailsStayPrivate(t *testing.T) {
	message := activityPickupFailureMessage(errors.New("sqlite database path/private error"))
	if message != "活动道具暂时无法入账，请稍后重试。" {
		t.Fatal(message)
	}
}
