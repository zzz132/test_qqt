package probe

import (
	"encoding/binary"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petegg"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestPetEggPickupSendsPrivateContentsOnceForHighPlayerID(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		reward        petegg.Reward
	}{
		{"empty", "打开宠物蛋：空空如也。", petegg.Reward{}},
		{"food", "打开宠物蛋：获得宠物粮食小×1。", petegg.Reward{ItemID: 26002, Quantity: 1}},
		{"card", "打开宠物蛋：获得小萝莉×1。", petegg.Reward{ItemID: 28085, Quantity: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newActivityProbeFixture(t, "sailor")
			cleanupTestTCPSenders(t, f.server)
			const collectorID = 18117
			f.peer.Profile.PlayerID = collectorID
			f.peer.temporaryPlayerID = collectorID
			f.peer.livePlayerID.Store(collectorID)
			f.startRound(t, 78, 1, "sailor")
			f.server.itemNamesByID = map[uint16]string{26002: "宠物粮食小", 28085: "小萝莉"}

			clients := make([]net.Conn, 0, 2)
			for _, session := range []*connectionSession{f.owner, f.peer} {
				server, client := net.Pipe()
				t.Cleanup(func() { client.Close(); server.Close() })
				delete(f.server.liveSessions, session.connection)
				session.connection = server
				f.server.liveSessions[server] = session
				clients = append(clients, client)
			}
			f.round.petEggPlans = map[uint16]uint16{30001: 28047}
			f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001})
			f.landItems(t)
			for _, egg := range f.round.items {
				egg.EggReward = tc.reward
				args := nativePickupArgs(f, egg.Item)
				if err := f.server.requestActivityPickup(f.peer, "egg", args, time.Now()); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					got, _, err := f.server.confirmActivityPickup(f.owner, append(args, strconv.Itoa(collectorID)), time.Now())
					if err != nil || got != f.peer.UIN {
						t.Fatalf("confirm collector %d: account %d, %v", collectorID, got, err)
					}
				}
				break
			}
			// Both clients receive the two batch frames and the original and
			// replayed removals. The owner also receives the pickup request,
			// while only the collector receives the contents notification.
			for index, client := range clients {
				if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
					t.Fatal(err)
				}
				receipts := 0
				for range 5 {
					read := <-readChatPacket(client)
					if read.err != nil {
						t.Fatal(read.err)
					}
					packet, err := game.InspectLocalPacket(read.packet)
					if err != nil {
						t.Fatal(err)
					}
					if packet.Command != game.RoomChatNotifyCommand {
						continue
					}
					content, err := simplifiedchinese.GBK.NewDecoder().Bytes(packet.Payload[6:])
					if err != nil || string(content) != tc.message ||
						binary.BigEndian.Uint16(packet.Payload[:2]) != game.RoomChatSystemSourcePlayerID ||
						binary.BigEndian.Uint16(packet.Payload[2:4]) != collectorID {
						t.Fatalf("wrong private pickup notice %q (%v)", content, err)
					}
					receipts++
				}
				if receipts != index {
					t.Fatalf("client %d got %d contents notices, want %d", index, receipts, index)
				}
			}
		})
	}
}

