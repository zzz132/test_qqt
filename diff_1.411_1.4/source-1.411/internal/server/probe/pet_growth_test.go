package probe

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func TestBossFinalLootScheduledPersistence(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cap, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer cap.Close()
	server := &Server{playerStore: store, logWriter: io.Discard, capture: cap, serverLifecycle: newServerLifecycle()}
	defer func() { close(server.done); server.wg.Wait() }()
	owner := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	if err = server.createSessionRoom(owner, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	if err = store.Save(ctx, owner.UIN, owner.Profile); err != nil {
		t.Fatal(err)
	}
	initial := owner.Profile.GameInfo.Point
	socket, peer := net.Pipe()
	defer socket.Close()
	defer peer.Close()
	server.registerLiveSession(owner, socket, "boss-final-test", "local", "local")
	owner.setUIN(owner.UIN)
	owner.CurrentGameID = 10
	room, _ := server.sessionRoom(owner)
	if _, err = room.StartMatch(10); err != nil {
		t.Fatal(err)
	}
	if err = server.replaceCompetitiveBattle(10, 11, owner.Profile.PlayerID, []match.CompetitiveParticipant{{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 1, TeamID: 1}}, match.CompetitiveRuleConfig{
		Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, ConclusionPolicy: match.CompetitiveConclusionClientRule,
		BossID: "sailor", BossEntityIDs: []uint16{30001}, BossSceneItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.Experience20): 1}}, BossDeathItems: map[uint16]map[uint32]uint32{30001: {uint32(sceneelement.Experience50): 6}},
	}); err != nil {
		t.Fatal(err)
	}
	battle, _ := server.competitiveBattle(10)
	setCompetitiveElapsedForTest(t, battle, 60_000)
	policy, ok := battle.ExperiencePolicy()
	if !ok || policy.InitialHumans != 1 {
		t.Fatalf("scheduled fixture needs one authenticated human: %+v, %t", policy, ok)
	}
	if ok, err := battle.RecordNativeSceneReward(owner.Profile.PlayerID, 100, uint32(sceneelement.Experience20), 1, 1); err != nil || !ok {
		t.Fatal("earlier HP pickup", err)
	}
	resolution, err := battle.RecordBossDeath(30001)
	if err != nil {
		t.Fatal(err)
	}
	commit := competitiveRoomSettlementCommit{Battle: battle, GameOver: competitiveGameOverData(90000, resolution)}
	// Empty template deliberately exercises the persistence path even if one
	// recipient cannot be notified. No manual completion call is permitted.
	server.scheduleCompetitiveBossVictory(tcpSequenceDelivery{session: owner, competitiveRoomSettlement: &commit})
	if ok, err := battle.RecordNativeSceneReward(owner.Profile.PlayerID, 200, uint32(sceneelement.Experience50), 2, 2); err != nil || !ok {
		t.Fatal("final HP pickup", err)
	}
	if ok, err := battle.RecordNativeSceneReward(owner.Profile.PlayerID, 200, uint32(sceneelement.Experience50), 2, 2); err != nil || ok {
		t.Fatal("duplicate pickup", err)
	}
	// Use the start-frozen day, not a second clock at settlement. Base 50
	// gets solo 80%, then low-balance x2; the 20+50 pickups stay face value.
	calendar := uint32(1)
	switch policy.At.In(workbookExperienceLocation).Weekday() {
	case time.Friday, time.Saturday, time.Sunday:
		calendar = 2
	}
	if commit.GameOver.Results[0].Point != 50 {
		t.Fatalf("native Boss outcome base=%d, want 50", commit.GameOver.Results[0].Point)
	}
	want := initial + 50*calendar*80/100*2 + 70
	deadline := time.Now().Add(competitiveBossVictoryConclusionDelay + 5*time.Second)
	for {
		profile, err := store.Load(ctx, owner.UIN)
		if err != nil {
			t.Fatal(err)
		}
		if profile.GameInfo.Point == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduled final loot = %d, want %d", profile.GameInfo.Point, want)
		}
		time.Sleep(25 * time.Millisecond)
	}
	// Synchronize with the room actor before asserting duplicate rejection.
	if err = server.completeCompetitiveRoomMatch(owner, "duplicate", commit); err == nil {
		t.Fatal("duplicate settlement accepted")
	}
}

func TestRoomPetGrowthWiringAndServerClock(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := &Server{playerStore: store, logWriter: io.Discard, petExperienceTable: []uint32{0, 180, 580, 1380, 2920, 5230, 8570, 16490, 29810, 51410}}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	if err = store.Save(ctx, 1, profile); err != nil {
		t.Fatal(err)
	}
	pet, err := players.GrantPet(ctx, 1, 25001, "pet")
	if err != nil {
		t.Fatal(err)
	}
	pet, err = players.SetPetActive(ctx, 1, pet.PetID, true)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.PetID = pet.PetID
	session := &connectionSession{UIN: 1, Profile: profile, CurrentGameID: 10}
	session.setUIN(1)
	server.startCarriedPetRound(session, 10)
	// The room entry populated a pet round. Age its start using the same
	// public API after cancel, without accepting any client elapsed field.
	players.CancelPetRound(1)
	if err = players.StartPetRound(ctx, 1, 10, time.Now().Add(-91*time.Second), server.petExperienceTable, 0); err != nil {
		t.Fatal(err)
	}
	prepared := []preparedCompetitiveRoomSettlement{{uin: 1, playerID: profile.PlayerID, settlement: competitiveSettlementCommit{Result: game.GameResultWin}, pointEffects: competitivePointEffects{FinalPoints: 50}, petRound: application.PetRoundSettlement{GameID: 10, ElapsedMS: 90000}}}
	if err = server.persistCompetitiveRoomSettlements(prepared); err != nil {
		t.Fatal(err)
	}
	pets, _ := store.ListPets(ctx, 1)
	if pets[0].PetExperience != 9 {
		t.Fatal("probe dropped pet round", pets[0])
	}
}
