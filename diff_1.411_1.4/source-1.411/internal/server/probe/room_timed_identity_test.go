package probe

import (
	"encoding/binary"
	"io"
	"path/filepath"
	"qqtang/internal/game/equipment"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"testing"
	"time"
)

func TestRoomMembersUseEffectiveTimedIdentity(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	catalog, _ := equipment.NewCatalog(nil)
	s := &Server{playerStore: store, equipmentCatalog: catalog, logWriter: io.Discard}
	cleanupTestTCPSenders(t, s)
	identities := []uint32{0, 0, 8192, 65536 | 8192, 0, 0}
	sessions := make([]*connectionSession, len(identities))
	now := time.Now().Truncate(time.Second)
	for i, id := range identities {
		p := game.DefaultPlayerProfile()
		p.PlayerID = uint16(i + 1)
		p.Identity = id
		p.Nickname = "Synthetic"
		uin := uint32(4200001 + i)
		if err = store.Save(t.Context(), uin, p); err != nil {
			t.Fatal(err)
		}
		if i < 3 || i == 4 {
			at := now
			if i == 4 {
				at = now.Add(-7 * 24 * time.Hour)
			}
			if _, err = store.ClaimWelcomeGift(t.Context(), uin, persistence.WelcomeGiftCampaign{ID: "room", PurpleDiamondDuration: 7 * 24 * time.Hour}, at); err != nil {
				t.Fatal(err)
			}
		}
		sessions[i] = &connectionSession{UIN: uin, Profile: p}
	}
	if err = s.createSessionRoom(sessions[0], 1, 0); err != nil {
		t.Fatal(err)
	}
	// Both first members have only timed purple; each entry includes the old and new member.
	for i := 1; i < len(sessions); i++ {
		r, joined, e := s.enterSessionRoom(sessions[i], game.EnterRoomRequest{UIN: sessions[i].UIN, RoomID: 1, RoleID: 1})
		if e != nil || !joined {
			t.Fatalf("join%d: %v", i, e)
		}
		for _, v := range r.Players {
			idx := int(v.Player.PlayerID) - 1
			want := identities[idx]
			if idx < 3 {
				want |= 8192
			}
			if v.Player.Identity != want {
				t.Fatalf("join%d player%d identity%x want%x", i, idx, v.Player.Identity, want)
			}
		}
	}
	// Re-entry rebuilds the same effective view without converting stored/session bits to permanent.
	state, _ := s.worldState().Room(1)
	for _, actor := range sessions {
		r, e := s.enterRoomResponse(actor, state.Snapshot())
		if e != nil {
			t.Fatal(e)
		}
		if len(r.Players) != len(sessions) {
			t.Fatal("lost member")
		}
	}
	for i, actor := range sessions {
		p, e := store.Load(t.Context(), actor.UIN)
		if e != nil || p.Identity != identities[i] || actor.Profile.Identity != identities[i] {
			t.Fatalf("temporary bit persisted %d", i)
		}
	}
	// Existing peers receive the joining timed member using the actual lobby dispatcher.
	// Free the last ordinary member's seat, then re-enter it as a new timed account.
	newcomer := sessions[5]
	if _, e := s.leaveSessionRoom(newcomer, roomstate.LeaveVoluntary); e != nil {
		t.Fatal(e)
	}
	if _, err = store.ClaimWelcomeGift(t.Context(), newcomer.UIN, persistence.WelcomeGiftCampaign{ID: "new-timed", PurpleDiamondDuration: 7 * 24 * time.Hour}, now); err != nil {
		t.Fatal(err)
	}
	client, packets := captureRoomNotifications(t, s, sessions[0])
	defer client.Close()
	body := make([]byte, 27)
	binary.BigEndian.PutUint32(body, newcomer.UIN)
	binary.BigEndian.PutUint16(body[8:], 1)
	body[10] = 1
	data := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, 1, newcomer.UIN, body)
	result := s.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, newcomer, "timed", data)
	if result.postResponse == nil {
		t.Fatal("no member notification")
	}
	result.postResponse()
	raw := nextRoomNotification(t, packets, "timed member")
	wire, e := game.InspectLocalPacket(raw)
	if e != nil || wire.Command != game.EnterRoomNotifyCommand {
		t.Fatalf("member wire: %x %v", wire.Command, e)
	}
	identityOffset := 4 + game.PlayerNicknameSlotSize + 2 + 4
	if len(wire.Payload) < identityOffset+4 || binary.BigEndian.Uint32(wire.Payload[identityOffset:]) != 8192 {
		t.Fatalf("actual peer notification lost timed identity: %x", wire.Payload)
	}
	// The shared response projection must fail closed when its backing store is unavailable.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.enterRoomResponse(sessions[0], state.Snapshot()); err == nil {
		t.Fatal("database failure fabricated member data")
	}
}
