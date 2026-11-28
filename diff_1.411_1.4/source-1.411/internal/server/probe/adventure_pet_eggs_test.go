package probe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
)

// Use the shipped pools and independent-pet rules with the existing synthetic
// geometry. No installed client, substituted probabilities or new RNG is needed.
func adventurePetEggFixture(t *testing.T, sourceMap uint32, npc uint16, successful, solo bool) (*activityProbeFixture, uint32) {
	t.Helper()
	f := newActivityProbeFixture(t, "")
	cleanupTestTCPSenders(t, f.server)
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw mapdata.AdventureRules
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	var stage mapdata.AdventureStageRule
	for _, candidate := range raw.Maps {
		if candidate.MapID == sourceMap {
			stage = candidate
		}
	}
	var group mapdata.AdventureNPCDropGroup
	for _, candidate := range stage.NPCDropGroups {
		if candidate.BossID == npc {
			group = candidate
		}
	}
	if group.BossID == 0 {
		t.Fatal("missing production NPC")
	}
	stage.MapID = 1
	stage.ExpectedNPCDeaths = uint32(group.BossCount)
	stage.NPCDropGroups = []mapdata.AdventureNPCDropGroup{group}
	raw.Maps = []mapdata.AdventureStageRule{stage}
	data, err = json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rules.json")
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadAdventureRules(path)
	if err != nil {
		t.Fatal(err)
	}
	f.server.adventureRules = rules
	stage, _ = rules.Stage(1)
	group, _ = stage.NPCDropGroup(npc)
	var seed, card uint32
	for candidate := uint32(1); candidate <= 100000; candidate++ {
		var selectedCard uint32
		for _, item := range stage.SelectNPCDropInventory(group, candidate) {
			if petegg.IsCard(item.ItemID) {
				selectedCard = item.ItemID
				break
			}
		}
		if (selectedCard != 0) == successful {
			seed, card = candidate, selectedCard
			break
		}
	}
	if seed == 0 {
		t.Fatal("no suitable production seed")
	}
	participants := []match.AdventureParticipant{{UIN: f.owner.UIN, PlayerID: 1, TeamID: 1}, {UIN: f.peer.UIN, PlayerID: 2, TeamID: 1}}
	if solo {
		participants = participants[:1]
		f.peer.liveRoomID.Store(0)
	}
	b, err := match.NewAdventureBattleWithStage(77, 1, seed, stage.ExpectedNPCDeaths, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	f.server.battles = map[uint32]*match.AdventureBattle{77: b}
	delete(f.server.competitiveBattles, 77)
	for _, peer := range []*connectionSession{f.owner, f.peer} {
		result := f.server.handleActivitiesCommand(peer, nil, []string{"activities", "pet-eggs-v1"})
		if result.result != "qqt_pet_egg_capability" {
			t.Fatalf("capability %s", result.result)
		}
	}
	f.server.initializeAdventureActivity(f.owner.RoomID, 77, 1, b)
	f.round = f.server.activityRound(77)
	// Exercise the earlier optional shell protocol in isolation. Public
	// matches use the native-card path covered by the released-client tests.
	f.round.adventurePetEggs = true
	if len(f.server.adventurePetEggPrefix(77, f.owner.packetTemplate())) == 0 {
		t.Fatal("explicit shell fixture did not send its stage binding")
	}
	f.owner.CurrentMapID = 1
	f.peer.CurrentMapID = 1
	return f, card
}

func adventurePetDropEvent(t *testing.T, npc uint16, items ...game.GameItem) game.GameEvent {
	t.Helper()
	body, err := (game.NPCDropItemEvent{ObjectID: npc, PosX: 140, PosY: 100, Items: items}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.GameEvent{Schema: game.NotifyNPCDropItem, Body: body}
}

func TestAdventurePetEggActualDropOnlyAndNativeBytesUnchanged(t *testing.T) {
	f, card := adventurePetEggFixture(t, 1603, 30006, true, false)
	stage, _ := f.server.adventureStageRule(1)
	before, err := adventurePVEBossData(stage, f.round.adventure.ItemSeed()).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	// A pet candidate alone is not a visible pet. Materials, an unselected pet,
	// an unknown NPC and a non-arbitrator cannot manufacture companions.
	for _, tc := range []struct {
		sender, npc uint16
		id          uint32
	}{{1, 30006, 30001}, {1, 30006, 28047}, {1, 65500, card}, {2, 30006, card}} {
		f.server.observeActivityEvent(f.round, tc.sender, adventurePetDropEvent(t, tc.npc, game.GameItem{ItemID: tc.id, Row: 2, Col: 3}))
	}
	if len(f.round.items) != 0 {
		t.Fatal("candidate/fake/unauthorized drop generated eggs")
	}
	original := game.GameItem{ItemID: card, Row: 2, Col: 3}
	event := adventurePetDropEvent(t, 30006, original)
	wire := append([]byte(nil), event.Body...)
	f.server.observeActivityEvent(f.round, 1, event)
	if len(f.round.items) != 2 {
		t.Fatalf("two humans need 1 native + 1 companion, got %d registered eggs", len(f.round.items))
	}
	for _, egg := range f.round.items {
		if petegg.IsCard(uint32(egg.EggReward.ItemID)) != (egg.Item == original) {
			t.Fatal("pet is missing from the original object or duplicated in a companion")
		}
	}
	after, err := adventurePVEBossData(stage, f.round.adventure.ItemSeed()).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !bytes.Equal(wire, event.Body) {
		t.Fatal("original NPC inventory or native drop bytes changed")
	}
	// Reliable/fast/death mirrors, including shifted positions, share one
	// per-source inventory budget and cannot multiply one original pet.
	f.server.observeActivityEvent(f.round, 1, event)
	f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{{PlayerID: 30006, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyNPCDropItem, Data: event.Body}}}})
	body, err := (game.PlayerDeathEvent{PlayerID: 30006, ClientTime: 50, Items: []game.GameItem{{ItemID: card, Row: 3, Col: 4}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	f.server.observeActivityEvent(f.round, 1, game.GameEvent{Schema: game.NotifyPlayerDieEvent, Body: body})
	if len(f.round.items) != 2 {
		t.Fatal("native mirrors multiplied egg batch")
	}
}

func TestAdventurePetEggFailedIndependentRollSoloAndContest(t *testing.T) {
	t.Run("failed roll", func(t *testing.T) {
		f, _ := adventurePetEggFixture(t, 1804, 31039, false, false)
		f.server.observeActivityEvent(f.round, 1, adventurePetDropEvent(t, 31039, game.GameItem{ItemID: 28052, Row: 2, Col: 3}))
		if len(f.round.items) != 0 {
			t.Fatal("failed original pet roll generated companions")
		}
	})
	t.Run("solo", func(t *testing.T) {
		f, card := adventurePetEggFixture(t, 1804, 31039, true, true)
		f.server.observeActivityEvent(f.round, 1, adventurePetDropEvent(t, 31039, game.GameItem{ItemID: card, Row: 2, Col: 3}))
		if len(f.round.items) != 1 || len(f.round.nativePetEggUsed) != 1 {
			t.Fatal("solo must register only its original pet")
		}
	})
	t.Run("contest", func(t *testing.T) {
		f, card := adventurePetEggFixture(t, 1603, 30006, true, false)
		f.round.adventurePetEggs = false
		f.server.observeActivityEvent(f.round, 1, adventurePetDropEvent(t, 30006, game.GameItem{ItemID: card, Row: 2, Col: 3}))
		if len(f.round.items) != 0 {
			t.Fatal("contest received ordinary eggs")
		}
	})
}

func TestAdventurePetEggSharesClaimCapWithOriginalCard(t *testing.T) {
	for _, primaryFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(primaryFirst), func(t *testing.T) {
			f, card := adventurePetEggFixture(t, 1603, 30006, true, false)
			f.server.observeActivityEvent(f.round, 1, adventurePetDropEvent(t, 30006, game.GameItem{ItemID: card, Row: 2, Col: 3}))
			if f.round.canCollect(2, f.peer.UIN) {
				t.Fatal("seasonal final-only gate changed")
			}
			var primary, companion *activitySceneItem
			for _, item := range f.round.items {
				if item.Item.ItemID == card {
					primary = item
				} else {
					companion = item
				}
			}
			if primary == nil || companion == nil {
				t.Fatal("missing the original pet or its companion")
			}
			companion.EggReward = petegg.Reward{}
			f.landItems(t)
			primaryArgs := nativePickupArgs(f, primary.Item)
			companionArgs := nativePickupArgs(f, companion.Item)
			first, second := companionArgs, primaryArgs
			petWinner := f.owner
			if primaryFirst {
				first, second = primaryArgs, companionArgs
				petWinner = f.peer
			}
			if err := f.server.requestActivityPickup(f.peer, "adventure-egg", first, time.Now()); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, _, err := f.server.confirmActivityPickup(f.owner, append(first, "2"), time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.server.requestActivityPickup(f.peer, "second egg", second, time.Now()); !errors.Is(err, errPetEggAlreadyCollected) {
				t.Fatal(err)
			}
			if err := f.server.requestActivityPickup(f.owner, "free egg", second, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.server.confirmActivityPickup(f.owner, append(second, "1"), time.Now()); err != nil {
				t.Fatal(err)
			}
			body, err := (game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: card, PosX: 140, PosY: 100}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			event := game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: body}
			if validateManagedPetPickup(f.round, event) == nil {
				t.Fatal("native result bypassed the egg cap")
			}
			packet := game.GameplayDataPackage{PlayerID: 1, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerGetItem, Data: body}}}
			if validateManagedPetPickupPackages(f.round, []game.GameplayDataPackage{packet}) == nil {
				t.Fatal("fast/peer result bypassed the egg cap")
			}
			for _, peer := range []*connectionSession{f.owner, f.peer} {
				collected, err := f.round.adventure.CollectedItems(peer.Profile.PlayerID)
				if err != nil || collected[card] != 0 {
					t.Fatalf("card added again at settlement: %v, %v", collected, err)
				}
				profile, err := f.server.playerStore.Load(t.Context(), peer.UIN)
				if err != nil {
					t.Fatal(err)
				}
				var count uint32
				for _, item := range profile.Inventory {
					if uint32(item.ItemID) == card {
						count = item.NumOfItem
					}
				}
				var want uint32
				if peer == petWinner {
					want = 1
				}
				if count != want {
					t.Fatalf("account %d card count %d, want %d", peer.UIN, count, want)
				}
			}
		})
	}
}