func TestPetEggPrinceRollsStayDisabledForReleasedClient(t *testing.T) {
	server := &Server{}
	for _, tc := range []struct {
		boss  string
		mapID uint32
		small bool
	}{
		{"jie_prince", 217, true},
		{match.GoldenPrinceID, 218, false},
	} {
		t.Run(tc.boss, func(t *testing.T) {
			seen := make(map[petplan.Rank]bool)
			for seed := uint32(1); seed <= 10_000; seed++ {
				roll := competitiveBossPetRoll(seed, tc.boss, "grade", 10_000)
				var want petplan.Rank
				var wantCard uint16
				if tc.small {
					switch {
					case roll < 750:
						want = petplan.RankB
					case roll < 1_750:
						want = petplan.RankC
					case roll < 3_250:
						want = petplan.RankD
					}
				} else {
					switch {
					case roll < 100:
						want = petplan.RankS
						wantCard = petplan.StarfleeceCardItemID
					case roll < 600:
						want = petplan.RankA
						wantCard = petplan.LittleLoliCardItemID
					case roll < 2_100:
						want = petplan.RankB
					case roll < 4_100:
						want = petplan.RankC
					case roll < 7_100:
						want = petplan.RankD
					}
				}
				inventory, err := server.competitiveBossRewardItems(tc.mapID, tc.boss, seed, 4)
				if err != nil {
					t.Fatal(err)
				}
				boss := game.CreateNPCBoss{Bosses: []game.CompetitiveBossInfo{{BossID: 30001, OutfitItems: inventory.OutfitItems}}}
				plans := prepareBossPetEggs(&boss)
				rolledPet, rolled := competitiveBossPetCardReward(tc.mapID, tc.boss, seed)
				if rolled != (want != "") || rolled && (rolledPet.Rank != want || wantCard != 0 && rolledPet.CardItemID != wantCard) {
					t.Fatalf("roll %d: expected rank %q and exclusive card %d, got %+v/%t", roll, want, wantCard, rolledPet, rolled)
				}
				if len(plans) != 0 || len(boss.Bosses[0].OutfitItems) != 0 || len(inventory.NormalItems) != 0 {
					t.Fatalf("unsupported prince eggs re-enabled at roll %d: plans %v and native boss %+v", roll, plans, boss.Bosses[0])
				}
				seen[want] = true
			}
			if !seen[""] || !seen[petplan.RankB] || !seen[petplan.RankC] || !seen[petplan.RankD] || (!tc.small && (!seen[petplan.RankS] || !seen[petplan.RankA])) {
				t.Fatalf("incomplete roll coverage %v", seen)
			}
		})
	}
	for _, pet := range petplan.BossPoolByRank(petplan.RankA) {
		if pet.CardItemID == petplan.LittleLoliCardItemID {
			t.Fatal("exclusive pet entered the general A pool")
		}
	}
}

func TestPetEggPreparationPreservesOriginalPetRoll(t *testing.T) {
	s := &Server{}
	for seed := uint32(1); seed <= 1000; seed++ {
		inventory, err := s.competitiveBossRewardItems(124, "sailor", seed, 4)
		if err != nil {
			t.Fatal(err)
		}
		original, hit := competitiveBossPetCardReward(124, "sailor", seed)
		data := game.CreateNPCBoss{Bosses: []game.CompetitiveBossInfo{{BossID: 30001, OutfitItems: inventory.OutfitItems}}}
		plans := prepareBossPetEggs(&data)
		if (len(plans) == 1) != hit || hit && plans[30001] != original.CardItemID {
			t.Fatalf("seed %d: %v hit %t pet %+v", seed, plans, hit, original)
		}
		for _, item := range data.Bosses[0].OutfitItems {
			if petegg.IsCard(item.ItemID) {
				t.Fatal("native pet duplicates personal egg")
			}
		}
	}
}

func TestPetEggSpecialRewardPathsStayNative(t *testing.T) {
	for _, tc := range []struct {
		mapID uint32
		items []game.BossItemInfo
	}{
		{124, []game.BossItemInfo{{ItemID: 28047, ItemCount: 2}}},
		{124, []game.BossItemInfo{{ItemID: 28047, ItemCount: 1}, {ItemID: 28080, ItemCount: 1}}},
	} {
		data := game.CreateNPCBoss{Bosses: []game.CompetitiveBossInfo{{BossID: 30001, OutfitItems: tc.items}}}
		if plans := prepareBossPetEggs(&data); len(plans) != 0 || len(data.Bosses[0].OutfitItems) != len(tc.items) {
			t.Fatalf("special path changed: %+v", tc)
		}
	}
}

