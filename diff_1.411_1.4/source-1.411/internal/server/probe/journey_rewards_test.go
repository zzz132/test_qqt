package probe

import (
	"context"
	"database/sql"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type journeyNotificationGateRepository struct {
	*persistence.PlayerStore
	loaded chan struct{}
	once   sync.Once
}

func (repository *journeyNotificationGateRepository) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	profile, err := repository.PlayerStore.Load(ctx, uin)
	repository.once.Do(func() { close(repository.loaded) })
	return profile, err
}

func TestJourneyRewardNotificationKeepsAccountLockThroughEnqueue(t *testing.T) {
	server, primary, _ := sugarCacheFixture(t)
	cleanupTestTCPSenders(t, server)
	for connection := range server.liveSessions {
		primary.connection = connection
	}
	primary.notePacket(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 1, primary.UIN, nil))
	repository := &journeyNotificationGateRepository{PlayerStore: server.playerStore, loaded: make(chan struct{})}
	players, err := application.NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	notified := make(chan struct{})
	// Stop only the nonblocking enqueue path. The fresh account read is allowed
	// to finish, so this exposes a read-unlock-enqueue window deterministically.
	server.liveMu.Lock()
	go func() {
		primary.mu.Lock()
		server.writeAdventureRewardNotifications(primary, &persistence.AdventureReward{UIN: primary.UIN, GameID: 88, Final: true}, 1, 88)
		primary.mu.Unlock()
		close(notified)
	}()
	<-repository.loaded
	purchaseStarted := make(chan struct{})
	purchased := make(chan error, 1)
	go func() {
		close(purchaseStarted)
		_, updateErr := players.UpdateProfile(t.Context(), primary.UIN, func(p *game.PlayerProfile) error { p.GameInfo.Money -= 70; return nil })
		purchased <- updateErr
	}()
	<-purchaseStarted
	escaped := false
	select {
	case err = <-purchased:
		escaped = true
	case <-time.After(20 * time.Millisecond):
	}
	server.liveMu.Unlock()
	<-notified
	if !escaped {
		err = <-purchased
	}
	if err != nil {
		t.Fatal(err)
	}
	if escaped {
		t.Fatal("newer purchase committed before the older reward balance was enqueued")
	}
}