func TestAdventurePetEggNPCProxyAndStageIdentity(t *testing.T) {
	f, card := adventurePetEggFixture(t, 1603, 30006, true, false)
	event := adventurePetDropEvent(t, 30006, game.GameItem{ItemID: card, Row: 2, Col: 3})
	packet := game.GameplayDataPackage{PlayerID: 30006, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyNPCDropItem, Data: event.Body}}}
	f.server.observeActivityPackages(f.round, 2, 77, []game.GameplayDataPackage{packet})
	wrong := packet
	wrong.PlayerID = 30007
	f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{wrong})
	old := packet
	old.GameID = 76
	f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{old})
	if len(f.round.items) != 0 {
		t.Fatal("untrusted/stale/mismatched proxy generated eggs")
	}
	f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{packet})
	if len(f.round.items) != 2 {
		t.Fatal("valid NPC proxy missed actual pet")
	}
	f.landItems(t)
	oldArgs := []string{}
	for _, entry := range f.round.items {
		oldArgs = nativePickupArgs(f, entry.Item)
		break
	}
	if err := f.server.requestActivityPickup(f.peer, "first-stage", oldArgs, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(oldArgs, "2"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.round.adventure.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if err := f.round.adventure.AdvanceStageWithRule(1, f.round.adventure.ItemSeed(), 1, 1, f.round.adventure.Participants()); err != nil {
		t.Fatal(err)
	}
	if !f.round.adventure.PublishWireStage(77, 88) {
		t.Fatal("stage publication")
	}
	f.owner.CurrentStageGameID = 88
	f.peer.CurrentStageGameID = 88
	f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{packet})
	if err := f.server.requestActivityPickup(f.peer, "old-stage", oldArgs, time.Now()); err == nil {
		t.Fatal("old-stage shell accepted")
	}
	packet.GameID = 88
	f.server.observeActivityPackages(f.round, 1, 88, []game.GameplayDataPackage{packet})
	if len(f.round.items) != 2 {
		t.Fatalf("new-stage batch count %d", len(f.round.items))
	}
	f.landItems(t)
	for _, egg := range f.round.items {
		if egg.DispatchTime == 0 {
			t.Fatal("missing new batch identity")
		}
		if err := f.server.requestActivityPickup(f.peer, "second-stage", nativePickupArgs(f, egg.Item), time.Now()); !errors.Is(err, errPetEggAlreadyCollected) {
			t.Fatalf("stage transition reset the claim cap: %v", err)
		}
	}
}