func TestPetEggGoldenPrinceCardAdoptsAndEntersCodex(t *testing.T) {
	f := newActivityProbeFixture(t, match.GoldenPrinceID)
	cleanupTestTCPSenders(t, f.server)
	_, cells, ok := f.server.mapCatalog.ActivityGeometry(f.round.mapID())
	if !ok || len(cells) == 0 {
		t.Fatal("missing activity floor")
	}
	cell := cells[0]
	death := game.PlayerDeathEvent{PlayerID: 30001, PosX: uint16(cell.Col)*40 + 20, PosY: uint16(cell.Row)*40 + 20}
	f.round.petEggPlans = map[uint16]uint16{30001: petplan.LittleLoliCardItemID}
	f.server.dropBossPetEggs(f.round, death, game.GameItem{Row: cell.Row, Col: cell.Col})
	if len(f.round.items) != 2 {
		t.Fatalf("expected two eggs, got %d", len(f.round.items))
	}
	f.landItems(t)
	var cardPicked bool
	for _, entry := range f.round.items {
		if entry.Item.Row == cell.Row && entry.Item.Col == cell.Col {
			t.Fatal("egg overlapped an existing victory drop")
		}
		if entry.EggReward.ItemID == petplan.LittleLoliCardItemID {
			args := nativePickupArgs(f, entry.Item)
			if err := f.server.requestActivityPickup(f.peer, "loli-egg", args, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); err != nil {
				t.Fatal(err)
			}
			cardPicked = true
		}
	}
	if !cardPicked {
		t.Fatal("the batch did not contain the exclusive card")
	}
	catalog, err := petcatalog.Load(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if err != nil {
		t.Fatal(err)
	}
	var card petcatalog.CardLink
	for _, link := range catalog.CardLinks {
		if link.ItemID == petplan.LittleLoliCardItemID {
			card = link
			break
		}
	}
	players, err := f.server.players()
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := players.AdoptPetFromCard(t.Context(), f.peer.UIN, card)
	if err != nil || adopted.Pet.PetTypeID != 25049 || len(card.InnateSkills) != 3 {
		t.Fatalf("unexpected adoption %+v: %v", adopted, err)
	}
	entries, err := f.server.playerStore.ListPetCodex(t.Context(), f.peer.UIN)
	if err != nil || len(entries) != 65 {
		t.Fatalf("codex entries %d: %v", len(entries), err)
	}
	if entry := entries[len(entries)-1]; entry.CardItemID != petplan.LittleLoliCardItemID || !entry.Acquired || entry.Activated {
		t.Fatalf("unexpected codex entry %+v", entry)
	}
}

func TestPetEggPrinceCrowdedFloorPreservesEquipmentCells(t *testing.T) {
	f := newActivityProbeFixture(t, match.GoldenPrinceID)
	cleanupTestTCPSenders(t, f.server)
	_, cells, ok := f.server.mapCatalog.ActivityGeometry(f.round.mapID())
	if !ok || len(cells) < 4 {
		t.Fatal("missing activity floor")
	}
	f.round.petEggPlans = map[uint16]uint16{30001: petplan.StarfleeceCardItemID}
	loot := make([]game.GameItem, 0, len(cells)-1)
	for i, cell := range cells[1:] {
		item := game.GameItem{ItemID: uint32(sceneelement.SugarCoin100), Row: cell.Row, Col: cell.Col}
		if i < 2 {
			item.ItemID = 32997 + uint32(i)
		}
		loot = append(loot, item)
	}
	f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001}, loot...)
	free := activitySceneKey{petegg.SceneID, cells[0].Row, cells[0].Col}
	if len(f.round.items) != 2 || f.round.items[free] == nil {
		t.Fatalf("expected an egg in the only empty cell and one shared with sugar: %v", f.round.items)
	}
	starfleeceEggs := 0
	for _, entry := range f.round.items {
		if entry.EggReward.ItemID == petplan.StarfleeceCardItemID && entry.EggReward.Quantity == 1 {
			starfleeceEggs++
		}
	}
	if starfleeceEggs != 1 {
		t.Fatalf("expected exactly one Starfleece card egg, got %d", starfleeceEggs)
	}
	for _, cell := range cells[1:3] {
		if f.round.occupied[[2]byte{cell.Row, cell.Col}] {
			t.Fatal("egg reserved an equipment cell")
		}
	}
}

