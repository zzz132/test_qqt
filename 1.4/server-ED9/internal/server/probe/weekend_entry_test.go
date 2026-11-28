package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

var weekendEntryCases = []struct {
	name, instant string
	free          bool
}{
	{"friday_last_second", "2026-11-20T15:59:59Z", false},
	{"saturday_midnight", "2026-11-20T16:00:00Z", true},
	{"sunday_midnight", "2026-11-21T16:00:00Z", true},
	{"sunday_last_second", "2026-11-22T15:59:59Z", true},
	{"monday_midnight", "2026-11-22T16:00:00Z", false},
}

func setWeekendEntryClock(t *testing.T, s *Server, instant string) {
	t.Helper()
	at, err := time.Parse(time.RFC3339, instant)
	if err != nil {
		t.Fatal(err)
	}
	s.config.EnableWeekendFreeTickets = true
	s.entryClock = func() time.Time { return at }
}

// Only the Golden City maps 217/218 waive their own ticket, and only on a
// Beijing weekend. Shared Bosses on 310/311, the forest and every other map
// keep the normal charge; 219/220 have no ticket at all.
func TestWeekendEntryGoldenCityOnlyBeijingBoundaries(t *testing.T) {
	maps := []struct {
		id      uint32
		weekend uint16
	}{
		{217, game.GoldenArmorTicketItemID},
		{218, game.GeneralOrderItemID},
		{310, 0}, {311, 0}, {219, 0}, {220, 0}, {1800, 0}, {1804, 0}, {11, 0}, {0, 0},
	}
	for _, tc := range weekendEntryCases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			setWeekendEntryClock(t, s, tc.instant)
			for _, m := range maps {
				want := uint16(0)
				if tc.free {
					want = m.weekend
				}
				if got := s.weekendFreeTicket(m.id); got != want {
					t.Fatalf("map %d free ticket=%d want %d", m.id, got, want)
				}
			}
			s.config.EnableWeekendFreeTickets = false
			for _, m := range maps {
				if got := s.weekendFreeTicket(m.id); got != 0 {
					t.Fatalf("disabled server waived %d on map %d", got, m.id)
				}
			}
		})
	}
}

// The waiver is bound to one ticket on one map. Ownership-only qualifications,
// the solo cards 99/30098/30099 and every other Boss ticket stay required.
func TestWeekendEntryWaiverBindsTicketToMap(t *testing.T) {
	req := func(id uint16, count uint32, ownershipOnly bool) mapdata.CompetitiveBossItemRequirement {
		return mapdata.CompetitiveBossItemRequirement{ItemID: id, Count: count, OwnershipOnly: ownershipOnly}
	}
	cases := []struct {
		name   string
		waived uint16
		req    mapdata.CompetitiveBossItemRequirement
		want   bool
	}{
		{"golden_armor_on_217", game.GoldenArmorTicketItemID, req(game.GoldenArmorTicketItemID, 1, false), true},
		{"general_order_on_218", game.GeneralOrderItemID, req(game.GeneralOrderItemID, 1, false), true},
		{"general_order_not_waived_by_990", game.GoldenArmorTicketItemID, req(game.GeneralOrderItemID, 1, false), false},
		{"golden_armor_not_waived_by_991", game.GeneralOrderItemID, req(game.GoldenArmorTicketItemID, 1, false), false},
		{"forest_feather_never", game.GoldenArmorTicketItemID, req(lostForestFeatherItemID, 1, false), false},
		{"legacy_mate_ticket_never", game.GoldenArmorTicketItemID, req(450, 30, false), false},
		{"nian_ticket_never", game.GeneralOrderItemID, req(436, 1, false), false},
		{"ownership_only_retained", game.GoldenArmorTicketItemID, req(game.GoldenArmorTicketItemID, 1, true), false},
		{"solo_card_99", game.GoldenArmorTicketItemID, req(99, 1, false), false},
		{"solo_card_30098", game.GoldenArmorTicketItemID, req(30098, 1, false), false},
		{"solo_card_30099", game.GeneralOrderItemID, req(30099, 1, false), false},
		{"no_waiver", 0, req(game.GoldenArmorTicketItemID, 1, false), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := waivedEntryTicket(tc.req, tc.waived); got != tc.want {
				t.Fatalf("waived(ticket=%d, req=%+v)=%t want %t", tc.waived, tc.req, got, tc.want)
			}
		})
	}
}

func weekendEntryPurchasedInventories(participants []match.CompetitiveParticipant, itemID uint16, count uint32) map[uint16][]game.ItemInfo {
	inventories := make(map[uint16][]game.ItemInfo, len(participants))
	for _, participant := range participants {
		if count == 0 {
			inventories[participant.PlayerID] = []game.ItemInfo{}
			continue
		}
		inventories[participant.PlayerID] = []game.ItemInfo{game.NewPermanentItemInfo(itemID, count)}
	}
	return inventories
}

