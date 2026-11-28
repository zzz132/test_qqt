package probe

import (
	"io"
	"path/filepath"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/itemuse"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestContestLowTierLocksActualWireStatsAcrossStages(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		real, selected, want byte
	}{{"1700 to 1400", 10, 9, 9}, {"1400 cannot claim 1700", 9, 10, 9}, {"1700 own tier", 10, 10, 10}, {"high courage to 1400", 40, 9, 9}, {"lowest tier", 10, 0, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "test.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			profile := game.DefaultPlayerProfile()
			profile.PlayerID = 2
			profile.GameInfo.ExtPoint = game.AdventureRanks()[tc.real].MinPoints
			profile.AdventureTierOverride = &tc.selected
			profile.Inventory = []game.ItemInfo{{ItemID: game.LargeStaminaPotionItemID, NumOfItem: 10, ItemStatus: 1}}
			if err = store.Save(t.Context(), 1000001, profile); err != nil {
				t.Fatal(err)
			}
			owner := &connectionSession{UIN: 1000001, RoomID: 0, CurrentGameID: 99, Profile: profile}
			plan := &contestPlan{UIN: owner.UIN, Kind: contests.LowTier, MapID: 1649, PreparedAt: time.Now()}
			server := &Server{playerStore: store, logWriter: io.Discard}
			// The run needs an authoritative World scene. Without one the account
			// guard correctly treats this fixture as an orphan and finalizes it.
			if err = server.createSessionRoom(owner, 400, byte(roomstate.GameTypeAdventure)); err != nil {
				t.Fatal(err)
			}
			server.contestRooms = map[uint16]*contestPlan{400: plan}
			state, active := server.worldState().Room(400)
			if !active {
				t.Fatal("low-tier contest room missing")
			}
			if _, err = state.StartMatch(99); err != nil {
				t.Fatal(err)
			}
			participants := []match.AdventureParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1, ExtPoint: profile.GameInfo.ExtPoint}}
			data, err := server.newAdventureGameData(owner, 99, mapdata.AdventureMap{ID: 1649}, 2, participants)
			if err != nil {
				t.Fatal(err)
			}
			points := game.AdventureCombatClientPoints(profile.GameInfo.ExtPoint, &tc.selected)
			if len(data.Players[0].NewItems) != 0 {
				t.Fatal("event still exposes prepared inventory quickbar")
			}
			if data.Players[0].ExtPoint != points || *plan.combatTier != tc.want || plan.combatHP != game.AdventureStatsForLevel(tc.want).HP {
				t.Fatalf("wrong initial stats: %+v %+v", data.Players[0], plan)
			}
			battle, err := match.NewAdventureBattleWithStage(99, 1649, 1, 1, 2, participants)
			if err != nil {
				t.Fatal(err)
			}
			if err = server.startContest(owner, battle, data); err != nil {
				t.Fatal(err)
			}
			run := server.contest(99)
			defer run.archive.Close(0)
			stored, err := store.ContestResult(t.Context(), run.id)
			if err != nil || stored.CombatTier == nil || *stored.CombatTier != tc.want || stored.CombatPoints != points {
				t.Fatalf("wrong durable tier: %+v %v", stored, err)
			}
			// A second connection cannot turn off the preference during an event.
			auxiliary := &connectionSession{UIN: owner.UIN, Profile: profile}
			if got := server.executeAdventureTierCommand(auxiliary, []string{"pve-tier", "off"}); !strings.HasSuffix(got, "|2") {
				t.Fatalf("auxiliary bypass: %s", got)
			}
			profile.GameInfo.ExtPoint = game.MaxAdventureExperience
			profile.AdventureTierOverride = nil
			if err = store.Save(t.Context(), owner.UIN, profile); err != nil {
				t.Fatal(err)
			}
			owner.Profile = profile
			participants[0].ExtPoint = profile.GameInfo.ExtPoint
			next, err := server.newAdventureGameData(owner, 100, mapdata.AdventureMap{ID: 1650}, 2, participants)
			if err != nil || next.Players[0].ExtPoint != points {
				t.Fatalf("stage upgraded locked tier %+v %v", next, err)
			}
			participants[0].RoleID = 9
			if _, err = server.newAdventureGameData(owner, 101, mapdata.AdventureMap{ID: 1650}, 2, participants); err == nil || run.complete {
				t.Fatal("role change retained eligibility")
			}
			participants[0].RoleID = 1
			owner.RoomID = 399
			run.complete = true
			if _, err = server.newAdventureGameData(owner, 101, mapdata.AdventureMap{ID: 1650}, 2, participants); err == nil || run.complete {
				t.Fatal("room change retained eligibility")
			}
			owner.RoomID = 400
			run.complete = true
			if tc.want > 0 {
				profile.GameInfo.ExtPoint = 0
				if err = store.Save(t.Context(), owner.UIN, profile); err != nil {
					t.Fatal(err)
				}
				if _, err = server.newAdventureGameData(owner, 102, mapdata.AdventureMap{ID: 1650}, 2, participants); err == nil || run.complete {
					t.Fatal("real tier fell below locked tier but still qualified")
				}
			}
		})
	}
}

