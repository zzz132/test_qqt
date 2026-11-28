package probe

import (
	"testing"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Synthetic room state and net.Pipe only; no client assets, player store,
// native execution, public listener or moderation action is involved.
func newOrdinaryGameOverAuthorityFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	return newOrdinaryGameOverAuthorityTeamFixture(t, false)
}

func newOrdinaryGameOverAuthorityTeamFixture(t *testing.T, teamMatch bool) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	participants := []match.CompetitiveParticipant{
		{PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1},
		{PlayerID: peer.Profile.PlayerID, RoleID: 8, TeamID: 2},
	}
	if teamMatch {
		for _, member := range []roomstate.Member{{PlayerID: 3, RoleID: 7, TeamID: 1, Ready: true}, {PlayerID: 4, RoleID: 8, TeamID: 2, Ready: true}} {
			if _, err := server.worldState().AttachMember(owner.RoomID, member); err != nil {
				t.Fatal(err)
			}
			participants = append(participants, match.CompetitiveParticipant{PlayerID: member.PlayerID, RoleID: member.RoleID, TeamID: member.TeamID})
		}
	}
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	const gameID uint32 = 77
	if _, err := server.worldState().StartMatchWithID(owner.UIN, gameID); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewCompetitiveBattle(gameID, 1, owner.Profile.PlayerID, participants)
	if err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{gameID: battle}
	server.projectRoomMatch(owner.RoomID, gameID, 1)
	if battle.IsConcluded() || battle.RequiresArbitratorConclusion() {
		t.Fatal("fixture is not an active server-owned ordinary elimination round")
	}
	return server, owner, peer, battle
}

func ordinaryGameOverAuthorityUpload(t *testing.T, server *Server, sender *connectionSession, winnerID uint16) gameEventMessageResult {
	t.Helper()
	over := game.GameOverData{Time: ^uint32(0), GameMode: game.SettlementGameModeCompetitive}
	battle, err := server.competitiveBattle(sender.CurrentGameID)
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range battle.Participants() {
		outcome := game.GameResultLoss
		if participant.PlayerID == winnerID {
			outcome = game.GameResultWin
		}
		over.Results = append(over.Results, game.GameResultData{
			PlayerID: participant.PlayerID, Result: outcome, Point: 999_999,
			Fields: []game.GameResultField{{Count: 999, Score: 999_999}, {Count: 999, Score: 999_999}},
		})
	}
	body, err := over.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := game.MarshalGameEventPayload(sender.UIN, 1, game.NotifyGameOverEvent, body)
	if err != nil {
		t.Fatal(err)
	}
	frame := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.RoomID, sender.UIN, payload)
	return server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, sender, "ordinary-authority-test", "local", "remote", frame)
}

func TestOrdinaryGameOverCannotInventTerminalState(t *testing.T) {
	for _, ownerSends := range []bool{true, false} {
		name := "peer"
		if ownerSends {
			name = "owner"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, battle := newOrdinaryGameOverAuthorityFixture(t)
			sender := peer
			if ownerSends {
				sender = owner
			}
			result := ordinaryGameOverAuthorityUpload(t, server, sender, sender.Profile.PlayerID)
			if result.competitiveRoomSettlement != nil || result.completeCompetitiveAfterSend {
				t.Fatalf("client invented settlement while concluded=%t: source=%d result=%s plan=%+v", battle.IsConcluded(), sender.Profile.PlayerID, result.result, result.competitiveRoomSettlement)
			}
			if len(result.response) == 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 || battle.IsConcluded() {
				t.Fatalf("pending native report must remain ACK-only: %+v", result)
			}
		})
	}
}

func TestOrdinaryGameOverCannotReplaceAuthoritativeWinner(t *testing.T) {
	server, owner, peer, battle := newOrdinaryGameOverAuthorityFixture(t)
	resolution, err := battle.RecordDeath(peer.Profile.PlayerID)
	if err != nil || !resolution.NewlyConcluded || resolution.WinnerTeamID != 1 {
		t.Fatalf("server conclusion = %+v, %v", resolution, err)
	}
	result := ordinaryGameOverAuthorityUpload(t, server, peer, peer.Profile.PlayerID)
	if result.competitiveRoomSettlement == nil {
		return // Rejecting a contradictory upload is also safe.
	}
	for _, row := range result.competitiveRoomSettlement.GameOver.Results {
		want := game.GameResultLoss
		if row.PlayerID == owner.Profile.PlayerID {
			want = game.GameResultWin
		}
		if row.Result != want {
			t.Fatalf("client replaced authoritative team 1 victory: player=%d outcome=%d want=%d", row.PlayerID, row.Result, want)
		}
	}
}

