package probe

import (
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestWrestleClientGameOverWaitsForServerFirstKillTimeout(t *testing.T) {
	for _, first := range []byte{0, 1, 2} {
		t.Run(string(rune('0'+first)), func(t *testing.T) {
			server, owner, peer, ordinary := newOrdinaryGameOverAuthorityFixture(t)
			battle, err := match.NewCompetitiveBattleWithRuleConfig(ordinary.GameID(), 1001, owner.Profile.PlayerID,
				ordinary.Participants(), match.CompetitiveRuleConfig{
					ConclusionPolicy: match.CompetitiveConclusionClientRule,
					PlayerLifecycle:  match.CompetitivePlayerTimedRespawn, Objective: match.CompetitiveObjectiveWrestle,
				})
			if err != nil {
				t.Fatal(err)
			}
			server.competitiveBattles[battle.GameID()] = battle
			if first != 0 {
				killers := []uint16{owner.Profile.PlayerID, peer.Profile.PlayerID}
				if first == 2 {
					killers[0], killers[1] = killers[1], killers[0]
				}
				for _, killer := range killers {
					victim := owner.Profile.PlayerID
					if killer == victim {
						victim = peer.Profile.PlayerID
					}
					if err := battle.RecordTrapped(victim); err != nil {
						t.Fatal(err)
					}
					if _, err := battle.RecordKill(killer, victim); err != nil {
						t.Fatal(err)
					}
					if err := battle.RecordRespawn(victim); err != nil {
						t.Fatal(err)
					}
				}
			}
			// A native winner table, even with a claimed elapsed time beyond
			// the deadline, must not settle ahead of the server's own clock.
			early := ordinaryGameOverAuthorityUpload(t, server, owner, owner.Profile.PlayerID)
			if early.competitiveRoomSettlement != nil || early.completeCompetitiveAfterSend || battle.IsConcluded() || len(early.response) == 0 {
				t.Fatalf("native result bypassed server clock: %+v", early)
			}
			result, err := battle.ConcludeTimeout()
			if err != nil || !result.NewlyConcluded || result.WinnerTeamID != first {
				t.Fatalf("server timeout: %+v / %v", result, err)
			}
			settled := ordinaryGameOverAuthorityUpload(t, server, owner, owner.Profile.PlayerID)
			if settled.competitiveRoomSettlement == nil || !settled.completeCompetitiveAfterSend {
				t.Fatalf("server result not projected: %+v", settled)
			}
			for _, row := range settled.competitiveRoomSettlement.GameOver.Results {
				want := game.GameResultDraw
				if first != 0 {
					want = game.GameResultLoss
					if row.PlayerID == owner.Profile.PlayerID && first == 1 || row.PlayerID == peer.Profile.PlayerID && first == 2 {
						want = game.GameResultWin
					}
				}
				if row.Result != want {
					t.Fatalf("native upload replaced server result: %+v, want %d", row, want)
				}
			}
		})
	}
}
