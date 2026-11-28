package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func guardTestServer(t *testing.T) (*Server, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, uin := range []uint32{1, 2} {
		if err = store.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{config: Config{EnableAdventureClearGuard: true}, playerStore: store, logWriter: io.Discard, adventureGuardBoot: "0123456789abcdef0123456789abcdef"}
	session := &connectionSession{UIN: 1, RoomID: 7, CurrentGameID: 77, CurrentStageGameID: 77, CurrentMapID: 1601, Profile: game.DefaultPlayerProfile()}
	session.Profile.PlayerID = 1
	battle, err := match.NewAdventureBattleWithStage(77, 1601, 1, 0, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return server, session, battle
}

func TestQQT1AdventureGuardRecordsPenaltyWithoutBanningRoster(t *testing.T) {
	server, session, battle := guardTestServer(t)
	roster := []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 700}, {UIN: 2, PlayerID: 2, SelectedHP: 200}}
	if err := battle.FreezeAdventureGuard(77, roster, false); err != nil {
		t.Fatal(err)
	}
	if err := server.enforceAdventureGuardTimeAt(session, battle, time.Now().Add(time.Minute)); err != nil {
		t.Fatal("legitimate duration", err)
	}
	if _, err := battle.PrepareNextStage(1); err != nil {
		t.Fatal(err)
	}
	battle.FreezeCompletedStageClock()
	if err := server.enforceAdventureGuardTimeAt(session, battle, time.Now()); err != nil {
		t.Fatal("completed stage must continue to settlement", err)
	}
	if !battle.ClearTimeViolated() {
		t.Fatal("early completion did not reach reward policy")
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := server.playerStore.Load(t.Context(), uin)
		if err != nil || profile.BanActive(time.Now()) {
			t.Fatal("time rule banned participant", uin, err)
		}
	}
	// Waiting or retrying after completion cannot hide the frozen early clear.
	if err := server.enforceAdventureGuardTimeAt(session, battle, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	profile, _ := server.playerStore.Load(t.Context(), 1)
	if profile.BanActive(time.Now()) || !battle.ClearTimeViolated() {
		t.Fatal("repeated completion changed the penalty or banned the player")
	}
}

func TestQQT1AdventureGuardHPAndContestExemption(t *testing.T) {
	server, session, battle := guardTestServer(t)
	low := []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 600}, {UIN: 2, PlayerID: 2, SelectedHP: 200}}
	if err := server.enforceAdventureGuardHP(session, 77, 1637, low); err != nil {
		t.Fatal("unlisted route", err)
	}
	if err := battle.FreezeAdventureGuard(77, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := server.enforceAdventureGuardTimeAt(session, battle, time.Now()); err != nil {
		t.Fatal("frozen contest exempt", err)
	}
	if err := server.enforceAdventureGuardHP(session, 77, 1601, low); err == nil {
		t.Fatal("low HP accepted")
	}
	for _, uin := range []uint32{1, 2} {
		profile, _ := server.playerStore.Load(t.Context(), uin)
		if !profile.BanPermanent() {
			t.Fatal(uin)
		}
	}
}

func TestQQT1AdventureGuardGameBeginUsesSelectedHPAndBansLowRoom(t *testing.T) {
	server, owner, _ := guardTestServer(t)
	server.liveSessions = make(map[net.Conn]*connectionSession)
	owner.RoomID = 0
	owner.CurrentGameID, owner.CurrentStageGameID = 77, 77
	owner.Profile.GameInfo.ExtPoint = game.MaxAdventureExperience
	var tier byte
	for _, rank := range game.AdventureRanks() {
		if game.AdventureStatsForLevel(rank.Level).HP == 2600 {
			tier = byte(rank.Level)
		}
	}
	if tier == 0 {
		t.Fatal("missing configured 2600 tier")
	}
	owner.Profile.AdventureTierOverride = &tier
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	peer := &connectionSession{UIN: 2, Profile: game.DefaultPlayerProfile(), RoomID: owner.RoomID}
	peer.Profile.PlayerID = 2
	peer.setUIN(peer.UIN)
	peer.setRoomID(owner.RoomID)
	if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: 2, RoleID: 1, TeamID: 1}); err != nil {
		t.Fatal(err)
	}
	ownerConn, ownerClient := net.Pipe()
	peerConn, peerClient := net.Pipe()
	defer ownerConn.Close()
	defer ownerClient.Close()
	defer peerConn.Close()
	defer peerClient.Close()
	server.liveSessions[ownerConn], server.liveSessions[peerConn] = owner, peer
	participants, err := server.localAdventureParticipants(owner)
	if err != nil {
		t.Fatal(err)
	}
	data, err := server.newAdventureGameData(owner, 77, mapdata.AdventureMap{ID: 1633}, 1, participants)
	if err != nil {
		t.Fatal("selected HP equal to revised minimum was rejected", err)
	}
	if len(data.ServerAdventureCombat) != 2 {
		t.Fatal("missing server-only roster", data.ServerAdventureCombat)
	}
	for _, row := range data.ServerAdventureCombat {
		if row.UIN == owner.UIN && row.SelectedHP != 2600 {
			t.Fatal("used real rather than selected tier", row)
		}
	}
	lower := tier - 1
	owner.Profile.AdventureTierOverride = &lower
	if _, err = server.newAdventureGameData(owner, 78, mapdata.AdventureMap{ID: 1633}, 1, participants); err == nil {
		t.Fatal("low selected room accepted")
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := server.playerStore.Load(t.Context(), uin)
		if err != nil || !profile.BanPermanent() {
			t.Fatal("participant not banned", uin, err)
		}
	}
}
