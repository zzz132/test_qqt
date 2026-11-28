package probe

import (
	"os"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestGoldenPrinceDesertObservationRoundAuthorityPlacementAndHealIngress(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resource root required")
	}
	s, owner, peer, _ := newBossCoinUDPFixture(t)
	cleanupTestTCPSenders(t, s)
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	s.mapCatalog = catalog
	b, err := match.NewCompetitiveBattleWithRuleConfig(77, 310, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossID: match.GoldenPrinceID, BossEntityIDs: []uint16{30001}})
	if err != nil {
		t.Fatal(err)
	}
	s.competitiveBattles[77] = b
	start := time.Now().Add(-40 * time.Second)
	b.StartGoldenPrinceClock(start, 2000)
	hit := game.NPCUseSkillEvent{ObjectID: 30001, Time: 8000, PosX: 77, SkillID: game.GoldenPrinceHitBase + 9}
	if _, err = s.prepareGoldenPrinceObservation(peer, hit); err == nil {
		t.Fatal("peer changed inner HP")
	}
	wrong := hit
	wrong.PosX = 78
	if _, err = s.prepareGoldenPrinceObservation(owner, wrong); err == nil {
		t.Fatal("foreign round accepted")
	}
	if publish, err := s.prepareGoldenPrinceObservation(owner, hit); err != nil || publish == nil {
		t.Fatal("valid hit ingress failed", err)
	}
	if publish, err := s.prepareGoldenPrinceObservation(owner, hit); err != nil || publish == nil {
		t.Fatal("duplicate hit did not replay its confirmation", err)
	}
	hit.Time = 14000
	hit.SkillID = game.GoldenPrinceHitBase + 8
	if publish, err := s.prepareGoldenPrinceObservation(owner, hit); err != nil || publish == nil {
		t.Fatal("eight HP hit ingress failed", err)
	}
	arena, err := s.goldenPrinceMapData(b.MapID())
	if err != nil {
		t.Fatal(err)
	}
	cast := match.GoldenPrinceCast{Skill: match.GoldenBlood, Tick: 34000}
	notice := goldenPrinceCastNotice(77, cast, arena)
	b.RegisterGoldenPrincePlacement(cast, notice.Items)
	placement := notice
	placement.SkillID = game.GoldenPrincePlacementBase + uint16(match.GoldenBlood)
	placement.PosX = 77
	members := []*connectionSession{owner, peer}
	wires := make([]*roundDispatchWrittenConn, len(members))
	for i, member := range members {
		member.notePacket(testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 7, member.UIN, nil))
		wires[i] = recordMatchStartDelivery(t, s, member)
	}
	earliestExpiry := 17000 + uint32(time.Since(start)/time.Millisecond)
	for range 2 {
		publish, err := s.prepareGoldenPrinceObservation(owner, placement)
		if err != nil || publish == nil {
			t.Fatal("owner placement confirmation or replay failed", err)
		}
		publish()
	}
	latestExpiry := 17000 + uint32(time.Since(start)/time.Millisecond)
	var expires uint32
	for i, member := range members {
		confirmations := 0
		for _, packet := range matchStartDeliveredPackets(t, s, member, wires[i]) {
			if packet.Command != game.GameEventNotifyCommand {
				continue
			}
			event, err := game.ParseNotifyGameEventPayload(packet.Payload)
			if err != nil {
				t.Fatal(err)
			}
			got, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: event.Schema, Body: event.Body})
			if err != nil || got.PosX != 77 || got.Time != cast.Tick ||
				got.SkillID != game.GoldenPrinceCastBase+uint16(match.GoldenBlood) || len(got.Items) != len(placement.Items)+1 {
				t.Fatalf("unexpected blood placement broadcast: %+v, %v", got, err)
			}
			deadline := got.Items[len(placement.Items)].SceneID
			if expires == 0 {
				expires = deadline
			}
			if deadline != expires || deadline < earliestExpiry || deadline > latestExpiry {
				t.Fatalf("blood expiry %d, want shared deadline %d within [%d, %d]", deadline, expires, earliestExpiry, latestExpiry)
			}
			confirmations++
		}
		if confirmations != 2 {
			t.Fatalf("player %d got %d blood confirmations, want two", member.Profile.PlayerID, confirmations)
		}
	}
	bag := notice.Items[0]
	bag.SceneID = cast.Tick
	heal := game.NPCUseSkillEvent{ObjectID: 30001, Time: 42000, PosX: 77, SkillID: game.GoldenPrinceHeal, Items: []game.NPCSkillItem{bag}}
	if publish, err := s.prepareGoldenPrinceObservation(owner, heal); err != nil || publish == nil {
		t.Fatal("heal ingress failed", err)
	}
	if publish, err := s.prepareGoldenPrinceObservation(owner, heal); err != nil || publish != nil {
		t.Fatal("heal replay accepted", err)
	}
	if accepted, loot := b.RecordGoldenPrinceHit(1, 30001, 8, 42000, time.Now()); !accepted || len(loot) != 0 {
		t.Fatal("ingress healing lost the reward low-water mark")
	}
}

