package probe

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petegg"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

type releasedPetSeedReader uint32

func (r releasedPetSeedReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	if len(p) >= 8 {
		binary.BigEndian.PutUint32(p[4:8], uint32(r))
	}
	return len(p), nil
}

func TestReleasedClientPetDropPreparedNativeStart(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	s, owner, _, request := bossLimitParty(t, catalog, 11, 2, false)
	t.Cleanup(s.roomActors.close)
	t.Cleanup(s.roomReadyTimeouts.close)
	t.Cleanup(s.roomLobbyPushes.close)
	var seed uint32
	var card uint32
	for seed = 1; seed < 100000; seed++ {
		pet, ok := competitiveBossPetCardReward(11, "sailor", seed)
		if ok {
			card = uint32(pet.CardItemID)
			break
		}
	}
	if card == 0 {
		t.Fatal("no successful original card roll")
	}
	saved := rand.Reader
	rand.Reader = releasedPetSeedReader(seed)
	defer func() { rand.Reader = saved }()
	prepared, err := s.prepareCompetitiveRoomMatchStart(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := game.InspectLocalPacket(prepared.followUp)
	if err != nil {
		t.Fatal(err)
	}
	begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if begin.ItemSeed != seed {
		t.Fatalf("seed %d != %d", begin.ItemSeed, seed)
	}
	packet, err = game.InspectLocalPacket(prepared.startFollowUp)
	if err != nil {
		t.Fatal(err)
	}
	notify, err := game.ParseNotifyGameEventPayload(packet.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if packet.Command != game.GameEventNotifyCommand || notify.Schema != game.CreateNPCBossEvent {
		t.Fatalf("unexpected Boss notification: command=%04x schema=%04x", packet.Command, notify.Schema)
	}
	bosses, err := game.ParseCreateNPCBossNetwork(notify.Body)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, boss := range bosses.Bosses {
		for _, item := range boss.OutfitItems {
			if item.ItemID == uint32(petegg.SceneID) {
				t.Fatal("unsupported egg shell sent")
			}
			if item.ItemID == card && item.ItemCount == 1 {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("original card %d missing: %+v", card, bosses)
	}
	battle, err := s.competitiveBattle(begin.GameID)
	if err != nil {
		t.Fatal(err)
	}
	if len(bosses.Bosses) != 1 {
		t.Fatal("expected one native Boss")
	}
	id := bosses.Bosses[0].BossID
	if err = battle.RecordBossDeathDrops(id, []uint32{card}); err != nil {
		t.Fatalf("native card not in death whitelist: %v", err)
	}
	if _, err = battle.RecordBossDeath(id); err != nil {
		t.Fatal(err)
	}
	if err = battle.RecordBossDeathDrops(id, []uint32{card}); err != nil {
		t.Fatal(err)
	}
	pickup := game.PlayerItemEvent{PlayerID: owner.Profile.PlayerID, ClientTime: 100, ItemID: card, PosX: 20, PosY: 30}
	body, err := pickup.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	notices := 0
	for range 2 {
		if _, err := recordCompetitiveNativePickupFast(body, battle, func(playerID uint16, itemID uint32) {
			if playerID != pickup.PlayerID || itemID != card {
				t.Fatalf("pickup notice for %d and %d", playerID, itemID)
			}
			notices++
		}); err != nil {
			t.Fatal(err)
		}
	}
	if fresh, err := battle.RecordBossPermanentItemPickup(pickup.PlayerID, pickup.ClientTime, card, pickup.PosX, pickup.PosY); notices != 1 || fresh || err != nil {
		t.Fatalf("native pickup notices %d, reliable replay fresh %t: %v", notices, fresh, err)
	}
	if got := battle.CollectedBossItemsForSettlement()[owner.Profile.PlayerID][card]; got != 1 {
		t.Fatalf("native card quantity %d", got)
	}
	round := s.activityRound(begin.GameID)
	if round == nil || len(round.petEggPlans) != 0 {
		t.Fatal("prepared round retained private egg plan")
	}
}

func TestReleasedClientAdventureDisablesAdditionalEggs(t *testing.T) {
	b, err := match.NewAdventureBattle(7, 1649, 1, []match.AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{}
	s.initializeAdventureActivity(1, 7, 1649, b)
	r := s.activityRound(7)
	if r == nil || r.adventurePetEggs {
		t.Fatal("released adventure enabled unsupported egg shells")
	}
}

func TestReleasedClientReadyPartiesKeepNativeCardsPrivateUntilPickup(t *testing.T) {
	var seed uint32
	for seed = 1; seed < 100000; seed++ {
		if pet, hit := competitiveBossPetCardReward(11, "sailor", seed); hit && pet.CardItemID == 28080 {
			break
		}
	}
	if seed == 100000 {
		t.Fatal("missing exclusive fixture")
	}
	for _, humans := range []int{1, 2} {
		t.Run(fmt.Sprint(humans), func(t *testing.T) {
			catalog := bossLimitClientCatalog(t)
			s, owner, state, request := bossLimitParty(t, catalog, 11, humans, false)
			if humans == 1 {
				owner.Profile.Inventory = append(owner.Profile.Inventory, game.NewPermanentItemInfo(30098, 1))
				if err := s.playerStore.Save(t.Context(), owner.UIN, owner.Profile); err != nil {
					t.Fatal(err)
				}
			}
			owner.notePacket(request)
			t.Cleanup(s.roomActors.close)
			t.Cleanup(s.roomReadyTimeouts.close)
			t.Cleanup(s.roomLobbyPushes.close)
			conn, receiver := net.Pipe()
			t.Cleanup(func() { conn.Close(); receiver.Close() })
			owner.connection = conn
			owner.setUIN(owner.UIN)
			owner.setRoomID(owner.RoomID)
			owner.livePlayerID.Store(uint32(owner.Profile.PlayerID))
			s.liveSessions[conn] = owner
			for _, peer := range s.liveSessions {
				peer.livePlayerID.Store(uint32(peer.Profile.PlayerID))
				peer.petEggsReady.Store(true)
			}
			saved := rand.Reader
			rand.Reader = releasedPetSeedReader(seed)
			prepared, err := s.prepareCompetitiveRoomMatchStart(owner, request)
			rand.Reader = saved
			if err != nil {
				t.Fatal(err)
			}
			packet, err := game.InspectLocalPacket(prepared.startFollowUp)
			if err != nil {
				t.Fatal(err)
			}
			notify, err := game.ParseNotifyGameEventPayload(packet.Payload)
			if err != nil {
				t.Fatal(err)
			}
			bossData, err := game.ParseCreateNPCBossNetwork(notify.Body)
			if err != nil || len(bossData.Bosses) != 1 {
				t.Fatalf("BOSS_INFO %v, %v", bossData, err)
			}
			boss := bossData.Bosses[0]
			var nativeCards int
			for _, item := range boss.OutfitItems {
				if item.ItemID == petegg.SceneID {
					t.Fatal("private pet egg sent")
				}
				if item.ItemID == 28080 {
					nativeCards += int(item.ItemCount)
				}
			}
			r := s.activityRound(owner.CurrentGameID)
			if r == nil || len(r.petEggPlans) != 0 || nativeCards != 1 {
				t.Fatalf("ready room had %d native cards and %d private plans", nativeCards, len(r.petEggPlans))
			}
			if state.Snapshot().ActiveGameID == 0 {
				if _, err := s.worldState().StartMatchWithID(owner.UIN, owner.CurrentGameID); err != nil {
					t.Fatal(err)
				}
			}
			s.startActivityRound(owner.RoomID, owner.CurrentGameID)
			if len(s.activityMembers(r)) == 0 {
				t.Fatal("started fixture has no live recipient")
			}
			body, err := (game.PlayerDeathEvent{PlayerID: boss.BossID, ClientTime: 100, PosX: 60, PosY: 60,
				Items: []game.GameItem{{ItemID: 28080, Row: 1, Col: 1}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := game.MarshalGameEventPayload(owner.UIN, 1, game.NotifyPlayerDieEvent, body)
			if err != nil {
				t.Fatal(err)
			}
			death := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload)
			result, err := s.handleCompetitiveDeath(owner, death)
			if err != nil {
				t.Fatalf("death result %v", err)
			}
			if result.afterAccepted != nil {
				result.afterAccepted()
				result.afterAccepted() // duplicate transport callbacks must be harmless
			}
			pet, ok := petplan.ByCardItem(28080)
			if !ok {
				t.Fatal("invalid test card")
			}
			want := gbkChatBytes(t, "掉落了「"+pet.Name+"」宠物卡")
			found := countNativePetNotices(t, receiver, want, owner.Profile.PlayerID)
			r.mu.Lock()
			total := len(r.items)
			r.mu.Unlock()
			if found != 0 || total != 0 {
				t.Fatalf("got %d named notices and %d private eggs", found, total)
			}
		})
	}
}

func countNativePetNotices(t *testing.T, receiver net.Conn, want []byte, recipient uint16) int {
	t.Helper()
	if err := receiver.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	found := 0
	for {
		read := <-readChatPacket(receiver)
		if read.err != nil {
			return found
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command != game.RoomChatNotifyCommand || !bytes.Contains(packet.Payload, want) {
			continue
		}
		if binary.BigEndian.Uint16(packet.Payload[:2]) != game.RoomChatSystemSourcePlayerID ||
			binary.BigEndian.Uint16(packet.Payload[2:4]) != recipient {
			t.Fatal("drop notice was not a personal room system line")
		}
		found++
	}
}