func TestJourneyDeferredWinnerReconnectMoneyFollowsDurableWallet(t *testing.T) {
	server, sessions, _, _ := adventurePenaltyParty(t, 2)
	for _, session := range sessions {
		session.Profile.GameInfo.Money = 10
		if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	departed := sessions[0]
	if _, _, err = players.ClaimAdventureCoin(t.Context(), departed.UIN, strings.Repeat("a", 64), strings.Repeat("b", 32), moneyreward.Default().Adventure(12), time.Now()); err != nil {
		t.Fatal(err)
	}
	departure := application.AdventureSettlementRequest{UIN: departed.UIN, Settlement: application.AdventureSettlement{
		Result: game.GameResultWin, AdventurePoints: 100,
		Reward: &persistence.AdventureReward{UIN: departed.UIN, GameID: 88, Ready: true},
	}}
	if _, err = players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{departure}); err != nil {
		t.Fatal(err)
	}
	// Another room login consumes money before the old journey finishes. The
	// old connection's ten coins must never overwrite this committed purchase.
	current, err := players.UpdateProfile(t.Context(), departed.UIN, func(p *game.PlayerProfile) error {
		p.GameInfo.Money -= 5
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reconnected := &connectionSession{UIN: departed.UIN, Profile: current, RoomID: 66, CurrentGameID: 987,
		CurrentStageGameID: 988, CurrentMapID: 1602, SelectedRoleID: 9, SelectedTeamID: 3}
	reconnected.Profile.PlayerID = 123
	reconnected.liveUIN.Store(departed.UIN)
	pending := clonePlayerProfile(reconnected.Profile)
	pending.Nickname = "reconnected pending shop"
	pending.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(98, 7)}
	reconnected.pendingProfile.Store(&pending)
	for connection, candidate := range server.liveSessions {
		if candidate == departed {
			delete(server.liveSessions, connection)
		}
	}
	server.liveSessions[nil] = reconnected
	final := application.AdventureSettlementRequest{UIN: sessions[1].UIN, Settlement: application.AdventureSettlement{
		Result: game.GameResultLoss, AdventurePoints: 100,
		Reward: &persistence.AdventureReward{UIN: sessions[1].UIN, GameID: 88, Final: true, WholeElapsedMS: 80 * 60 * 1000, ShortestStageMS: 12_000},
	}}
	results, err := players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{final})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := server.playerStore.Load(t.Context(), departed.UIN)
	if err != nil || stored.GameInfo.Money != 105 || stored.GameInfo.ExtPoint != 100200 {
		t.Fatalf("durable deferred winner=%+v error=%v", stored.GameInfo, err)
	}
	for round, want := range []uint32{105, 35} {
		if round == 1 {
			if _, err = players.UpdateProfile(context.Background(), departed.UIN, func(p *game.PlayerProfile) error {
				p.GameInfo.Money -= 70
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		server.syncAdventureRewardResults(results, map[uint32]bool{sessions[1].UIN: true})
		server.wg.Wait()
		if reconnected.Profile.GameInfo.Money != want || reconnected.Profile.GameInfo.ExtPoint != 100200 {
			t.Fatalf("late reward round%d connection money=%d XP=%d want money=%d XP=100200", round, reconnected.Profile.GameInfo.Money, reconnected.Profile.GameInfo.ExtPoint, want)
		}
		queued := reconnected.pendingProfile.Load()
		if queued == nil || queued.GameInfo.Money != want || queued.Nickname != pending.Nickname || len(queued.Inventory) != 1 || queued.Inventory[0].ItemID != 98 || queued.Inventory[0].NumOfItem != 7 {
			t.Fatalf("pending shop snapshot lost currency or unrelated changes: %+v", queued)
		}
		if reconnected.RoomID != 66 || reconnected.CurrentGameID != 987 || reconnected.CurrentStageGameID != 988 || reconnected.CurrentMapID != 1602 || reconnected.Profile.PlayerID != 123 || reconnected.SelectedRoleID != 9 || reconnected.SelectedTeamID != 3 {
			t.Fatal("old reward changed the reconnected player's current match")
		}
	}
	if _, err = players.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{final}); err != nil {
		t.Fatal(err)
	}
	stored, err = server.playerStore.Load(t.Context(), departed.UIN)
	if err != nil || stored.GameInfo.Money != 35 {
		t.Fatalf("replay overwrote spending or repeated bonus: %d %v", stored.GameInfo.Money, err)
	}
}

func TestJourneyRegistrationExcludesOtherRoomsWithReusedPlayerIDs(t *testing.T) {
	server, _, battle, path := adventurePenaltyParty(t, 2)
	other := &connectionSession{UIN: 1999999, Profile: game.DefaultPlayerProfile(), remoteAddress: "203.0.113.9:50000"}
	other.Profile.PlayerID = 1 // Player IDs are scoped to each room.
	other.liveUIN.Store(other.UIN)
	other.livePlayerID.Store(1)
	server.liveSessions[nil] = other
	if err := server.registerAdventureParticipants(88, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRowContext(t.Context(), `SELECT count(*) FROM adventure_reward_ledger WHERE game_id=88`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("another room contaminated journey reward ledger: %d rows", count)
	}
}

func journeyDailyFixture(t *testing.T) (*Server, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "daily.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 1
	profile.Identity, profile.GameInfo.Money, profile.GameInfo.PetID = 0, 0, 0
	profile.Inventory = nil
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	service, err := application.NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, playerService: service, logWriter: io.Discard, competitiveBattles: make(map[uint32]*match.CompetitiveBattle)}
	actor := &connectionSession{UIN: 1, Profile: profile, RoomID: 1, CurrentGameID: 99, CurrentStageGameID: 99}
	players := []match.CompetitiveParticipant{{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 2}, {UIN: 3, PlayerID: 3, RoleID: 1, TeamID: 2}}
	battle, err := match.NewCompetitiveBattle(99, 101, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	battle.PinExperiencePolicy(time.Now(), func(at time.Time, _ uint32, participants []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
		return match.CompetitiveExperiencePolicySnapshot{At: at, InitialHumans: workbookInitialHumans(participants), Featured: true, ModeID: 1, FeaturedModeID: 1, GlobalNumerator: 400, DailyLimit: 400000}
	})
	server.competitiveBattles[99] = battle
	return server, actor, battle
}

func TestJourneyDailyWinMoneyUsesFrozenHumansAndAtomicJournal(t *testing.T) {
	server, actor, battle := journeyDailyFixture(t)
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.settlement.MoneyReward != 350 {
		t.Fatalf("want ordinary50 plus daily3x100, got%d", item.settlement.MoneyReward)
	}
	batch := []preparedCompetitiveRoomSettlement{item}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Money != 350 {
		t.Fatalf("credited%d", batch[0].profile.GameInfo.Money)
	}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Money != 350 || batch[0].moneyReceipt != nil {
		t.Fatal("retry paid daily win again")
	}
	actor.CurrentGameID = 100 // future room round cannot reuse a prior policy
	if got := server.dailyVictoryMoney(actor, settlement, 60000); got != 0 {
		t.Fatalf("future game inherited%d", got)
	}
}

func TestJourneyDailyBonusSharesCapAndReplayKeepsLaterWallet(t *testing.T) {
	server, actor, battle := journeyDailyFixture(t)
	if _, err := server.playerStore.ReserveDailyMoney(t.Context(), actor.UIN, time.Now().In(workbookExperienceLocation).Format("2006-01-02"), 50000, 50000); err != nil {
		t.Fatal(err)
	}
	settlement := competitiveSettlementCommit{Result: game.GameResultWin, Points: 50}
	server.applyCompetitiveEconomyRules(&settlement, battle)
	item, err := server.prepareCompetitiveRoomSettlement(actor, settlement, 0)
	if err != nil {
		t.Fatal(err)
	}
	if item.settlement.MoneyReward != 350 {
		t.Fatalf("expected uncapped projection350, got%d", item.settlement.MoneyReward)
	}
	batch := []preparedCompetitiveRoomSettlement{item}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Money != 0 || batch[0].moneyReceipt == nil || batch[0].moneyReceipt.Awarded != 0 {
		t.Fatal("daily-mode reward bypassed competitive cap")
	}
	if _, err = server.playerService.UpdateProfile(t.Context(), actor.UIN, func(p *game.PlayerProfile) error { p.GameInfo.Money = 123; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = server.persistCompetitiveRoomSettlements(batch); err != nil {
		t.Fatal(err)
	}
	if batch[0].profile.GameInfo.Money != 123 || batch[0].moneyReceipt != nil {
		t.Fatal("replay changed later wallet")
	}
}

func TestJourneyDailyWinRejectsLossSpectatorUnknownAndContest(t *testing.T) {
	server, actor, _ := journeyDailyFixture(t)
	win := competitiveSettlementCommit{Result: game.GameResultWin}
	if got := server.dailyVictoryMoney(actor, win, 60000); got != 300 {
		t.Fatalf("daily win%d", got)
	}
	for _, result := range []game.GameResultCode{game.GameResultLoss, game.GameResultDraw} {
		if got := server.dailyVictoryMoney(actor, competitiveSettlementCommit{Result: result}, 60000); got != 0 {
			t.Fatalf("outcome%d earned%d", result, got)
		}
	}
	if got := server.dailyVictoryMoney(actor, win, 0); got != 0 {
		t.Fatal("unknown clock earned money")
	}
	actor.Profile.PlayerID = 4
	if got := server.dailyVictoryMoney(actor, win, 60000); got != 0 {
		t.Fatal("spectator earned money")
	}
	actor.Profile.PlayerID = 1
	actor.UIN = 9
	if got := server.dailyVictoryMoney(actor, win, 60000); got != 0 {
		t.Fatal("reused player ID earned money")
	}
	actor.UIN = 1
	server.contestRooms = map[uint16]*contestPlan{1: {UIN: 1}}
	if got := server.dailyVictoryMoney(actor, win, 60000); got != 0 {
		t.Fatal("contest earned ordinary daily money")
	}
}

func TestJourneyDailyWinHonorsEffectiveRoundBoundary(t *testing.T) {
	server, actor, original := journeyDailyFixture(t)
	battle, err := match.NewCompetitiveBattle(100, 101, 1, original.Participants())
	if err != nil {
		t.Fatal(err)
	}
	battle.PinExperiencePolicy(time.Now(), func(at time.Time, _ uint32, participants []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
		return match.CompetitiveExperiencePolicySnapshot{At: at, InitialHumans: workbookInitialHumans(participants), Featured: true, MinimumRoundSeconds: 30}
	})
	server.competitiveBattles[100], actor.CurrentGameID = battle, 100
	for _, tc := range []struct{ elapsed, want uint32 }{{0, 0}, {1, 0}, {29999, 0}, {30000, 0}, {30001, 300}} {
		if got := server.dailyVictoryMoney(actor, competitiveSettlementCommit{Result: game.GameResultWin}, tc.elapsed); got != tc.want {
			t.Fatalf("%dms got%d want%d", tc.elapsed, got, tc.want)
		}
	}
}

func TestJourneyMentorBonusUsesFrozenLowLevelsWithoutPopulationBonus(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 2)
	server.config.EnableGameplayCompatibilityMode = true // This calculation fixture has no real elapsed round.
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, CodexAt: workbookTestTime(8), Results: []game.GameResultData{{PlayerID: 1, Result: game.GameResultWin, Fields: (game.AdventureResultStatistics{KillScore: 1000}).GameResultFields()}}}
	// Two actual adventure levels are below33: mentoring +20%. The former
	// population-only bonus is gone; missing damage does not create a leader.
	server.applyAdventurePetCourageBonus(&data, sessions, battle)
	if got := data.Results[0].TotalFieldScore(); got != 1200 {
		t.Fatalf("party reward%d want1200", got)
	}
	sessions[0].UIN = 999
	data.Results[0].Fields = (game.AdventureResultStatistics{KillScore: 1000}).GameResultFields()
	server.applyAdventurePetCourageBonus(&data, sessions, battle)
	if got := data.Results[0].TotalFieldScore(); got != 1000 {
		t.Fatalf("reused participant received party bonus%d", got)
	}
}