func TestGoldenPrinceCastWireAndIndependentRanges(t *testing.T) {
	var cells []mapdata.CompetitiveCell
	for r := byte(0); r < 8; r++ {
		for c := byte(0); c < 8; c++ {
			cells = append(cells, mapdata.CompetitiveCell{Row: r, Col: c})
		}
	}
	arena := mapdata.CompetitiveMap{AirborneCells: cells, Battlefield: mapdata.CompetitiveBattlefield{Width: 8, Height: 8}}
	for s := match.GoldenGlue; s <= match.GoldenNet; s++ {
		cast := match.GoldenPrinceCast{Skill: s, Tick: 32000}
		n := goldenPrinceCastNotice(77, cast, arena)
		wire, err := n.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		got, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: game.NotifyNPCUseSkill, Body: wire})
		if err != nil || got.SkillID != game.GoldenPrinceCastBase+uint16(s) || got.Time != 32000 || got.ObjectID != 30001 {
			t.Fatal("incorrect inner cast", got, err)
		}
		if game.IsJiePrinceObservation(got.SkillID) || game.IsGoldenPrinceObservation(got.SkillID) {
			t.Fatal("server cast accepted as client observation")
		}
		want := 0
		var item uint32
		switch s {
		case match.GoldenGlue:
			want = 5
			item = 43
		case match.GoldenQuestion:
			want = 5
			item = 0x4b81
		case match.GoldenBlood:
			want = 5
			item = 0x4b80
		}
		if len(got.Items) != want {
			t.Fatal("unexpected item count", s, got)
		}
		seen := map[mapdata.CompetitiveCell]bool{}
		for _, i := range got.Items {
			cell := mapdata.CompetitiveCell{Row: i.Row, Col: i.Col}
			if i.SceneID != item || seen[cell] {
				t.Fatal("duplicate/wrong item", i)
			}
			seen[cell] = true
		}
	}
}

func TestGoldenPrinceGeneralOrderEveryParticipant(t *testing.T) {
	candidate, ok := mapdata.LookupCompetitiveBossCandidate(match.GoldenPrinceID)
	if !ok {
		t.Fatal("missing inner candidate")
	}
	players := []match.CompetitiveParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}}
	inventories := map[uint16][]game.ItemInfo{1: {{ItemID: 991, NumOfItem: 2}}, 2: {{ItemID: 990, NumOfItem: 1}}}
	if _, satisfied, err := competitiveBossCandidateConsumptionPlan(candidate, players, inventories, 1); err != nil || satisfied {
		t.Fatal("host's extra order covered missing peer order", err)
	}
	inventories[2] = []game.ItemInfo{{ItemID: 991, NumOfItem: 1}}
	plan, satisfied, err := competitiveBossCandidateConsumptionPlan(candidate, players, inventories, 1)
	if err != nil || !satisfied || len(plan) != 2 {
		t.Fatal("qualified inner party rejected", plan, err)
	}
	for _, p := range players {
		if len(plan[p.PlayerID]) != 1 || plan[p.PlayerID][0].ItemID != 991 || plan[p.PlayerID][0].Count != 1 {
			t.Fatal("wrong per-player order debit", plan)
		}
	}
}
