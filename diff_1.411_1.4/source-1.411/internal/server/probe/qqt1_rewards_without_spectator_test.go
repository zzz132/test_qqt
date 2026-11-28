package probe

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/server/application"
)

// Load the same legacy flag the old deployment may retain, then exercise both
// real battle publication paths. No screenshot, heartbeat or source ticket is
// supplied: ordinary rewards must still remain eligible.
func TestQQT1RewardsWithoutSpectatorAndViewingStillWorks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.json")
	if err := os.WriteFile(path, []byte(`{"require_spectator_rewards":true,"listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:18000","response":{}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s, owner, _, _ := spectatorRewardFixture(t)
	s.config = config
	s.logWriter = io.Discard
	if err = s.replaceCompetitiveBattle(99, 11, 2, []match.CompetitiveParticipant{
		{PlayerID: 2, RoleID: 1, TeamID: 1}, {PlayerID: 3, RoleID: 2, TeamID: 2},
	}, match.CompetitiveRuleConfig{}); err != nil {
		t.Fatal(err)
	}
	if s.matchRewardAvailability(99, 2) != nil {
		t.Fatal("competitive battle still enabled spectator reward gate")
	}
	if got := s.observableCompetitivePoints(owner, 50); got != 50 {
		t.Fatalf("competitive base points=%d", got)
	}
	round := application.PetRoundSettlement{GameID: 99}
	if got := s.observablePetRound(owner, round); got.ObservableElapsedMS != nil {
		t.Fatalf("competitive elapsed still filtered: %+v", got)
	}
	// The spectator source can still be registered without any reward tracker.
	reply := strings.Split(s.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(reply) != 6 || reply[2] != "SOURCE" {
		t.Fatalf("spectator source=%v", reply)
	}
	if r := string(s.spectatorScreenReply("127.0.0.1:99", screenRequest(reply[3], 'P', validRewardProof(t)))); r != "I" {
		t.Fatalf("spectator JPEG upload=%q", r)
	}
	for _, staged := range []bool{false, true} {
		s.battleMu.Lock()
		delete(s.competitiveBattles, 99)
		s.battleMu.Unlock()
		participants := []match.AdventureParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1}}
		if staged {
			err = s.replaceAdventureBattleWithStage(99, 1001, 1, 1, 2, participants)
		} else {
			err = s.replaceAdventureBattle(99, 1001, 2, participants)
		}
		if err != nil {
			t.Fatal(err)
		}
		if s.matchRewardAvailability(99, 2) != nil {
			t.Fatalf("adventure staged=%t still enabled spectator reward gate", staged)
		}
		if got := s.observablePetRound(owner, round); got.ObservableElapsedMS != nil {
			t.Fatalf("adventure elapsed still filtered: %+v", got)
		}
	}
}