func TestContestRejectsActiveItemsBeforeMutationOrRelayForEveryKind(t *testing.T) {
	for _, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
		t.Run(string(kind), func(t *testing.T) {
			server, owner := testRoomServerSession(t)
			owner.UIN = 1000001
			run := &contestRuntime{kind: kind, uin: owner.UIN, roomID: owner.RoomID}
			server.contestRuns = map[uint32]*contestRuntime{owner.CurrentGameID: run}
			for _, item := range []uint32{20020, 20036, 20043, 20044, 20045, 20050, 20100, 20101} {
				owner.Profile.Inventory = []game.ItemInfo{{ItemID: uint16(item), NumOfItem: 10, ItemStatus: 1, AvailPeriod: game.LocalPermanentAvailablePeriod}}
				before := clonePlayerProfile(owner.Profile)
				use := game.PreparedUsePropEvent{PlayerID: owner.Profile.PlayerID, ItemID: item}
				if _, _, err := server.consumeSessionPreparedItem(owner, use); err == nil {
					t.Fatalf("consumed forbidden %d", item)
				}
				if !reflect.DeepEqual(before, owner.Profile) {
					t.Fatal("inventory changed on rejection")
				}
				body, err := use.MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.RequestPreparedUseProp, body)
				if err != nil {
					t.Fatal(err)
				}
				packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
				got := server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, owner, "test", "local", "remote", packet)
				if !got.handled || len(got.response) != 0 || len(got.followUp) != 0 || len(got.startFollowUp) != 0 || got.afterFollowUp != nil || !reflect.DeepEqual(before, owner.Profile) {
					t.Fatalf("forbidden packet effect: %+v", got)
				}
			}
			for _, schema := range []uint16{game.RequestUseItem, game.NotifyPlayerUseItem, game.RequestPreparedUseProp, game.NotifyPreparedUseProp} {
				if err := server.validateContestItemEvent(owner, schema); err == nil {
					t.Fatalf("schema allowed %x", schema)
				}
				auxiliary := &connectionSession{UIN: owner.UIN}
				if err := server.validateContestItemEvent(auxiliary, schema); err == nil {
					t.Fatal("auxiliary connection bypass")
				}
			}
			for _, schema := range []uint16{game.PlayerUseBomb, game.RequestGetItem, game.NotifyPlayerGetItem, game.NotifyPropTrigger, game.NotifyRecoverAvatar, game.NotifyNPCUseSkill} {
				if err := server.validateContestItemEvent(owner, schema); err != nil {
					t.Fatalf("normal bubble/pickup/passive blocked: %x %v", schema, err)
				}
			}
			if _, err := server.resolveMatchItemUse(owner, itemuse.PathBattleWorldItem, 17); err == nil {
				t.Fatal("world quickbar use allowed")
			}
			delete(server.contestRuns, owner.CurrentGameID)
			if err := server.validateContestItemEvent(owner, game.RequestPreparedUseProp); err != nil {
				t.Fatal("ordinary mode affected")
			}
			if _, _, err := server.consumeSessionPreparedItem(owner, game.PreparedUsePropEvent{PlayerID: owner.Profile.PlayerID, ItemID: 20101}); err != nil {
				t.Fatalf("ordinary prepared use broken: %v", err)
			}
		})
	}
}
