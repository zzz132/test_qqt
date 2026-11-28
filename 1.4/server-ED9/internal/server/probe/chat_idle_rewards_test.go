package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestChatTomeMultiplier(t *testing.T) {
	if chatIdleInterval != 30*time.Second || chatIdleBasePoints != 9 || chatIdleBaseCourage != 9 {
		t.Fatalf("chat idle base rules = interval %s points %d courage %d", chatIdleInterval, chatIdleBasePoints, chatIdleBaseCourage)
	}
	for itemID, want := range map[uint16]uint32{0: 1, 4052: 2, 4055: 3, 4058: 5, 4061: 1} {
		if got := chatTomeMultiplier(itemID); got != want {
			t.Fatalf("item %d multiplier = %d, want %d", itemID, got, want)
		}
	}
}

func TestChatTomesUseTogetherAndCreditBothIdleCurrencies(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const uin uint32 = 1000001
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	session := newChatSession(uin, 1, 1, 0, serverSide, testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, uin))
	session.Profile.GameInfo.ExtPoint = 4_500_097_925
	session.adventureStateReady.Store(true)
	session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 1), game.NewPermanentItemInfo(4055, 1), game.NewPermanentItemInfo(4058, 1)}
	if err := store.Save(ctx, uin, session.Profile); err != nil {
		t.Fatal(err)
	}
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverSide: session})
	server.playerStore = store
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	room, err := server.worldState().CreateRoomWithID(uin, session.Profile, 1, roomstate.MatchSettings{
		Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeChat,
	}, roomstate.Properties{})
	if err != nil {
		t.Fatal(err)
	}
	session.setRoomID(room.RoomID)
	now := time.Date(2026, 10, 5, 9, 0, 0, 0, time.FixedZone("Beijing", 8*60*60))
	checkTick := func(at time.Time, want uint32) {
		t.Helper()
		before, err := store.Load(ctx, uin)
		if err != nil {
			t.Fatal(err)
		}
		read := readChatPackets(clientSide, 3)
		server.grantChatIdleTick(at)
		received := <-read
		if received.err != nil {
			t.Fatal(received.err)
		}
		wire, err := game.InspectLocalPacket(received.packet)
		if err != nil || wire.Command != game.RoomChatNotifyCommand {
			t.Fatalf("idle notification = %+v, %v", wire, err)
		}
		for _, command := range []uint16{game.PointsRefreshNotifyCommand, game.SectionChatNotifyCommand} {
			frame := <-read
			if frame.err != nil {
				t.Fatal(frame.err)
			}
			packet, err := game.InspectLocalPacket(frame.packet)
			if err != nil || packet.Command != command {
				t.Fatalf("idle authoritative balance/progress = %+v, %v", packet, err)
			}
		}
		after, err := store.Load(ctx, uin)
		if err != nil || after.GameInfo.Point-before.GameInfo.Point != want || after.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(want) || after.GameInfo.Money != before.GameInfo.Money {
			t.Fatalf("idle grant point/courage = %d/%d, want %d; money=%d, %v", after.GameInfo.Point-before.GameInfo.Point, after.GameInfo.ExtPoint-before.GameInfo.ExtPoint, want, after.GameInfo.Money, err)
		}
		if session.Profile.GameInfo.Point != after.GameInfo.Point || session.Profile.GameInfo.ExtPoint != after.GameInfo.ExtPoint {
			t.Fatal("online profile did not receive the committed idle reward")
		}
		if want == 144 && !bytes.Contains(wire.Payload, []byte("144")) {
			t.Fatalf("doubled 8x reward missing from notification: %x", wire.Payload)
		}
	}
	checkTick(now, 18) // Owning all three cards alone does not activate them.
	for index, id := range []uint16{4052, 4055, 4058} {
		payload := binary.BigEndian.AppendUint32(nil, uin)
		payload = binary.BigEndian.AppendUint32(payload, uint32(now.Unix()))
		payload = binary.BigEndian.AppendUint32(payload, uint32(id))
		packet := testLocalRoutedPacketWithPayload(t, game.UseItemInRoomCommand, 3, 0xffff, session.RoomID, uin, payload)
		result := server.handleRoomInventoryItemMessageAt(session, "idle-card-test", packet, now.Add(time.Duration(index)*30*time.Second))
		wire, err := game.InspectLocalPacket(result.response)
		if err != nil || !result.handled || len(wire.Payload) != 2 || binary.BigEndian.Uint16(wire.Payload) != 0 || len(result.followUp) == 0 {
			t.Fatalf("use card %d = %+v payload=%x, %v", id, result, wire.Payload, err)
		}
		refresh, err := game.InspectLocalPacket(result.followUp)
		if err != nil {
			t.Fatal(err)
		}
		items, err := game.ParsePlayerItemAddNotification(refresh.Payload)
		if err != nil || len(items.Items) != 1 || items.Items[0].ItemID != id || items.Items[0].NumOfItem != 0 {
			t.Fatalf("consumed card %d refresh = %+v, %v", id, items, err)
		}
		checkTick(now.Add(time.Duration(index+1)*30*time.Second), []uint32{36, 72, 144}[index])
	}
	checkTick(now.Add(120*time.Second), 144)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	server.playerStore, server.playerService = store, nil
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	checkTick(now.Add(150*time.Second), 144)
	checkTick(now.Add(25*time.Hour), 18)
}

func TestInventoryTimedCardDurations(t *testing.T) {
	for itemID, want := range map[uint32]struct {
		kind     string
		duration time.Duration
	}{
		4052: {persistence.TimedEffectChatTome, 24 * time.Hour},
		4055: {persistence.TimedEffectChatTome, 24 * time.Hour},
		4058: {persistence.TimedEffectChatTome, 24 * time.Hour},
		4061: {persistence.TimedEffectLoveCard, 24 * time.Hour},
		4062: {persistence.TimedEffectLoveCard, 7 * 24 * time.Hour},
	} {
		kind, duration, ok := persistence.TimedEffectSpec(uint16(itemID))
		if !ok || kind != want.kind || duration != want.duration {
			t.Fatalf("item %d effect = %q/%s/%t, want %q/%s", itemID, kind, duration, ok, want.kind, want.duration)
		}
	}
}