func TestOrdinaryGameOverAcceptsMatchingReportsFromBothParticipants(t *testing.T) {
	for _, ownerSends := range []bool{true, false} {
		name := "peer"
		if ownerSends {
			name = "owner"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer, battle := newOrdinaryGameOverAuthorityFixture(t)
			if _, err := battle.RecordDeath(peer.Profile.PlayerID); err != nil {
				t.Fatal(err)
			}
			sender := peer
			if ownerSends {
				sender = owner
			}
			result := ordinaryGameOverAuthorityUpload(t, server, sender, owner.Profile.PlayerID)
			if result.competitiveRoomSettlement == nil || !result.completeCompetitiveAfterSend {
				t.Fatalf("matching participant report lost settlement: source=%d result=%s", sender.Profile.PlayerID, result.result)
			}
			for _, row := range result.competitiveRoomSettlement.GameOver.Results {
				want := uint32(25)
				if row.PlayerID == owner.Profile.PlayerID {
					want = 50
				}
				if row.Point != want || row.TotalFieldScore() != want {
					t.Fatalf("untrusted or repeated base score: %+v, want %d", row, want)
				}
			}
		})
	}
}

func TestOrdinaryGameOverPreservesServerTerminalPaths(t *testing.T) {
	for _, reason := range []string{"timeout", "departure", "team-timeout", "team-kill-rescue"} {
		t.Run(reason, func(t *testing.T) {
			server, owner, peer, battle := newOrdinaryGameOverAuthorityTeamFixture(t, reason == "team-timeout" || reason == "team-kill-rescue")
			var err error
			switch reason {
			case "timeout", "team-timeout":
				_, err = battle.ConcludeTimeout()
			case "departure":
				_, err = battle.RecordDeparture(peer.Profile.PlayerID)
			case "team-kill-rescue":
				if err = battle.RecordTrapped(3); err == nil {
					err = battle.RecordRescue(owner.Profile.PlayerID, 3)
				}
				for _, victim := range []uint16{2, 4} {
					if err == nil {
						err = battle.RecordTrapped(victim)
					}
					if err == nil {
						_, err = battle.RecordKill(owner.Profile.PlayerID, victim)
					}
				}
			}
			if err != nil || !battle.IsConcluded() {
				t.Fatalf("terminal path %s failed: %v", reason, err)
			}
			result := ordinaryGameOverAuthorityUpload(t, server, owner, peer.Profile.PlayerID)
			if result.competitiveRoomSettlement == nil || !result.completeCompetitiveAfterSend {
				t.Fatalf("server terminal path lost: %+v", result)
			}
			over := result.competitiveRoomSettlement.GameOver
			if over.Time != battle.ElapsedMilliseconds() {
				t.Fatalf("client changed server clock: %d != %d", over.Time, battle.ElapsedMilliseconds())
			}
			for _, row := range over.Results {
				wantOutcome, wantPoints := game.GameResultLoss, uint32(25)
				if reason == "timeout" || reason == "team-timeout" {
					wantOutcome, wantPoints = game.GameResultDraw, 30
				} else if row.PlayerID == 1 || row.PlayerID == 3 {
					wantOutcome, wantPoints = game.GameResultWin, 50
				}
				if reason == "team-kill-rescue" && row.PlayerID == 1 {
					wantPoints = 75 // 50 victory + two 10-point kills + one 5-point rescue.
					if row.Fields[game.GameResultKillFieldIndex].Count != 2 || row.Fields[game.GameResultRescueFieldIndex].Count != 1 {
						t.Fatalf("server statistics replaced: %+v", row)
					}
				}
				if row.Result != wantOutcome || row.Point != wantPoints || row.TotalFieldScore() != wantPoints {
					t.Fatalf("terminal path %s: row %+v, want outcome %d and points %d", reason, row, wantOutcome, wantPoints)
				}
			}
		})
	}
}

func TestOrdinaryGameOverLeavesClientRuleAuthorityUnchanged(t *testing.T) {
	server, owner, peer, ordinary := newOrdinaryGameOverAuthorityFixture(t)
	battle, err := match.NewCompetitiveBattleWithPolicy(ordinary.GameID(), 1, owner.Profile.PlayerID, ordinary.Participants(), match.CompetitiveConclusionClientRule)
	if err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles[battle.GameID()] = battle
	rejected := ordinaryGameOverAuthorityUpload(t, server, peer, peer.Profile.PlayerID)
	if rejected.competitiveRoomSettlement != nil || rejected.completeCompetitiveAfterSend || len(rejected.response) != 0 {
		t.Fatalf("non-arbitrator client-rule upload accepted: %+v", rejected)
	}
	accepted := ordinaryGameOverAuthorityUpload(t, server, owner, owner.Profile.PlayerID)
	if accepted.competitiveRoomSettlement == nil || !accepted.completeCompetitiveAfterSend {
		t.Fatalf("arbitrator client-rule upload lost its existing path: %+v", accepted)
	}
}
