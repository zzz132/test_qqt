package probe

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type activityProbeFixture struct {
	server      *Server
	owner, peer *connectionSession
	round       *activityRound
}

func newActivityProbeFixture(t *testing.T, boss string) *activityProbeFixture {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "activities.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server.playerStore = store
	server.mapCatalog = footballDurationCatalog(t)
	for _, p := range []*connectionSession{owner, peer} {
		p.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, p.Profile.SectionID, p.UIN, nil))
		p.Profile.Inventory = nil
		p.Profile.GameInfo.Money = 100000
		p.temporaryPlayerID = p.Profile.PlayerID
		if err = store.Save(context.Background(), p.UIN, p.Profile); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := store.GetActivityConfig(context.Background(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg.StartsAt = now.Add(-24 * time.Hour)
	cfg.EarnEndsAt = now.Add(21 * 24 * time.Hour)
	cfg.ClaimEndsAt = now.Add(24 * 24 * time.Hour)
	cfg.CleanupAt = cfg.ClaimEndsAt
	cfg.Convert.StartsAt = cfg.ClaimEndsAt.Add(-24 * time.Hour)
	cfg.Convert.EndsAt = cfg.ClaimEndsAt
	for i := range cfg.BossDrops.Bosses {
		cfg.BossDrops.Bosses[i].MinElapsedSeconds = 0 // Timer behavior has a dedicated server-clock test.
		for j := range cfg.BossDrops.Bosses[i].Drops {
			cfg.BossDrops.Bosses[i].Drops[j].ChanceBPS = 10000
		}
	}
	for i := range cfg.DropSources {
		cfg.DropSources[i].ChanceBPS = 10000
		cfg.DropSources[i].MinElapsedSeconds = 0
	}
	if _, err = store.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	f := &activityProbeFixture{server: server, owner: owner, peer: peer}
	f.startRound(t, 77, 1, boss)
	return f
}
func (f *activityProbeFixture) startRound(t *testing.T, id, mapID uint32, boss string) {
	t.Helper()
	s := f.server
	if f.round != nil {
		if _, err := s.worldState().CompleteMatch(f.owner.UIN, f.round.matchID); err != nil {
			t.Fatal(err)
		}
	}
	// Production game IDs are allocated once per process. These fixtures reuse
	// a literal ID across rounds, so drop the previous round's decision record
	// and let this round's real start create a fresh one.
	resetProbeSettlementGate(s, id)
	if _, err := s.worldState().SetReady(f.peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.worldState().StartMatchWithID(f.owner.UIN, id); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureRoomSettlementGate(id); err != nil {
		t.Fatal(err)
	}
	participants := []match.CompetitiveParticipant{
		{UIN: f.owner.UIN, PlayerID: f.owner.Profile.PlayerID, RoleID: 7, TeamID: 1, Source: match.CompetitiveParticipantHuman},
		{UIN: f.peer.UIN, PlayerID: f.peer.Profile.PlayerID, RoleID: 8, TeamID: 2, Source: match.CompetitiveParticipantHuman},
		{PlayerID: 3, RoleID: 7, TeamID: 3, Source: match.CompetitiveParticipantVirtualAI},
	}
	rules := match.CompetitiveRuleConfig{}
	if boss != "" {
		rules = match.CompetitiveRuleConfig{Objective: match.CompetitiveObjectiveBoss, ConclusionPolicy: match.CompetitiveConclusionClientRule, TeamTopology: match.CompetitiveTeamsCooperative, BossID: boss, BossEntityIDs: []uint16{30001}}
		for i := range participants {
			participants[i].TeamID = 1
		}
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(id, mapID, 1, participants, rules)
	if err != nil {
		t.Fatal(err)
	}
	if s.competitiveBattles == nil {
		s.competitiveBattles = map[uint32]*match.CompetitiveBattle{}
	}
	s.competitiveBattles[id] = battle
	f.owner.CurrentGameID = id
	f.peer.CurrentGameID = id
	f.round = newActivityRound(battle)
	f.round.roomID = f.owner.RoomID
	f.round.started = true
	s.activityRounds.Store(id, f.round)
}
func (f *activityProbeFixture) drop(t *testing.T, source string) []game.GameItem {
	t.Helper()
	f.server.dropActivity(f.round, activities.HalloweenID, source, 0)
	f.landItems(t)
	items := []game.GameItem{}
	for _, i := range f.round.items {
		items = append(items, i.Item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Row != items[j].Row {
			return items[i].Row < items[j].Row
		}
		return items[i].Col < items[j].Col
	})
	return items
}
func (f *activityProbeFixture) move(t *testing.T, p *connectionSession, item game.GameItem) {
	t.Helper()
	x, y := uint16(item.Col)*40+20, uint16(item.Row)*40+20
	body, err := (game.PlayerMove{PlayerID: p.Profile.PlayerID, Entries: []game.PlayerMoveEntry{{PlayerID: p.Profile.PlayerID, Move: game.PlayerMoveSequence{TimeStamp: 100, CurrentPosX: x, CurrentPosY: y, EndPosX: x, EndPosY: y}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	f.server.observeActivityEvent(f.round, p.Profile.PlayerID, game.GameEvent{Schema: game.PlayerMoveSchema, Body: body})
}
func (f *activityProbeFixture) pickup(t *testing.T, p *connectionSession, item game.GameItem, rid string) error {
	t.Helper()
	args := []string{strconv.FormatUint(uint64(f.round.wireID()), 10), strconv.FormatUint(uint64(item.ItemID), 10), strconv.Itoa(int(item.Col)*40 + 20), strconv.Itoa(int(item.Row)*40 + 20), "101"}
	_, err := f.server.pickupActivityCommand(p, rid, args, time.Now())
	return err
}

// Test-only two-party driver. Production has no single-message award endpoint.
// Dedicated bridge tests below exercise candidate and confirmation separately.
func (s *Server) pickupActivityCommand(p *connectionSession, rid string, args []string, at time.Time) ([]uint16, error) {
	if len(args) != 5 {
		return nil, activities.ErrInvalid
	}
	r := s.activityRound(p.CurrentGameID)
	if r == nil {
		return nil, activities.ErrInvalid
	}
	x, _ := strconv.Atoi(args[2])
	y, _ := strconv.Atoi(args[3])
	id, _ := strconv.Atoi(args[1])
	item := r.items[activitySceneKey{uint32(id), byte(y / 40), byte(x / 40)}]
	if item == nil {
		return nil, activities.ErrPickupClaimed
	}
	request := append(append([]string{}, args...), fmt.Sprint(item.DispatchTime))
	if err := s.requestActivityPickup(p, rid, request, at); err != nil {
		return nil, err
	}
	if item.ClaimedBy == p.UIN {
		return []uint16{uint16(id)}, nil
	}
	for _, arb := range s.activityMembers(r) {
		if r.isArbitrator(arb.Profile.PlayerID) {
			_, changed, err := s.confirmActivityPickup(arb, append(request, fmt.Sprint(p.Profile.PlayerID)), at)
			return changed, err
		}
	}
	return nil, errActivityPickupPending
}
func (f *activityProbeFixture) state(t *testing.T, p *connectionSession) activities.State {
	t.Helper()
	state, err := f.server.playerStore.ActivityState(context.Background(), p.UIN, activities.HalloweenID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return state
}
func TestActivityScenePickupPersistsReplaysAndCompetes(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	items := f.drop(t, activities.SourceCompetitive)
	if len(items) != 2 {
		t.Fatalf("generated %d items", len(items))
	}
	if err := f.pickup(t, f.owner, items[0], "pickup-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.pickup(t, f.owner, items[0], "pickup-1"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := f.pickup(t, f.peer, items[0], "competitor"); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatalf("other player: %v", err)
	}
	if err := f.pickup(t, f.owner, items[1], "pickup-2"); err != nil {
		t.Fatal(err)
	}
	state := f.state(t, f.owner)
	if state.Inventory[activities.CandyID] != 2 || state.DailyCounts["drop:competitive"] != 2 {
		t.Fatal(state)
	}
	if f.state(t, f.peer).Inventory[activities.CandyID] != 0 {
		t.Fatal("other player received claimed item")
	}
	// Persistence is immediate and independent of later round completion.
	f.owner.setRoomID(0)
	profile, err := f.server.playerStore.Load(context.Background(), f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, i := range profile.Inventory {
		if i.ItemID == activities.CandyID && i.NumOfItem == 2 {
			found = true
		}
	}
	if !found {
		t.Fatal("pickup lost on leaving")
	}
}
func TestActivitySceneFullQuotaLeavesObjectForPeer(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	cfg, _ := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
	cfg.DropSources[0].DailyLimit = 1
	if _, err := f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	items := f.drop(t, activities.SourceCompetitive)
	if len(items) != 2 {
		t.Fatal(items)
	}
	if err := f.pickup(t, f.owner, items[0], "first"); err != nil {
		t.Fatal(err)
	}
	if err := f.pickup(t, f.owner, items[1], "full"); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	if err := f.pickup(t, f.peer, items[1], "peer"); err != nil {
		t.Fatalf("quota exhausted object: %v", err)
	}
	if f.state(t, f.owner).Inventory[activities.CandyID] != 1 || f.state(t, f.peer).Inventory[activities.CandyID] != 1 {
		t.Fatal("incorrect split")
	}
}
func TestActivitySceneRequiresRealHumansAndCurrentPresence(t *testing.T) {
	for _, mode := range []string{"one-start-human", "departed-before-drop"} {
		t.Run(mode, func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			if mode == "one-start-human" {
				delete(f.round.humans, 2)
			} else {
				f.peer.setRoomID(0)
			}
			if items := f.drop(t, activities.SourceCompetitive); len(items) != 0 {
				t.Fatalf("%s: %+v", mode, items)
			}
			if mode == "departed-before-drop" {
				f.peer.setRoomID(f.round.roomID)
				if items := f.drop(t, activities.SourceCompetitive); len(items) != 0 {
					t.Fatal("failed generation was retried after reconnect")
				}
			}
		})
	}
	f := newActivityProbeFixture(t, "")
	items := f.drop(t, activities.SourceCompetitive)
	if len(items) != 2 {
		t.Fatal(items)
	}
	ai := &connectionSession{UIN: 1000003, RoomID: f.owner.RoomID, CurrentGameID: f.owner.CurrentGameID, Profile: game.DefaultPlayerProfile()}
	ai.Profile.PlayerID = 3
	if err := f.pickup(t, ai, items[0], "ai"); !errors.Is(err, activities.ErrInvalid) {
		t.Fatal(err)
	}
	if f.round.items[activitySceneKey{ItemID: items[0].ItemID, Row: items[0].Row, Col: items[0].Col}].ClaimedBy != 0 {
		t.Fatal("AI consumed material")
	}
	// An already generated item remains available after a teammate leaves.
	f.peer.setRoomID(0)
	if err := f.pickup(t, f.owner, items[0], "after-departure"); err != nil {
		t.Fatal(err)
	}
}
func TestActivitySceneBossListsAndIndependentCaps(t *testing.T) {
	for _, tc := range []struct {
		boss   string
		item   uint32
		source string
	}{
		{"sailor", uint32(activities.CandyID), activities.SourceBoss5},
		{"ghost_griffin", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"christmas_griffin", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"hook", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"first_mate", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"rooney", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"great_nian", uint32(activities.GiftBoxID), activities.SourceBossHigh},
		{"thief_griffin", uint32(activities.CandyID), activities.SourceBoss5},
		{"little_nian", uint32(activities.CandyID), activities.SourceBoss5},
		{"cristiano", uint32(activities.CandyID), activities.SourceBoss5},
	} {
		t.Run(tc.boss, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			f.server.dropBossActivity(f.owner.RoomID, f.owner.CurrentGameID, game.PlayerDeathEvent{PlayerID: 30001, PosX: 20, PosY: 20})
			if tc.item == 0 {
				if len(f.round.items) != 0 {
					t.Fatal("unlisted boss dropped event item")
				}
				return
			}
			if len(f.round.items) != 2 {
				t.Fatalf("boss items=%d", len(f.round.items))
			}
			for _, item := range f.round.items {
				if item.Item.ItemID != tc.item || item.Source != activities.BossDropSource(tc.boss, tc.source) {
					t.Fatal(item)
				}
			}
			f.landItems(t)
			i := 0
			for _, item := range f.round.items {
				i++
				if err := f.pickup(t, f.owner, item.Item, fmt.Sprintf("all-boss-%s-%d", tc.boss, i)); err != nil {
					t.Fatal(err)
				}
			}
			state := f.state(t, f.owner)
			if state.Inventory[uint16(tc.item)] != 2 || state.DailyCounts["drop:"+tc.source] != 2 {
				t.Fatal(state)
			}
		})
	}
	f := newActivityProbeFixture(t, "")
	cfg, _ := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
	cfg.DropSources[0].DailyLimit = 1
	if _, err := f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	first := f.drop(t, activities.SourceCompetitive)
	if err := f.pickup(t, f.owner, first[0], "mode1"); err != nil {
		t.Fatal(err)
	}
	f.startRound(t, 78, 1001, "")
	next := f.drop(t, activities.SourceCompetitive)
	if err := f.pickup(t, f.owner, next[0], "mode2"); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatalf("new game/mode reset quota: %v", err)
	}
	f.startRound(t, 79, 1, "sailor")
	f.server.dropBossActivity(f.owner.RoomID, 79, game.PlayerDeathEvent{PlayerID: 30001})
	f.landItems(t)
	for _, item := range f.round.items {
		if err := f.pickup(t, f.owner, item.Item, "boss-separate"); err != nil {
			t.Fatalf("separate boss cap: %v", err)
		}
		break
	}
	state := f.state(t, f.owner)
	if state.DailyCounts["drop:competitive"] != 1 || state.DailyCounts["drop:boss5"] != 1 {
		t.Fatal(state)
	}
}
func TestActivitySceneRejectsPeerMinting(t *testing.T) {
	for _, id := range []uint32{32005, 32006, 33001} {
		body, err := (game.DispatchItemData{Items: []game.GameItem{{ItemID: id, Row: 1, Col: 1}}}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		if err = validateActivityPeerEvent(game.GameEvent{Schema: game.NotifyDispatchItem, Body: body}); err == nil {
			t.Fatalf("peer minted %d", id)
		}
		body, err = (game.PlayerItemEvent{PlayerID: 1, ItemID: id, PosX: 60, PosY: 60}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		if err = validateActivityPeerEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: body}); err == nil {
			t.Fatalf("peer credited %d", id)
		}
	}
	f := newActivityProbeFixture(t, "")
	items := f.drop(t, activities.SourceCompetitive)
	if len(items) != 2 {
		t.Fatal(fmt.Sprint(items))
	}
}

func (f *activityProbeFixture) landItems(t *testing.T) {
	t.Helper()
	at := time.Now()
	for _, entry := range f.round.items {
		entry.NotBefore = at.Add(-time.Second)
		for _, p := range []*connectionSession{f.owner, f.peer} {
			if p.liveRoomID.Load() != uint32(f.round.roomID) {
				continue
			}
			if err := f.server.recordActivityLanding(p, activityLandingArgs(f.round, entry), at); err != nil {
				t.Fatalf("landing player %d: %v", p.UIN, err)
			}
		}
	}
}
func activityLandingArgs(r *activityRound, entry *activitySceneItem) []string {
	return []string{strconv.FormatUint(uint64(r.wireID()), 10), strconv.FormatUint(uint64(entry.Item.ItemID), 10), strconv.Itoa(int(entry.Item.Row)), strconv.Itoa(int(entry.Item.Col)), strconv.FormatUint(uint64(entry.DispatchTime), 10)}
}

func TestActivitySceneRequiresOnlyCollectorsCurrentBatchLanding(t *testing.T) {
	for _, tc := range []struct{ boss, source string }{
		{"", activities.SourceCompetitive},
		{"sailor", activities.SourceBoss5},
		{"ghost_griffin", activities.SourceBossHigh},
	} {
		t.Run(tc.source, func(t *testing.T) {
			f := newActivityProbeFixture(t, tc.boss)
			f.server.dropActivity(f.round, activities.HalloweenID, tc.source, 0)
			var entry *activitySceneItem
			for _, i := range f.round.items {
				entry = i
				break
			}
			if entry == nil {
				t.Fatal("missing drop")
			}
			now := time.Now()
			entry.NotBefore = now.Add(time.Minute)
			args := activityLandingArgs(f.round, entry)
			if err := f.server.recordActivityLanding(f.peer, args, now); err != nil {
				t.Fatalf("early landing receipt was lost: %v", err)
			}
			if err := f.pickup(t, f.owner, entry.Item, "airborne"); !errors.Is(err, errActivityPickupNotLanded) {
				t.Fatalf("airborne pickup: %v", err)
			}
			entry.NotBefore = now.Add(-time.Second)
			wrong := append([]string(nil), args...)
			wrong[4] = strconv.FormatUint(uint64(entry.DispatchTime)+1, 10)
			if err := f.server.recordActivityLanding(f.owner, wrong, now); err == nil {
				t.Fatal("accepted a different batch")
			}
			// A peer's observation cannot stand in for the collector's own.
			if err := f.server.recordActivityLanding(f.peer, args, now); err != nil {
				t.Fatal(err)
			}
			if err := f.pickup(t, f.owner, entry.Item, "owner-not-landed"); !errors.Is(err, errActivityPickupNotLanded) {
				t.Fatalf("accepted unconfirmed collector: %v", err)
			}
			delete(entry.Landed, f.peer.UIN)
			if err := f.server.recordActivityLanding(f.owner, args, now); err != nil {
				t.Fatal(err)
			}
			// The peer remains in the room but never confirms this item landing.
			for i := 0; i < 2; i++ {
				if err := f.pickup(t, f.owner, entry.Item, "owner-only"); err != nil {
					t.Fatal(err)
				}
			}
			state := f.state(t, f.owner)
			if state.Inventory[uint16(entry.Item.ItemID)] != 1 || state.DailyCounts["drop:"+tc.source] != 1 {
				t.Fatalf("missing or duplicate collector award: %+v", state)
			}
			if f.state(t, f.peer).Inventory[uint16(entry.Item.ItemID)] != 0 {
				t.Fatal("peer received award")
			}
			if err := f.pickup(t, f.peer, entry.Item, "competitor"); !errors.Is(err, activities.ErrPickupClaimed) {
				t.Fatalf("peer reclaimed collector item: %v", err)
			}
		})
	}
}
func TestActivitySceneDeadPresentPlayerCanConfirmLanding(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.server.dropActivity(f.round, activities.HalloweenID, activities.SourceCompetitive, 0)
	var entry *activitySceneItem
	for _, i := range f.round.items {
		entry = i
		break
	}
	if entry == nil {
		t.Fatal("missing drop")
	}
	if _, err := f.round.battle.RecordDeath(f.peer.Profile.PlayerID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	entry.NotBefore = now.Add(-time.Second)
	if err := f.server.recordActivityLanding(f.peer, activityLandingArgs(f.round, entry), now); err != nil {
		t.Fatalf("dead but present observer cannot confirm: %v", err)
	}
	if !entry.Landed[f.peer.UIN] {
		t.Fatal("confirmation not recorded")
	}
	if err := f.pickup(t, f.peer, entry.Item, "dead-pickup"); err == nil {
		t.Fatal("dead player collected material")
	}
	outsider := &connectionSession{UIN: 999999, RoomID: f.round.roomID, CurrentGameID: f.round.matchID, Profile: f.peer.Profile}
	if err := f.server.recordActivityLanding(outsider, activityLandingArgs(f.round, entry), now); err == nil {
		t.Fatal("outside spectator confirmed another room's item")
	}
}
func TestActivitySceneDepartedPlayerDoesNotBlockLanding(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.server.dropActivity(f.round, activities.HalloweenID, activities.SourceCompetitive, 0)
	var entry *activitySceneItem
	for _, i := range f.round.items {
		entry = i
		break
	}
	if entry == nil {
		t.Fatal("missing drop")
	}
	now := time.Now()
	entry.NotBefore = now.Add(-time.Second)
	if err := f.server.recordActivityLanding(f.owner, activityLandingArgs(f.round, entry), now); err != nil {
		t.Fatal(err)
	}
	f.peer.setRoomID(0)
	if err := f.pickup(t, f.owner, entry.Item, "remaining-player"); err != nil {
		t.Fatalf("departed peer blocked landing: %v", err)
	}
}

func TestActivityConfiguredSingleHumanDrop(t *testing.T) {
	for _, source := range []string{activities.SourceCompetitive, activities.SourceBoss5, activities.SourceBossHigh} {
		t.Run(source, func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
			if err != nil {
				t.Fatal(err)
			}
			for i := range cfg.BossDrops.Bosses {
				for j := range cfg.BossDrops.Bosses[i].Drops {
					cfg.BossDrops.Bosses[i].Drops[j].ChanceBPS = 10000
				}
			}
			for i := range cfg.DropSources {
				cfg.DropSources[i].MinRealPlayers = 1
				cfg.DropSources[i].DelayMinSeconds = 0
				cfg.DropSources[i].DelayMaxSeconds = 0
			}
			carrier := activities.DefaultCarrierRule()
			carrier.CompetitiveDelaySeconds = 1
			cfg.Carrier = &carrier
			if _, err = f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "test"); err != nil {
				t.Fatal(err)
			}
			delete(f.round.humans, 2)
			f.peer.liveRoomID.Store(0)
			if source == activities.SourceCompetitive {
				f.round.started = false
				f.server.startActivityRound(f.owner.RoomID, f.round.matchID)
				deadline := time.Now().Add(2 * time.Second)
				for {
					f.round.mu.Lock()
					count := len(f.round.items)
					f.round.mu.Unlock()
					if count == 2 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("single-human flight was not scheduled")
					}
					time.Sleep(time.Millisecond)
				}
			} else if items := f.drop(t, source); len(items) != 2 {
				t.Fatalf("single-human configured drop: %v", items)
			}
		})
	}
}