// Real production plan calls: the caller passes the selected map's weekend
// waiver, so a shared Boss on 310/311 cannot ride the 217/218 exemption.
func TestWeekendEntryPlanScopeOnRealCandidates(t *testing.T) {
	participants := []match.CompetitiveParticipant{{PlayerID: 1}, {PlayerID: 2}}
	for _, mapID := range []uint32{310, 311, 211, 701, 905, 411, 510} {
		candidates := mapdata.LookupCompetitiveBossCandidates(mapID)
		if len(candidates) != 1 {
			t.Fatalf("map %d candidates=%d", mapID, len(candidates))
		}
		waived := weekendFreeTicketItemID(mapID) // 0: weekend keeps charging
		if _, satisfied, err := competitiveBossCandidateConsumptionPlanWithFreeTickets(candidates[0], participants, weekendEntryPurchasedInventories(participants, 0, 0), 1, waived); err != nil || satisfied {
			t.Fatalf("map %d qualified without its ticket: %t %v", mapID, satisfied, err)
		}
		ticket := candidates[0].ItemOptions[0].Requirements[0].ItemID
		plan, satisfied, err := competitiveBossCandidateConsumptionPlanWithFreeTickets(candidates[0], participants, weekendEntryPurchasedInventories(participants, ticket, 1), 1, waived)
		if err != nil || !satisfied {
			t.Fatalf("map %d ticket %d did not pay: %t %v", mapID, ticket, satisfied, err)
		}
		for playerID, requirements := range plan {
			if len(requirements) != 1 || requirements[0].ItemID != ticket || requirements[0].Count != 1 {
				t.Fatalf("map %d player %d debit=%+v", mapID, playerID, requirements)
			}
		}
	}
	for _, mapID := range []uint32{217, 218} {
		candidates := mapdata.LookupCompetitiveBossCandidates(mapID)
		if len(candidates) != 1 {
			t.Fatalf("map %d candidates=%d", mapID, len(candidates))
		}
		waived := weekendFreeTicketItemID(mapID)
		plan, satisfied, err := competitiveBossCandidateConsumptionPlanWithFreeTickets(candidates[0], participants, weekendEntryPurchasedInventories(participants, 0, 0), 1, waived)
		if err != nil || !satisfied || len(plan) != 0 {
			t.Fatalf("map %d free plan=%v qualified=%t err=%v", mapID, plan, satisfied, err)
		}
		// The other Golden City ticket never substitutes for this map's one.
		other := uint16(game.GoldenArmorTicketItemID)
		if waived == game.GoldenArmorTicketItemID {
			other = game.GeneralOrderItemID
		}
		plan, satisfied, err = competitiveBossCandidateConsumptionPlanWithFreeTickets(candidates[0], participants, weekendEntryPurchasedInventories(participants, other, 1), 1, 0)
		if err != nil || satisfied || len(plan) != 0 {
			t.Fatalf("map %d accepted foreign ticket %d: %v %t %v", mapID, other, plan, satisfied, err)
		}
	}
}

// Missing-ticket notices follow the same map-scoped waiver.
func TestWeekendEntryMissingNoticeFollowsMapWaiver(t *testing.T) {
	s := &Server{}
	setWeekendEntryClock(t, s, "2026-11-20T16:00:00Z")
	participants := []match.CompetitiveParticipant{{PlayerID: 1}, {PlayerID: 2}}
	inventories := weekendEntryPurchasedInventories(participants, 0, 0)
	profiles := map[uint16]game.PlayerProfile{1: {PlayerID: 1, Nickname: "甲"}, 2: {PlayerID: 2, Nickname: "乙"}}
	free := mapdata.LookupCompetitiveBossCandidates(218)
	if err := s.missingCompetitiveBossItemsOnMap(218, free, participants, inventories, profiles, 1); err != nil {
		t.Fatalf("free Golden City map still demanded a ticket: %v", err)
	}
	for _, mapID := range []uint32{310, 311} {
		candidates := mapdata.LookupCompetitiveBossCandidates(mapID)
		err := s.missingCompetitiveBossItemsOnMap(mapID, candidates, participants, inventories, profiles, 1)
		if err == nil || !strings.Contains(err.Error(), "道具(ID:") {
			t.Fatalf("map %d weekend notice=%v", mapID, err)
		}
		if strings.Contains(err.Error(), "将军令（需持有") || strings.Contains(err.Error(), "金甲票（需持有") {
			t.Fatalf("map %d treated a ticket as ownership-only: %v", mapID, err)
		}
	}
}

