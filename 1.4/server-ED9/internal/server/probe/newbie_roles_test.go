package probe

import (
	"testing"

	"qqtang/internal/protocol/game"
)

func newbieBonusPartyGameOver(sessions []*connectionSession) game.GameOverData {
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure}
	for _, session := range sessions {
		data.Results = append(data.Results, game.GameResultData{
			PlayerID: session.Profile.PlayerID,
			Result:   game.GameResultWin,
			Fields:   (game.AdventureResultStatistics{KillScore: 100}).GameResultFields(),
		})
	}
	return data
}

func newbieBonusResult(t *testing.T, data game.GameOverData, playerID uint16) uint32 {
	t.Helper()
	for _, result := range data.Results {
		if result.PlayerID == playerID {
			return result.TotalFieldScore()
		}
	}
	t.Fatalf("missing player %d", playerID)
	return 0
}

func TestNewbieAdventureBonusRequiresTwoNewbiesAndUsesOnlyHighestTier(t *testing.T) {
	server, sessions, battle, _ := adventurePenaltyParty(t, 3)
	for _, session := range sessions {
		session.Profile.Identity = 0
		session.Profile.Inventory = nil
		session.Profile.GameInfo.ExtPoint = 0
		session.Profile.NewbieRole = 0
	}
	// Two actual newbies and one veteran role holder.
	sessions[0].Profile.GameInfo.ExtPoint = 0
	sessions[1].Profile.GameInfo.ExtPoint = 1_000_000_000
	sessions[2].Profile.GameInfo.ExtPoint = 3_000_000_000
	// A room spectator is not an original battle participant and must not be
	// counted as a newbie even if its session profile is low level.
	spectator := &connectionSession{UIN: 9_999_999, Profile: game.DefaultPlayerProfile()}
	spectator.Profile.PlayerID = 99
	if count := server.adventureNewbieCount(append(append([]*connectionSession{}, sessions...), spectator), battle); count != 2 {
		t.Fatalf("spectator counted as newbie: count=%d", count)
	}

	baseline := newbieBonusPartyGameOver(sessions)
	server.applyAdventurePetCourageBonus(&baseline, sessions, battle)
	base := newbieBonusResult(t, baseline, sessions[2].Profile.PlayerID)

	sessions[2].Profile.NewbieRole = uint8(game.NewbieRoleMajor)
	major := newbieBonusPartyGameOver(sessions)
	server.applyAdventurePetCourageBonus(&major, sessions, battle)
	got := newbieBonusResult(t, major, sessions[2].Profile.PlayerID)
	want := uint32(uint64(base) * 115 / 100)
	if got != want {
		t.Fatalf("major bonus = %d, want %d (base %d)", got, want, base)
	}

	// Guardian replaces the major tier: +40%, never +15%+40%.
	sessions[2].Profile.NewbieRole = uint8(game.NewbieRoleGuardian)
	guardian := newbieBonusPartyGameOver(sessions)
	server.applyAdventurePetCourageBonus(&guardian, sessions, battle)
	if got, want := newbieBonusResult(t, guardian, sessions[2].Profile.PlayerID), uint32(uint64(base)*140/100); got != want {
		t.Fatalf("guardian bonus = %d, want %d", got, want)
	}

	// Only one newbie remains: the role bonus must be completely inactive.
	sessions[1].Profile.GameInfo.ExtPoint = 3_000_000_000
	oneNewbie := newbieBonusPartyGameOver(sessions)
	server.applyAdventurePetCourageBonus(&oneNewbie, sessions, battle)
	if got := newbieBonusResult(t, oneNewbie, sessions[2].Profile.PlayerID); got != base {
		t.Fatalf("role bonus applied with one newbie: %d, base %d", got, base)
	}
}
