package probe

import (
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPlayerFeatureRoomSettingsRequirePreparingOwner(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	intruder := &connectionSession{UIN: 1000002, RoomID: owner.RoomID, Profile: game.DefaultPlayerProfile()}
	intruder.Profile.PlayerID = 2
	server.executePlayerFeatureCommand(intruder, "random-teams on")
	if state.Snapshot().Settings.RandomTeams {
		t.Fatal("non-owner changed room")
	}
	server.executePlayerFeatureCommand(owner, "random-teams on")
	if !state.Snapshot().Settings.RandomTeams {
		t.Fatal("owner setting not saved")
	}
	server.executePlayerFeatureCommand(owner, "random-teams invalid")
	if !state.Snapshot().Settings.RandomTeams {
		t.Fatal("invalid setting changed room")
	}
	if _, err = state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	server.executePlayerFeatureCommand(owner, "random-teams off")
	if !state.Snapshot().Settings.RandomTeams {
		t.Fatal("active match setting changed")
	}
}

func TestPatrolCommandsWatchLockedFullRoomWithoutJoiningThenDissolve(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "patrol.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	inspectorProfile := game.DefaultPlayerProfile()
	inspectorProfile.Nickname = "860"
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.PlayerID = 2
	for uin, profile := range map[uint32]game.PlayerProfile{1: inspectorProfile, 2: ownerProfile} {
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetAuthority(t.Context(), 1, persistence.AuthorityInspector); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	owner := &connectionSession{UIN: 2, Profile: ownerProfile}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	properties := state.Snapshot().Properties
	properties.Flag |= roomstate.PropertyFlagPassword
	properties.HasPassword = true
	copy(properties.Password[:], "locked-room")
	if _, err := state.UpdateProperties(ownerProfile.PlayerID, properties); err != nil {
		t.Fatal(err)
	}
	visitorProfile := game.DefaultPlayerProfile()
	visitorProfile.PlayerID = 3
	visitor := &connectionSession{UIN: 3, Profile: visitorProfile}
	if _, joined, err := server.enterSessionRoom(visitor, game.EnterRoomRequest{UIN: 3, RoomID: 63}); err == nil || joined || enterRoomRejectionResult(err) != game.EnterRoomResultPasswordIncorrect {
		t.Fatalf("ordinary entry bypassed password: joined=%v, err=%v", joined, err)
	}
	ownerSeat := state.Snapshot().Members[0].SeatID
	for seat := byte(1); seat <= roomstate.RoomSeatCount; seat++ {
		if seat != ownerSeat {
			if _, err := state.SetSeatLocked(ownerProfile.PlayerID, seat, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	server.liveSessions[nil] = owner
	inspector := &connectionSession{UIN: 1, Profile: inspectorProfile}
	inspector.setUIN(inspector.UIN)
	message, after := server.executePlayerFeatureCommand(inspector, "patrol watch 63")
	if after != nil || inspector.spectatingRoomID.Load() != 63 || len(state.Snapshot().Members) != 1 {
		t.Fatalf("watch result = %q, room=%d members=%d", message, inspector.spectatingRoomID.Load(), len(state.Snapshot().Members))
	}
	if inspector.RoomID != 0 || inspector.liveRoomID.Load() != 0 || inspector.CurrentGameID != 0 {
		t.Fatal("password-free spectating joined the inspector to the room or match")
	}
	if snapshot := state.Snapshot(); snapshot.Properties != properties || snapshot.Capacity() != 1 || snapshot.OwnerID != ownerProfile.PlayerID {
		t.Fatal("spectating changed the locked room's password, seats or owner")
	}
	message, after = server.executePlayerFeatureCommand(inspector, "patrol dissolve 63 外挂取证完成")
	if after == nil {
		t.Fatalf("dissolve rejected: %s", message)
	}
	after()
	if _, active := server.worldState().Room(63); active || owner.liveRoomID.Load() != 0 {
		t.Fatalf("room remains active=%v owner room=%d", active, owner.liveRoomID.Load())
	}
	actions, err := store.ModerationActions(t.Context(), 10)
	if err != nil || len(actions) != 2 || actions[0].Action != "room_dissolve" || actions[1].Action != "spectator_join" {
		t.Fatalf("actions = %+v, %v", actions, err)
	}
}

func TestPlayerFeatureDiscardRequiresConfirmationAndIsAtomic(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20043, 5)}
	const uin = 1000001
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	for _, command := range []string{"discard 20043 2", "discard 20043 2 no", "discard 20043 6 confirm", "discard 20043 0 confirm", "discard 70000 1 confirm"} {
		server.executePlayerFeatureCommand(session, command)
		got, err := store.Load(t.Context(), uin)
		if err != nil || len(got.Inventory) != 1 || got.Inventory[0].NumOfItem != 5 {
			t.Fatalf("invalid deletion changed inventory: %q, %+v, %v", command, got.Inventory, err)
		}
	}
	session.CurrentGameID = 77
	server.executePlayerFeatureCommand(session, "discard 20043 2 confirm")
	session.CurrentGameID = 0
	got, err := store.Load(t.Context(), uin)
	if err != nil || got.Inventory[0].NumOfItem != 5 {
		t.Fatal("discard during match was accepted")
	}
	server.executePlayerFeatureCommand(session, "discard 20043 2 confirm")
	got, err = store.Load(t.Context(), uin)
	if err != nil || got.Inventory[0].NumOfItem != 3 {
		t.Fatalf("partial discard: %+v, %v", got.Inventory, err)
	}
	server.executePlayerFeatureCommand(session, "discard 20043 3 confirm")
	got, err = store.Load(t.Context(), uin)
	if err != nil || len(got.Inventory) != 0 {
		t.Fatalf("complete discard: %+v, %v", got.Inventory, err)
	}
}

func TestPlayerFeatureVIPCardUseIsManualAndRejectsOverlap(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "vip.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{
		game.NewPermanentItemInfo(persistence.VIPOneDayStockID, 1),
		game.NewPermanentItemInfo(persistence.VIPSevenDayStockID, 1),
	}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	if message, _ := server.executePlayerFeatureCommand(session, "vip use 30121"); !strings.Contains(message, "已激活") {
		t.Fatalf("one-day VIP activation = %q", message)
	}
	if item, found, err := store.InventoryItem(t.Context(), uin, persistence.VIPActiveItemID); err != nil || !found || item.AvailPeriod != 24*60*60 || item.BuyTime == 0 {
		t.Fatalf("active VIP entitlement = %+v, found=%t err=%v", item, found, err)
	}
	if message, _ := server.executePlayerFeatureCommand(session, "vip use 30122"); !strings.Contains(message, "未使用") {
		t.Fatalf("overlapping VIP activation = %q", message)
	}
	if item, found, err := store.InventoryItem(t.Context(), uin, persistence.VIPSevenDayStockID); err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("overlapping activation consumed stock: %+v, found=%t err=%v", item, found, err)
	}
}

func TestPlayerFeatureRandomModeSurvivesNativeRandomSelection(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	server.executePlayerFeatureCommand(owner, "random-teams on")
	server.executePlayerFeatureCommand(owner, "random-map 6")
	if err := server.updateSessionRoomRandomMap(owner, 0, 0); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := state.Snapshot().Settings
	if settings.CompetitiveMode != 6 || !settings.RandomTeams || settings.Map.Kind != roomstate.MapSelectionRandom {
		t.Fatalf("native random selection lost custom settings: %+v", settings)
	}
	server.executePlayerFeatureCommand(owner, "random-map adventure")
	server.executePlayerFeatureCommand(owner, "random-map 255")
	if state.Snapshot().Settings != settings {
		t.Fatal("invalid mode changed room settings")
	}
}

func TestNativeRandomSelectionClearsFixedMapMode(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := state.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(1401)
	settings.CompetitiveMode = 8
	if _, err := server.worldState().UpdateMatchSettings(sessionWorldUIN(owner), settings); err != nil {
		t.Fatal(err)
	}
	if err := server.updateSessionRoomRandomMap(owner, 0, 0); err != nil {
		t.Fatal(err)
	}
	got := state.Snapshot().Settings
	if got.Map.Kind != roomstate.MapSelectionRandom || got.CompetitiveMode != 0 || got.RandomCompetitivePool {
		t.Fatalf("fixed rule leaked into random selection: %+v", got)
	}
}
