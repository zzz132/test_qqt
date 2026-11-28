package probe

import (
	"database/sql"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/itemuse"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// adventureItemUseParty builds the full authoritative room fixture: durable
// accounts, a started adventure room with a reserved+activated settlement gate,
// the captured battle and live session projections. Every member starts with a
// stack of adventure props (including both revive families) so the tests drive
// the real REQUEST_PREPARED_USE_PROP consumption path.
func adventureItemUseParty(t *testing.T, count int) (*Server, []*connectionSession, *match.AdventureBattle, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "item-use.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	t.Cleanup(func() { server.wg.Wait() })
	sessions := make([]*connectionSession, 0, count)
	for i := 1; i <= count; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i)
		profile.GameInfo.Point = 100_000
		profile.GameInfo.ExtPoint = 100_000
		profile.Inventory = []game.ItemInfo{
			itemUseFixtureItem(game.LargeStaminaPotionItemID, 64),
			itemUseFixtureItem(uint16(itemuse.MedicalKitItemID), 8),
			itemUseFixtureItem(uint16(itemuse.LargeSelfReviveCardID), 8),
		}
		session := &connectionSession{UIN: uint32(1_000_000 + i), Profile: profile, remoteAddress: "203.0.113.9:60000"}
		session.setUIN(session.UIN)
		if err = store.Save(t.Context(), session.UIN, profile); err != nil {
			t.Fatal(err)
		}
		left, right := net.Pipe()
		t.Cleanup(func() { left.Close(); right.Close() })
		server.liveSessions[left] = session
		if i == 1 {
			if err = server.createSessionRoom(session, 1, byte(roomstate.GameTypeAdventure)); err != nil {
				t.Fatal(err)
			}
		} else {
			if err = server.worldState().EnterLobby(session.UIN, profile); err != nil {
				t.Fatal(err)
			}
			if _, err = server.worldState().JoinRoom(session.UIN, profile, sessions[0].RoomID, 1, 1); err != nil {
				t.Fatal(err)
			}
			session.setRoomID(sessions[0].RoomID)
			session.worldUIN = session.UIN
			if _, err = server.worldState().SetReady(session.UIN, true); err != nil {
				t.Fatal(err)
			}
		}
		sessions = append(sessions, session)
	}
	if _, err = server.worldState().StartMatchWithID(sessions[0].UIN, 88); err != nil {
		t.Fatal(err)
	}
	// The room-wide settlement gate is the real production admission; without
	// it a fixture would pass by bypassing the authoritative settlement path.
	if err = server.ensureRoomSettlementGate(88); err != nil {
		t.Fatal(err)
	}
	participants, err := server.localAdventureParticipants(sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = server.replaceAdventureBattleWithStage(88, 1649, 1, 1, 1, participants); err != nil {
		t.Fatal(err)
	}
	server.projectRoomMatch(sessions[0].RoomID, 88, 1649)
	battle, err := server.adventureBattle(88)
	if err != nil {
		t.Fatal(err)
	}
	return server, sessions, battle, path
}

func itemUseFixtureItem(itemID uint16, quantity uint32) game.ItemInfo {
	item := game.NewPermanentItemInfo(itemID, quantity)
	item.ItemStatus = game.ItemStatusActive
	return item
}

// usePrepared drives the real prepared-prop consumption entry point, exactly
// like REQUEST_PREPARED_USE_PROP after the relay checks.
func usePrepared(server *Server, sender *connectionSession, playerID uint16, itemID uint32) error {
	_, _, err := server.consumeSessionPreparedItem(sender, game.PreparedUsePropEvent{PlayerID: playerID, ItemID: itemID})
	return err
}

func storedItemQuantity(t *testing.T, store *persistence.PlayerStore, uin uint32, itemID uint16) uint32 {
	t.Helper()
	profile, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range profile.Inventory {
		if item.ItemID == itemID {
			return item.NumOfItem
		}
	}
	return 0
}