func TestWeekendEntryRetainsSoloCardsAndAuthenticatedRoster(t *testing.T) {
	s, sessions := lostForestEntryPartyWithCount(t, 1)
	owner := sessions[0]
	setWeekendEntryClock(t, s, "2026-11-20T16:00:00Z")
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	if _, err := s.prepareAdventureRoomMatchStart(owner, request); err == nil {
		t.Fatal("weekend forest bypassed solo permanent card")
	}
	s, sessions = lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	setWeekendEntryClock(t, s, "2026-11-20T16:00:00Z")
	participants, err := s.localAdventureParticipants(owner)
	if err != nil {
		t.Fatal(err)
	}
	peer.transportClosed.Store(true)
	if _, err := s.consumeAdventureEntry(owner, 1800, participants); err == nil {
		t.Fatal("weekend forest bypassed authenticated roster")
	}
}

// The Lost Forest keeps charging its feather on weekends: zero feathers never
// become startable, and a start debits exactly one feather.
func TestWeekendEntryLostForestStillCharges(t *testing.T) {
	for _, tc := range weekendEntryCases {
		for _, tickets := range []uint32{0, 2} {
			t.Run(fmt.Sprintf("%s/tickets%d", tc.name, tickets), func(t *testing.T) {
				s, sessions := lostForestEntryParty(t)
				owner := sessions[0]
				setWeekendEntryClock(t, s, tc.instant)
				if err := s.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, tickets)); err != nil {
					t.Fatal(err)
				}
				state, err := s.sessionRoom(owner)
				if err != nil {
					t.Fatal(err)
				}
				wantStart := tickets > 0
				if got := s.roomReadyStartable(state, state.Snapshot()); got != wantStart {
					t.Fatalf("ready=%t want %t", got, wantStart)
				}
				request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
				prepared, err := s.prepareAdventureRoomMatchStart(owner, request)
				if (err == nil) != wantStart {
					t.Fatalf("real prepare: %v", err)
				}
				want := tickets
				if wantStart {
					if err != nil {
						t.Fatalf("paid weekend start failed: %v", err)
					}
					want--
				} else if err != errLostForestFeatherRequired {
					t.Fatalf("weekend zero-feather start error=%v", err)
				}
				item, _, loadErr := s.playerStore.InventoryItem(t.Context(), owner.UIN, lostForestFeatherItemID)
				if loadErr != nil || item.NumOfItem != want {
					t.Fatalf("feather count=%d want %d: %v", item.NumOfItem, want, loadErr)
				}
				if wantStart && (owner.CurrentGameID == 0 || state.Snapshot().Phase != roomstate.PhaseInMatch || len(prepared.followUp) == 0) {
					t.Fatal("no actual prepared match")
				}
			})
		}
	}
}

// Real Boss ready/start through the production adapters. Needs the verified
// client catalog; skipped when the tree has no client map data.
func TestWeekendEntryGoldenCityFreeAndOthersCharged(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	maps := []struct {
		id     uint32
		ticket uint16
		free   bool
	}{
		{217, game.GoldenArmorTicketItemID, true},
		{218, game.GeneralOrderItemID, true},
		{310, game.GeneralOrderItemID, false},
		{311, game.GoldenArmorTicketItemID, false},
		{211, 436, false},
		{701, 469, false},
		{905, 402, false},
	}
	for _, m := range maps {
		for _, tc := range weekendEntryCases {
			for _, tickets := range []uint32{0, 2} {
				t.Run(fmt.Sprintf("map%d/%s/tickets%d", m.id, tc.name, tickets), func(t *testing.T) {
					s, owner, state, request := bossLimitParty(t, catalog, m.id, 2, false)
					setWeekendEntryClock(t, s, tc.instant)
					owner.setUIN(owner.UIN)
					owner.setRoomID(owner.RoomID)
					s.liveSessions[nil] = owner
					for _, session := range s.liveSessions {
						session.Profile.Inventory = nil
						if tickets > 0 {
							session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(m.ticket, tickets)}
						}
						if err := s.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
							t.Fatal(err)
						}
					}
					waived := tc.free && m.free
					wantStart := waived || tickets > 0
					if got := s.roomReadyStartable(state, state.Snapshot()); got != wantStart {
						t.Fatalf("ready=%t want %t", got, wantStart)
					}
					prepared, err := s.prepareCompetitiveRoomMatchStart(owner, request)
					if (err == nil) != wantStart {
						t.Fatalf("real Boss prepare: %v", err)
					}
					if wantStart && (owner.CurrentGameID == 0 || state.Snapshot().Phase != roomstate.PhaseInMatch || len(prepared.followUp) == 0) {
						t.Fatal("no actual Boss match")
					}
					for _, session := range s.liveSessions {
						item, _, loadErr := s.playerStore.InventoryItem(t.Context(), session.UIN, m.ticket)
						want := tickets
						if wantStart && !waived {
							want--
						}
						if loadErr != nil || item.NumOfItem != want {
							t.Fatalf("player%d ticket=%d want %d: %v", session.UIN, item.NumOfItem, want, loadErr)
						}
					}
				})
			}
		}
	}
}
