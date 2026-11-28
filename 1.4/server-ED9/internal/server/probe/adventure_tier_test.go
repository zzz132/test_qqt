package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestAdventureTierCommandPreservesBalancesAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.db")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = game.AdventureRanks()[10].MinPoints + 71
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 5)}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	baseline, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	command := func(value string) string {
		return server.executeAdventureTierCommand(session, []string{"pve-tier", value})
	}
	if got := command("9"); got != "QQT_ADVENTURE_TIER|1000001|9|10|9|1" {
		t.Fatal(got)
	}
	loaded, err := store.Load(t.Context(), uin)
	if err != nil || loaded.AdventureTierOverride == nil || *loaded.AdventureTierOverride != 9 || loaded.GameInfo != baseline.GameInfo || loaded.Inventory[0] != baseline.Inventory[0] {
		t.Fatalf("preference changed account progression/equipment: %+v / %v", loaded, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server = &Server{playerStore: store, logWriter: io.Discard}
	if got := command("status"); got != "QQT_ADVENTURE_TIER|1000001|9|10|9|0" {
		t.Fatal(got)
	}
	for _, invalid := range []string{"-1", "41", "256", "9x", "9 extra"} {
		if got := command(invalid); !strings.HasSuffix(got, "|3") {
			t.Fatal(got)
		}
	}
	// A real authoritative scene still blocks the edit. A bare cached ID with
	// no World membership is stale and is repaired by the command itself; the
	// recovery tests cover that login/departure path separately.
	if err := server.createSessionRoom(session, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	state, active := server.worldState().Room(63)
	if !active {
		t.Fatal("adventure tier room missing")
	}
	if _, err := state.StartMatch(17); err != nil {
		t.Fatal(err)
	}
	session.CurrentGameID = 17
	if got := command("0"); !strings.HasSuffix(got, "|2") {
		t.Fatal(got)
	}
	if _, err := server.worldState().LeaveRoom(session.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	session.CurrentGameID = 0
	if got := command("11"); got != "QQT_ADVENTURE_TIER|1000001|9|10|9|6" {
		t.Fatal(got)
	}
	if got := command("0"); got != "QQT_ADVENTURE_TIER|1000001|0|10|0|1" {
		t.Fatal(got)
	}
	if got := command("off"); got != "QQT_ADVENTURE_TIER|1000001|-1|10|10|1" {
		t.Fatal(got)
	}
}

func TestAdventureTierRoomCommandIsPrivateAndUsesServerSource(t *testing.T) {
	const actorUIN, peerUIN = uint32(1000001), uint32(1000002)
	command := []byte("/qqt pve-tier 9")
	payload := make([]byte, game.RoomChatHeaderSize+len(command))
	binary.BigEndian.PutUint32(payload[0:4], actorUIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[10:12], uint16(len(command)))
	copy(payload[12:], command)
	request := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, 1, actorUIN, payload)
	actorServer, actorClient := net.Pipe()
	peerServer, peerClient := net.Pipe()
	t.Cleanup(func() { actorServer.Close(); actorClient.Close(); peerServer.Close(); peerClient.Close() })
	actor := newChatSession(actorUIN, 1, 1, 1, actorServer, request)
	actor.adventureStateReady.Store(true)
	peer := newChatSession(peerUIN, 2, 1, 1, peerServer, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
	server.playerStore = openStaffMuteStore(t)
	profile := actor.Profile
	profile.GameInfo.ExtPoint = game.AdventureRanks()[10].MinPoints
	if err := server.playerStore.Save(t.Context(), actorUIN, profile); err != nil {
		t.Fatal(err)
	}
	result := server.handleChatMessage(actor, "tier-room-test", request)
	if !result.handled || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("%+v", result)
	}
	actorClient.SetReadDeadline(time.Now().Add(time.Second))
	peerClient.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	actorRead, peerRead := readChatPacket(actorClient), readChatPacket(peerClient)
	result.postResponse()
	received := <-actorRead
	if received.err != nil {
		t.Fatal(received.err)
	}
	notice, err := game.InspectLocalPacket(received.packet)
	if err != nil || notice.Command != game.SectionChatNotifyCommand || binary.BigEndian.Uint32(notice.Payload[len(notice.Payload)-24:]) != 0 ||
		!bytes.Contains(notice.Payload, []byte("QQT_ADVENTURE_TIER|1000001|9|10|9|1")) {
		t.Fatalf("private native callback: %+v / %v", notice, err)
	}
	if got := <-peerRead; got.err == nil || len(got.packet) != 0 {
		t.Fatal("tier command/state broadcast to another player")
	}
}

func TestAdventureTierRejectsStaleSessionUnlockAndLegacyAliasesAreExact(t *testing.T) {
	store := openStaffMuteStore(t)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = game.AdventureRanks()[9].MinPoints
	if err := store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	stale := profile
	stale.GameInfo.ExtPoint = game.MaxAdventureExperience
	session := &connectionSession{UIN: 1000001, Profile: stale}
	if got := server.executeAdventureTierCommand(session, []string{"pve-tier", "10"}); got != "QQT_ADVENTURE_TIER|1000001|-1|9|9|6" {
		t.Fatal(got)
	}
	for _, value := range []string{"#pve 9", "/qqt pve-tier 9", " #pve 9 "} {
		if got, ok := normalizePlayerFeatureCommand(value); !ok || got != "pve-tier 9" {
			t.Fatalf("%q: %q %t", value, got, ok)
		}
	}
	for _, value := range []string{"hello #pve 9", "#pve9", "#pve-other 9"} {
		if _, ok := normalizePlayerFeatureCommand(value); ok {
			t.Fatal(value)
		}
	}
}

func TestAdventureTierChangesEverySceneOnlyForItsOwner(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	real := game.AdventureRanks()[10].MinPoints + 5
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.GameInfo.ExtPoint = real
	tier := byte(9)
	ownerProfile.AdventureTierOverride = &tier
	owner := &connectionSession{UIN: 1000001, Profile: ownerProfile, CurrentGameID: 7}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	peerProfile := game.DefaultPlayerProfile()
	peerProfile.PlayerID = 2
	peerProfile.GameInfo.ExtPoint = game.MaxAdventureExperience
	peer := &connectionSession{UIN: 1000002, Profile: peerProfile, RoomID: owner.RoomID}
	peer.setUIN(peer.UIN)
	peer.setRoomID(owner.RoomID)
	if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: 2, RoleID: 1, TeamID: 1}); err != nil {
		t.Fatal(err)
	}
	server.liveSessions[nil] = peer
	participants, err := server.localAdventureParticipants(owner)
	if err != nil || len(participants) != 2 {
		t.Fatalf("participants %+v / %v", participants, err)
	}
	for _, stage := range []struct{ wireID, mapID uint32 }{{7, 1602}, {8, 1603}} {
		data, err := server.newAdventureGameData(owner, stage.wireID, mapdata.AdventureMap{ID: stage.mapID}, 1, participants)
		if err != nil {
			t.Fatal(err)
		}
		for _, player := range data.Players {
			want := game.AdventureClientPoints(game.MaxAdventureExperience)
			if player.PlayerID == 1 {
				want = game.AdventureClientPoints(game.AdventureRanks()[9].MinPoints)
			}
			if player.ExtPoint != want {
				t.Fatalf("stage %d owner/peer combat tier: %+v", stage.mapID, player)
			}
		}
	}
	for _, player := range participants {
		want := real
		if player.PlayerID == 2 {
			want = game.MaxAdventureExperience
		}
		if player.ExtPoint != want {
			t.Fatal("combat preference replaced settlement participant courage")
		}
	}
	if owner.Profile.GameInfo.ExtPoint != real {
		t.Fatal("combat preference replaced profile courage")
	}
}