// Only a succeeded durable decrement increments the party total: rejections,
// a foreign actor, map pickups, equipment and revive state transitions do not.
func TestAdventurePreparedUseCountsOnlySuccessfulDecrements(t *testing.T) {
	server, sessions, battle, _ := adventureItemUseParty(t, 2)
	owner, peer := sessions[0], sessions[1]
	if battle.ItemUseCount() != 0 {
		t.Fatalf("new journey started with %d consumptions", battle.ItemUseCount())
	}
	// Direct use by the owner: ordinary stamina potion.
	if err := usePrepared(server, owner, owner.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
		t.Fatal(err)
	}
	// The arbitrator relays the peer's revive prop; the peer's inventory pays.
	if err := usePrepared(server, owner, peer.Profile.PlayerID, itemuse.MedicalKitItemID); err != nil {
		t.Fatal(err)
	}
	// Self-revive card used by its own owner.
	if err := usePrepared(server, peer, peer.Profile.PlayerID, itemuse.LargeSelfReviveCardID); err != nil {
		t.Fatal(err)
	}
	if got := battle.ItemUseCount(); got != 3 {
		t.Fatalf("party total = %d, want the three real decrements", got)
	}

	// Rejections and non-consumption events never move the counter.
	failures := []struct {
		name     string
		sender   *connectionSession
		playerID uint16
		itemID   uint32
	}{
		{"item_not_owned", owner, owner.Profile.PlayerID, itemuse.FirstAidKitItemID},
		{"not_registered_for_adventure", owner, owner.Profile.PlayerID, 20003},
		{"unknown_item", owner, owner.Profile.PlayerID, 99999},
		{"actor_not_a_participant", owner, 9, game.LargeStaminaPotionItemID},
	}
	for _, failure := range failures {
		if err := usePrepared(server, failure.sender, failure.playerID, failure.itemID); err == nil {
			t.Fatalf("%s was accepted", failure.name)
		}
		if got := battle.ItemUseCount(); got != 3 {
			t.Fatalf("%s changed the party total to %d", failure.name, got)
		}
	}
	if _, err := battle.RecordPlayerItemPickup(match.AdventureItemPickup{
		PlayerID: 1, ClientTime: 10, ItemID: 30044, PosX: 1, PosY: 2,
	}, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordPlayerRelive(1); err != nil {
		t.Fatal(err)
	}
	if got := battle.ItemUseCount(); got != 3 {
		t.Fatalf("pickup/revive state changed the party total to %d", got)
	}
	// Durable inventories prove each counted unit was really deducted.
	if got := storedItemQuantity(t, server.playerStore, owner.UIN, game.LargeStaminaPotionItemID); got != 63 {
		t.Fatalf("owner stamina potions = %d, want 63", got)
	}
	if got := storedItemQuantity(t, server.playerStore, peer.UIN, uint16(itemuse.MedicalKitItemID)); got != 7 {
		t.Fatalf("peer medical kits = %d, want 7", got)
	}
	if got := storedItemQuantity(t, server.playerStore, peer.UIN, uint16(itemuse.LargeSelfReviveCardID)); got != 7 {
		t.Fatalf("peer self-revive cards = %d, want 7", got)
	}
	// The two revive families resolve as revive effects, so this fixture proves
	// the rule counts revive props rather than only generic consumables.
	for _, itemID := range []uint32{itemuse.MedicalKitItemID, itemuse.LargeSelfReviveCardID} {
		plan, err := server.resolveMatchItemUse(owner, itemuse.PathPreparedProp, itemID)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Effect != itemuse.EffectReviveTeammate && plan.Effect != itemuse.EffectReviveSelf {
			t.Fatalf("item %d resolved effect %q, want a revive effect", itemID, plan.Effect)
		}
	}
}

// A client that is not part of the captured battle cannot contribute, in either
// the strict or the compatibility session mode.
func TestAdventurePreparedUseObserverNeverContributes(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		server, sessions, battle, _ := adventureItemUseParty(t, 2)
		server.config.EnableGameplayCompatibilityMode = compatibility
		observerProfile := game.DefaultPlayerProfile()
		observerProfile.PlayerID = 7
		observerProfile.Inventory = []game.ItemInfo{itemUseFixtureItem(game.LargeStaminaPotionItemID, 3)}
		observer := &connectionSession{UIN: 1_000_007, Profile: observerProfile, remoteAddress: "198.51.100.7:50000"}
		observer.setUIN(observer.UIN)
		observer.setRoomID(sessions[0].RoomID)
		observer.CurrentGameID = sessions[0].CurrentGameID
		observer.CurrentMapID = sessions[0].CurrentMapID
		if err := server.playerStore.Save(t.Context(), observer.UIN, observerProfile); err != nil {
			t.Fatal(err)
		}
		before := battle.ItemUseCount()
		if err := usePrepared(server, observer, observerProfile.PlayerID, game.LargeStaminaPotionItemID); err == nil {
			t.Fatalf("compatibility=%t let a non-participant use a prepared prop", compatibility)
		}
		if got := battle.ItemUseCount(); got != before {
			t.Fatalf("compatibility=%t observer changed the party total to %d", compatibility, got)
		}
		if got := storedItemQuantity(t, server.playerStore, observer.UIN, game.LargeStaminaPotionItemID); got != 3 {
			t.Fatalf("compatibility=%t observer inventory was deducted to %d", compatibility, got)
		}
	}
}