func TestAdventurePetEggDeathOnlyCurrentHeadcountAndClosedRound(t *testing.T) {
	f, card := adventurePetEggFixture(t, 1804, 31039, true, false)
	// Freeze two starting humans, then count only the one still in the room at
	// the actual drop. A stale initial roster must not manufacture extra eggs.
	f.peer.liveRoomID.Store(0)
	body, err := (game.PlayerDeathEvent{PlayerID: 31039, ClientTime: 100, Items: []game.GameItem{{ItemID: card, Row: 2, Col: 3}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	event := game.GameEvent{Schema: game.NotifyPlayerDieEvent, Body: body}
	f.server.observeActivityEvent(f.round, 1, event)
	if len(f.round.items) != 1 || len(f.round.nativePetEggUsed) != 1 {
		t.Fatal("drop did not use current single human count")
	}
	f.peer.liveRoomID.Store(uint32(f.owner.RoomID))
	f.server.observeActivityEvent(f.round, 1, event)
	if len(f.round.items) != 1 {
		t.Fatal("late peer/replay expanded an already earned batch")
	}
	// A different clear can observe the real pet through the death event alone.
	g, other := adventurePetEggFixture(t, 1804, 31039, true, false)
	body, err = (game.PlayerDeathEvent{PlayerID: 31039, ClientTime: 100, Items: []game.GameItem{{ItemID: other, Row: 2, Col: 3}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	g.server.observeActivityEvent(g.round, 1, game.GameEvent{Schema: game.NotifyPlayerDieEvent, Body: body})
	if len(g.round.items) != 2 {
		t.Fatal("death-only pet failed to create N-1 companions")
	}
	g.landItems(t)
	var oldArgs []string
	for _, egg := range g.round.items {
		oldArgs = nativePickupArgs(g, egg.Item)
		break
	}
	if _, err = g.round.adventure.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err = g.round.adventure.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	if _, err = g.round.adventure.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if err = g.server.requestActivityPickup(g.peer, "closed", oldArgs, time.Now()); err == nil {
		t.Fatal("settled battle accepted egg")
	}
}

func TestReleasedClientAdventureDoesNotAnnounceNativeDrop(t *testing.T) {
	for _, contest := range []bool{false, true} {
		t.Run(fmt.Sprintf("contest_%t", contest), func(t *testing.T) {
			f, card := adventurePetEggFixture(t, 1603, 30006, true, false)
			f.round.adventurePetEggs = false
			if contest {
				f.server.contestRooms = map[uint16]*contestPlan{f.owner.RoomID: {}}
			}
			f.server.petCardsByItem = map[uint16]petcatalog.CardLink{uint16(card): {Name: "探险测试宠物"}}
			conn, receiver := net.Pipe()
			t.Cleanup(func() { conn.Close(); receiver.Close() })
			f.server.liveMu.Lock()
			delete(f.server.liveSessions, f.owner.connection)
			f.owner.connection = conn
			f.server.liveSessions[conn] = f.owner
			f.server.liveMu.Unlock()

			item := game.GameItem{ItemID: card, Row: 2, Col: 3}
			event := adventurePetDropEvent(t, 30006, item)
			f.server.observeActivityEvent(f.round, 2, event) // non-host ignored
			f.server.observeActivityEvent(f.round, 1, event)
			f.server.observeActivityPackages(f.round, 1, 77, []game.GameplayDataPackage{{
				PlayerID: 30006, GameID: 77,
				Messages: []game.BattleMessageData{{DataID: game.NotifyNPCDropItem, Data: event.Body}},
			}})
			want := gbkChatBytes(t, "掉落了「探险测试宠物」宠物卡")
			if got := countNativePetNotices(t, receiver, want, f.owner.Profile.PlayerID); got != 0 {
				t.Fatalf("got %d notices about the same native card", got)
			}
			f.round.mu.Lock()
			defer f.round.mu.Unlock()
			if len(f.round.items) != 0 {
				t.Fatalf("created %d private eggs for the released client", len(f.round.items))
			}
		})
	}
}
