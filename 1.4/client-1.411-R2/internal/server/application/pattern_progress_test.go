package application

import (
	"testing"

	"qqtang/internal/protocol/game"
)

// The client's mode-rank page counts wins per mode. A settlement only carries
// a pattern award when the round was won in a displayed mode, so losses,
// draws and non-displayed objectives (treasure/tank base/boss) leave the
// stored records untouched.
func TestCompetitiveSettlementCreditsModeRankOnlyOnWin(t *testing.T) {
	base := game.DefaultPlayerProfile()
	base.EnsurePatternModeRecords()
	won, _, err := ProjectCompetitiveSettlement(nil, base, CompetitiveSettlement{
		Result: game.GameResultWin, PatternMode: game.PatternGameModeBun, PatternAward: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	record := won.PatternPoints[0]
	if record.GameMode != game.PatternGameModeBun || record.PatternPoint != 1 {
		t.Fatalf("bun record after win = %+v", record)
	}
	drawn, _, err := ProjectCompetitiveSettlement(nil, base, CompetitiveSettlement{
		Result: game.GameResultDraw, PatternMode: game.PatternGameModeBun, PatternAward: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if drawn.PatternPoints[0].PatternPoint != 0 {
		t.Fatalf("draw credited a mode score: %+v", drawn.PatternPoints[0])
	}
	// The projection must never alias the caller's record slice, or a rejected
	// settlement would still have advanced the live session's mode rank.
	if base.PatternPoints[0].PatternPoint != 0 {
		t.Fatalf("projection mutated the source profile: %+v", base.PatternPoints[0])
	}
}

func TestCompetitiveSettlementRejectsInvalidModeRankAwards(t *testing.T) {
	base := game.DefaultPlayerProfile()
	for _, settlement := range []CompetitiveSettlement{
		{Result: game.GameResultDraw, PatternMode: game.PatternGameModeBun, PatternAward: 1},
		{Result: game.GameResultLoss, PatternMode: game.PatternGameModeMatch, PatternAward: 1},
		{Result: game.GameResultWin, PatternMode: game.PatternGameModeSculpture, PatternAward: 2},
		{Result: game.GameResultWin, PatternMode: 0, PatternAward: 1},
	} {
		if _, _, err := ProjectCompetitiveSettlement(nil, base, settlement); err == nil {
			t.Fatalf("invalid mode-rank settlement accepted: %+v", settlement)
		}
	}
	if len(base.PatternPoints) != 0 {
		t.Fatalf("invalid award mutated source mode ranks: %+v", base.PatternPoints)
	}
}