func TestPetEggSoloEmptyAndRemovedRound(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	f.peer.liveRoomID.Store(0)
	f.round.petEggPlans = map[uint16]uint16{30001: 28047}
	f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001})
	if len(f.round.items) != 1 {
		t.Fatalf("solo generated %d", len(f.round.items))
	}
	f.landItems(t)
	for _, entry := range f.round.items {
		if entry.EggReward.ItemID != 28047 {
			t.Fatal("solo lost guaranteed pet on successful trigger")
		}
		// Exercise the empty-shell transport separately from the pet selector.
		entry.EggReward = petegg.Reward{}
		args := nativePickupArgs(f, entry.Item)
		if err := f.server.requestActivityPickup(f.owner, "empty-egg", args, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, changed, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); err != nil || len(changed) != 0 || entry.ClaimedBy != f.owner.UIN {
			t.Fatalf("empty claim: %v %v", changed, err)
		}
	}
	f.server.activityRounds.Delete(f.round.matchID)
	f.round.rolled = map[string]bool{}
	f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001})
	if len(f.round.items) != 1 {
		t.Fatal("removed round generated another batch")
	}
}

func TestPetEggBatchOnlyOnSuccessHumanCountAndFreeCollection(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	death := game.PlayerDeathEvent{PlayerID: 30001, PosX: 20, PosY: 20}
	f.server.dropBossPetEggs(f.round, death)
	if len(f.round.items) != 0 {
		t.Fatal("failed original roll generated eggs")
	}
	f.round.petEggPlans = map[uint16]uint16{30001: 28047}
	for i := 0; i < 2; i++ {
		f.server.dropBossPetEggs(f.round, death)
	}
	if len(f.round.items) != 2 {
		t.Fatalf("expected two human eggs (no AI), got %d", len(f.round.items))
	}
	pets := 0
	for _, item := range f.round.items {
		if petegg.IsCard(uint32(item.EggReward.ItemID)) {
			pets++
		}
		if item.Item.ItemID != petegg.SceneID {
			t.Fatal("contents leaked in scene ID")
		}
	}
	if pets != 1 {
		t.Fatalf("pets %d", pets)
	}
	f.landItems(t)
	var args [][]string
	for _, egg := range f.round.items {
		args = append(args, nativePickupArgs(f, egg.Item))
	}
	// Both candidates arrive while the collector still has a free slot. The
	// cap must be checked again when the arbitrator confirms the second egg.
	for _, arg := range args {
		if err := f.server.requestActivityPickup(f.peer, "egg", arg, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, _, err := f.server.confirmActivityPickup(f.owner, append(args[0], "2"), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args[1], "2"), time.Now()); !errors.Is(err, errPetEggAlreadyCollected) {
		t.Fatalf("a second pending egg for one account: %v", err)
	}
	if err := f.server.requestActivityPickup(f.peer, "again", args[1], time.Now()); !errors.Is(err, errPetEggAlreadyCollected) {
		t.Fatalf("a second new egg for one account: %v", err)
	}
	if err := f.server.requestActivityPickup(f.owner, "another player", args[1], time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args[1], "1"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(f.round.petEggClaims) != 2 {
		t.Fatalf("round claims: %v", f.round.petEggClaims)
	}
}

func TestPetEggTwoPendingCollectorsOnlyFirstConfirmedWins(t *testing.T) {
	f := newActivityProbeFixture(t, "sailor")
	cleanupTestTCPSenders(t, f.server)
	f.round.petEggPlans = map[uint16]uint16{30001: 28047}
	f.server.dropBossPetEggs(f.round, game.PlayerDeathEvent{PlayerID: 30001})
	f.landItems(t)
	var egg *activitySceneItem
	for _, entry := range f.round.items {
		egg = entry
		break
	}
	if egg == nil {
		t.Fatal("missing eggs")
	}
	egg.EggReward = petegg.Reward{ItemID: 26010, Quantity: 2}
	args := nativePickupArgs(f, egg.Item)
	for _, p := range []*connectionSession{f.owner, f.peer} {
		if err := f.server.requestActivityPickup(p, "race", args, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "2"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.server.confirmActivityPickup(f.owner, append(args, "1"), time.Now()); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatalf("losing claimant: %v", err)
	}
	for _, p := range []*connectionSession{f.owner, f.peer} {
		profile, err := f.server.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		var count uint32
		for _, item := range profile.Inventory {
			if item.ItemID == 26010 {
				count = item.NumOfItem
			}
		}
		want := uint32(0)
		if p == f.peer {
			want = 2
		}
		if count != want {
			t.Fatalf("account %d got %d want %d", p.UIN, count, want)
		}
	}
}