// End to end: real consumptions across 1..4 members, then the ordinary room
// settlement. Every member row carries the same snapshot and the durable credit
// equals the display, with retries never scaling twice.
func TestAdventureItemUseRoomSettlementAcrossPartySizes(t *testing.T) {
	for _, tc := range []struct {
		party int
		uses  uint32
	}{
		{1, 0}, {1, 1}, {1, 2}, {1, 7}, {1, 8}, {1, 9}, {1, 40},
		{2, 2}, {2, 8}, {3, 2}, {3, 8}, {4, 2}, {4, 8},
	} {
		t.Run(fmt.Sprintf("party%d_uses%d", tc.party, tc.uses), func(t *testing.T) {
			server, sessions, battle, path := adventureItemUseParty(t, tc.party)
			// Spread the real consumptions across the party; the party total is
			// shared, so which member paid does not matter.
			for used := uint32(0); used < tc.uses; used++ {
				actor := sessions[int(used)%len(sessions)]
				if err := usePrepared(server, actor, actor.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
					t.Fatalf("consumption %d: %v", used+1, err)
				}
			}
			if got := battle.ItemUseCount(); got != tc.uses {
				t.Fatalf("party total = %d, want %d", got, tc.uses)
			}
			percent := adventurereward.ItemUseExperiencePercent(tc.uses)
			data := game.GameOverData{GameMode: game.SettlementGameModeAdventure}
			for _, actor := range sessions {
				data.Results = append(data.Results, game.GameResultData{PlayerID: actor.Profile.PlayerID,
					Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields()})
			}
			server.applyAdventurePetCourageBonus(&data, sessions, battle)
			// The result-table display shares the settlement's frozen clock and
			// item snapshot, so it must show exactly the credited amount.
			display := adventureRewardDisplayWithPolicy(data, adventureDisplayAward{
				multiplier: 1, elapsedMS: 90_000, shortestStageMS: 11_000, penaltiesEnabled: true,
				itemUse: adventureItemUseSnapshotFor(battle),
			})
			prepared := make([]preparedAdventureRoomSettlement, 0, len(sessions))
			want := make(map[uint32]uint32, len(sessions))
			for index, actor := range sessions {
				settlement, err := adventureSettlementForPlayer(data, actor.Profile.PlayerID)
				if err != nil {
					t.Fatal(err)
				}
				item, err := server.prepareAdventureRoomSettlement(actor, settlement)
				if err != nil {
					t.Fatal(err)
				}
				// Freeze the normal (100%) adventure time tier so the item rule is
				// the only remaining variable.
				item.settlement.Reward.WholeElapsedMS, item.settlement.Reward.ShortestStageMS = 90_000, 11_000
				ordinary := application.AdventureProgressionReward(actor.Profile.GameInfo.ExtPoint,
					adventurereward.AwardWithTime(item.settlement.AdventurePoints, 1, 100))
				want[actor.UIN] = adventurereward.ItemUseExperienceAward(ordinary, percent)
				if got := display.Results[index].TotalFieldScore(); got != want[actor.UIN] {
					t.Fatalf("player %d display=%d, want %d", actor.Profile.PlayerID, got, want[actor.UIN])
				}
				prepared = append(prepared, item)
			}
			for attempt := 0; attempt < 2; attempt++ {
				if err := server.persistAdventureRoomSettlements(prepared); err != nil {
					t.Fatal(err)
				}
				for _, actor := range sessions {
					profile, err := server.playerStore.Load(t.Context(), actor.UIN)
					if err != nil {
						t.Fatal(err)
					}
					if got := profile.GameInfo.ExtPoint - 100_000; got != int64(want[actor.UIN]) {
						t.Fatalf("attempt %d player %d credit=%d, want %d", attempt, actor.Profile.PlayerID, got, want[actor.UIN])
					}
					if profile.GameInfo.Point != 100_000 {
						t.Fatalf("adventure item rule changed competitive points: %+v", profile.GameInfo)
					}
				}
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, actor := range sessions {
				var version, count, ledgerPercent, awarded uint32
				if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent,awarded_experience FROM adventure_reward_ledger WHERE game_id=88 AND uin=?`, actor.UIN).
					Scan(&version, &count, &ledgerPercent, &awarded); err != nil {
					t.Fatal(err)
				}
				if version != adventurereward.ItemUseRuleVersion || count != tc.uses || ledgerPercent != percent || awarded != want[actor.UIN] {
					t.Fatalf("player %d ledger v%d uses=%d percent=%d awarded=%d, want the shared %d-use snapshot at %d%%",
						actor.Profile.PlayerID, version, count, ledgerPercent, awarded, tc.uses, percent)
				}
			}
		})
	}
}

// A player who left before the last props were used is settled with the party's
// final total, not with the count observed at departure.
func TestAdventureItemUseFinalTotalCoversDepartedTeammate(t *testing.T) {
	server, sessions, battle, path := adventureItemUseParty(t, 2)
	owner, peer := sessions[0], sessions[1]
	// One consumption before the teammate leaves, then the escrow row is written
	// as a departure (not a settlement).
	if err := usePrepared(server, owner, owner.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
		t.Fatal(err)
	}
	peer.mu.Lock()
	err := server.commitAdventureSettlement(peer, adventureSettlementCommit{
		Result: game.GameResultLoss, AdventurePoints: 70, Deferred: true,
	}, "departure")
	peer.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	early, err := server.playerStore.Load(t.Context(), peer.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if early.GameInfo.ExtPoint != 100_000 {
		t.Fatalf("departure escrow credited courage early: %+v", early.GameInfo)
	}
	// Seven more consumptions after the teammate left: the party total is 8.
	for used := 0; used < 7; used++ {
		if err := usePrepared(server, owner, owner.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
			t.Fatal(err)
		}
	}
	if got := battle.ItemUseCount(); got != 8 {
		t.Fatalf("party total = %d, want 8", got)
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: owner.Profile.PlayerID, Result: game.GameResultWin,
		Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
	}}}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{owner}, battle)
	settlement, err := adventureSettlementForPlayer(data, owner.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(owner, settlement)
	if err != nil {
		t.Fatal(err)
	}
	prepared.settlement.Reward.WholeElapsedMS, prepared.settlement.Reward.ShortestStageMS = 90_000, 11_000
	if err = server.persistAdventureRoomSettlements([]preparedAdventureRoomSettlement{prepared}); err != nil {
		t.Fatal(err)
	}
	// The winner row and the expanded departed row must both use the final 90%.
	want := map[uint32]int64{owner.UIN: 180, peer.UIN: 126}
	for _, actor := range sessions {
		profile, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		if got := profile.GameInfo.ExtPoint - 100_000; got != want[actor.UIN] {
			t.Fatalf("account %d credit=%d, want %d", actor.UIN, got, want[actor.UIN])
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, actor := range sessions {
		var version, count, percent uint32
		var finalized int
		if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent,finalized FROM adventure_reward_ledger WHERE game_id=88 AND uin=?`, actor.UIN).
			Scan(&version, &count, &percent, &finalized); err != nil {
			t.Fatal(err)
		}
		if version != adventurereward.ItemUseRuleVersion || count != 8 || percent != 90 || finalized != 1 {
			t.Fatalf("account %d ledger v%d uses=%d percent=%d finalized=%d, want final 8/90", actor.UIN, version, count, percent, finalized)
		}
	}
	// Room disposal finalizes the captured escrow again; nothing may be repaid.
	if err = server.finalizeDeferredAdventureRewards(88, battle); err != nil {
		t.Fatal(err)
	}
	for _, actor := range sessions {
		profile, loadErr := server.playerStore.Load(t.Context(), actor.UIN)
		if loadErr != nil || profile.GameInfo.ExtPoint-100_000 != want[actor.UIN] {
			t.Fatalf("escrow retry repaid account %d: %+v %v", actor.UIN, profile.GameInfo, loadErr)
		}
	}
}

// The prepared-use command has no transport-level duplicate suppression: the
// relay accepts every well-formed request and the account is really charged.
// The rule therefore follows the actual decrements (each unit paid counts once)
// while every rejected or failed request counts nothing.
func TestAdventurePreparedUseRepeatedRequestChargesEachUnit(t *testing.T) {
	server, sessions, battle, _ := adventureItemUseParty(t, 1)
	owner := sessions[0]
	for repeat := 0; repeat < 2; repeat++ {
		if err := usePrepared(server, owner, owner.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
			t.Fatalf("repeat %d: %v", repeat+1, err)
		}
	}
	if got := battle.ItemUseCount(); got != 2 {
		t.Fatalf("party total = %d, want one unit per real decrement", got)
	}
	if got := storedItemQuantity(t, server.playerStore, owner.UIN, game.LargeStaminaPotionItemID); got != 62 {
		t.Fatalf("durable quantity = %d, want 62 (two real decrements)", got)
	}
	if got := adventurereward.ItemUseExperiencePercent(battle.ItemUseCount()); got != 120 {
		t.Fatalf("percent after two paid units = %d, want 120", got)
	}
}

// The final settlement notice reports the ledger's own awarded value and the
// committed balance, so the three records cannot drift apart.
func TestAdventureItemUseSettlementNoticeMatchesLedger(t *testing.T) {
	server, sessions, battle, _ := adventureItemUseParty(t, 1)
	owner := sessions[0]
	for used := 0; used < 8; used++ {
		if err := usePrepared(server, owner, owner.Profile.PlayerID, game.LargeStaminaPotionItemID); err != nil {
			t.Fatal(err)
		}
	}
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{{
		PlayerID: owner.Profile.PlayerID, Result: game.GameResultWin,
		Fields: (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
	}}}
	server.applyAdventurePetCourageBonus(&data, []*connectionSession{owner}, battle)
	settlement, err := adventureSettlementForPlayer(data, owner.Profile.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := server.prepareAdventureRoomSettlement(owner, settlement)
	if err != nil {
		t.Fatal(err)
	}
	prepared.settlement.Reward.WholeElapsedMS, prepared.settlement.Reward.ShortestStageMS = 90_000, 11_000
	members := []preparedAdventureRoomSettlement{prepared}
	if err = server.persistAdventureRoomSettlements(members); err != nil {
		t.Fatal(err)
	}
	reward := members[0].settlement.Reward
	profile, err := server.playerStore.Load(t.Context(), owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	if reward == nil || !reward.Final || reward.AwardedExperience != 180 || profile.GameInfo.ExtPoint-100_000 != 180 {
		t.Fatalf("reward/profile = %+v/%d, want 180 at the 90%% snapshot", reward, profile.GameInfo.ExtPoint-100_000)
	}
	if reward.ItemUseCount != 8 || reward.ItemUsePercent != 90 {
		t.Fatalf("ledger snapshot = %d/%d, want 8/90", reward.ItemUseCount, reward.ItemUsePercent)
	}
	message := adventureRewardMessage(*reward, profile.GameInfo)
	if !strings.Contains(message, "180") || !strings.Contains(message, fmt.Sprint(profile.GameInfo.ExtPoint)) {
		t.Fatalf("settlement notice does not match the ledger: %q", message)
	}
}
