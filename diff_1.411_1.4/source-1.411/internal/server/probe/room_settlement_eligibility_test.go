package probe

import (
	"testing"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

// resetProbeSettlementGate simulates the fresh per-game decision a production
// StartMatch allocates. Fixtures that reuse one literal game ID across rounds
// must drop the previous round's record first; a late callback holding it sees a
// terminal decision instead of an open game.
func resetProbeSettlementGate(server *Server, gameID uint32) {
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	if gate := server.settlementGates[gameID]; gate != nil {
		gate.mu.Lock()
		gate.state = roomstate.MatchSettlementAbandoned
		gate.owner = ""
		gate.reason = "probe_round_reused_id"
		gate.mu.Unlock()
	}
	delete(server.settlementGates, gameID)
}

// attachStartedCompetitiveMatch gives a fixture the real lifecycle a reward
// write requires: an authoritative room, a started match, its battle, and the
// settlement gate created by that start.
func attachStartedCompetitiveMatch(t *testing.T, server *Server, session *connectionSession, gameID uint32) {
	t.Helper()
	world := server.worldState()
	if err := world.EnterLobby(session.UIN, session.Profile); err != nil {
		t.Fatal(err)
	}
	snapshot, err := world.CreateRoom(session.UIN, session.Profile, roomstate.MatchSettings{
		Map: roomstate.FixedMapSelection(11), GameType: roomstate.GameTypeCompetitiveNoItem,
	}, roomstate.Properties{})
	if err != nil {
		t.Fatal(err)
	}
	session.RoomID = snapshot.RoomID
	session.CurrentGameID, session.CurrentStageGameID = gameID, gameID
	battle, err := match.NewCompetitiveBattleWithRuleConfig(gameID, 11, 1, []match.CompetitiveParticipant{
		{UIN: session.UIN, PlayerID: session.Profile.PlayerID, RoleID: 1, TeamID: 1},
		{PlayerID: 2, RoleID: 2, TeamID: 2},
	}, match.CompetitiveRuleConfig{})
	if err != nil {
		t.Fatal(err)
	}
	server.battleMu.Lock()
	if server.competitiveBattles == nil {
		server.competitiveBattles = make(map[uint32]*match.CompetitiveBattle)
	}
	server.competitiveBattles[gameID] = battle
	server.battleMu.Unlock()
	if _, err := world.StartMatchWithIDOptions(session.UIN, gameID, roomstate.StartValidationOptions{AllowSinglePlayerCompetitive: true}); err != nil {
		t.Fatal(err)
	}
	if err := server.ensureRoomSettlementGate(gameID); err != nil {
		t.Fatal(err)
	}
}

// TestAbandonedGameRejectsFrozenDepartureAfterRoomDeletion is the R01/R08
// negative case: the game is abandoned, the room is deleted and the gate entry
// is reclaimed, yet the captured departure callback must still be refused
// instead of writing a reward through the surviving room record.
func TestAbandonedGameRejectsFrozenDepartureAfterRoomDeletion(t *testing.T) {
	server, sessions, battle, _, _, _ := retryCompetitiveFixture(t)
	owner := sessions[0]
	roomID, gameID := owner.RoomID, uint32(77)
	if err := server.ensureRoomSettlementGate(gameID); err != nil {
		t.Fatal(err)
	}
	ownerState, _ := server.worldState().Room(roomID)
	before := owner.Profile
	frozen := server.freezeCompetitiveDeparture(owner, battle, owner.connectionID)
	settlement := competitiveSettlementCommit{Result: game.GameResultLoss, MoneyReward: 120}

	lease, err := server.beginRoomSettlementWrite(gameID, server.newRoomSettlementOwner(roomID, gameID), ownerState)
	if err != nil {
		t.Fatal(err)
	}
	lease.Abandon(ownerState, "settlement_write_not_committed")
	server.worldState().DissolveRoom(roomID)
	server.settlementMu.Lock()
	delete(server.settlementGates, gameID)
	server.settlementMu.Unlock()

	if err := server.commitCompetitiveSettlement(frozen, settlement, owner.connectionID); err == nil {
		t.Fatal("abandoned game authorized a frozen departure reward after room deletion")
	}
	stored, loadErr := server.playerStore.Load(t.Context(), frozen.UIN)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if stored.GameInfo.Money != before.GameInfo.Money || stored.GameInfo.Point != before.GameInfo.Point {
		t.Fatalf("abandoned game changed the account: %+v", stored.GameInfo)
	}
}

// TestSettlingRoomStillSettlesNormally guards the legal PhaseSettling window:
// the reward gate must not turn a real in-progress settlement into a denial.
func TestSettlingRoomStillSettlesNormally(t *testing.T) {
	server, sessions, _, _, delivery, packet := retryCompetitiveFixture(t)
	if _, err := server.worldState().BeginSettlement(sessions[0].UIN, 77); err != nil {
		t.Fatal(err)
	}
	if err := server.ensureRoomSettlementGate(77); err != nil {
		t.Fatal(err)
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "settling-room-normal"); !handled || !ok {
		t.Fatalf("legal PhaseSettling settlement was refused: %t/%t", handled, ok)
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if snapshot := state.Snapshot(); snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		t.Fatalf("settled room did not return to preparation: %+v", snapshot)
	}
	for _, session := range sessions {
		stored, err := server.playerStore.Load(t.Context(), session.UIN)
		if err != nil || stored.GameInfo.Point <= application.CompetitiveProgressionBonusLimit {
			t.Fatalf("normal settlement did not credit: %+v %v", stored.GameInfo, err)
		}
	}
}
