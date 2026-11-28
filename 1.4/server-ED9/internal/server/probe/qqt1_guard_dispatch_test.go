package probe

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestQQT1AdventureGuardUnclearedDoorwayIsRejectedWithoutBan(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit QQT_TEST_CLIENT_ROOT required")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	server, session, battle := guardTestServer(t)
	// This known stage is still in progress: a premature doorway report
	// must keep the existing rejection, never turn into a fast-clear ban.
	battle, err = match.NewAdventureBattleWithStage(77, 1601, 1, 1, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.FreezeAdventureGuard(77, []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 700}, {UIN: 2, PlayerID: 2, SelectedHP: 300}}, false); err != nil {
		t.Fatal(err)
	}
	server.mapCatalog = catalog
	server.battles = map[uint32]*match.AdventureBattle{77: battle}
	body := binary.BigEndian.AppendUint16(nil, session.Profile.PlayerID)
	body = binary.BigEndian.AppendUint32(body, 20)
	body = binary.BigEndian.AppendUint32(body, game.NoRemoteContinueFileIDWire)
	body = binary.BigEndian.AppendUint32(body, 1602)
	payload, err := game.MarshalGameEventPayload(session.UIN, 1, game.RequestGameNextMap, body)
	if err != nil {
		t.Fatal(err)
	}
	packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, session.UIN, payload)
	result, err := server.handleAdventureNextMap(session, packet)
	if err == nil || len(result.response) != 0 || len(result.followUp) != 0 {
		t.Fatal("uncleared doorway escaped", err)
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := server.playerStore.Load(t.Context(), uin)
		if err != nil || profile.BanActive(time.Now()) {
			t.Fatal("in-progress stage was punished as a completed stage", uin, err)
		}
	}
}

func TestQQT1AdventureGuardActualDeathDispatchContinuesVictoryWithoutBan(t *testing.T) {
	for _, mapID := range []uint32{1601, 1637} {
		t.Run(map[uint32]string{1601: "listed_early_clear", 1637: "unlisted_control"}[mapID], func(t *testing.T) {
			server, owner, peer, _ := newAdventureKillTransitionFixture(t)
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			server.playerStore = store
			for _, s := range []*connectionSession{owner, peer} {
				if err = store.Save(t.Context(), s.UIN, s.Profile); err != nil {
					t.Fatal(err)
				}
			}
			battle, err := match.NewAdventureBattleWithStage(77, mapID, 1, 1, 1, []match.AdventureParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}})
			if err != nil {
				t.Fatal(err)
			}
			if err = battle.FreezeAdventureGuard(77, []game.AdventureCombatSelection{{UIN: owner.UIN, PlayerID: 1, SelectedHP: 700}, {UIN: peer.UIN, PlayerID: 2, SelectedHP: 200}}, false); err != nil {
				t.Fatal(err)
			}
			server.battles[77] = battle
			server.config.EnableAdventureClearGuard = true
			server.adventureGuardBoot = "0123456789abcdef0123456789abcdef"
			server.mapCatalog = &mapdata.Catalog{}
			server.projectRoomMatch(owner.RoomID, 77, mapID)
			result := sendAdventureTransitionEvent(t, server, owner, 901, game.NotifyPlayerDieEvent, adventureTransitionDeathBody(t, 30000, 1000))
			for _, s := range []*connectionSession{owner, peer} {
				profile, err := store.Load(t.Context(), s.UIN)
				if err != nil {
					t.Fatal(err)
				}
				if profile.BanActive(time.Now()) {
					t.Fatal("clear-time rule banned participant", s.UIN)
				}
			}
			if battle.ClearTimeViolated() != (mapID == 1601) {
				t.Fatal("wrong clear-time evidence", mapID, battle.ClearTimeViolated())
			}
			if result.finalVictorySchedule == nil || len(result.response) == 0 {
				t.Fatal("normal final victory stopped", result.result)
			}
		})
	}
}
