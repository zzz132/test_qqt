package probe

import (
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

// The restored XP candidate predates the b9 observable-reward policy. Keep
// zero eligibility zero even when rebuilding the winner base or short award.
func TestWorkbookXPSpectatorEligibilitySurvivesNewFormula(t *testing.T) {
	for _, result := range []game.GameResultCode{game.GameResultWin, game.GameResultLoss, game.GameResultDraw} {
		for _, elapsed := range []uint32{15000, 60000} {
			s, owner, grant, _ := spectatorRewardFixture(t)
			owner.Profile.Identity = 0
			owner.Profile.Inventory = nil
			settlement := competitiveSettlementCommit{Result: result, Points: competitiveOutcomeBasePoints(result), PointCap: 300,
				WorkbookExperience: &workbookExperiencePolicy{GlobalNumerator: 400, Humans: 3, MinimumRoundSeconds: 30, ShortRoundPoints: 2}}
			effect, _, err := s.competitiveSettlementRewardEffectsAtElapsed(owner, settlement, elapsed, false)
			if err != nil || effect.FinalPoints != 0 {
				t.Fatalf("unobservable result=%d elapsed=%d points=%d err=%v", result, elapsed, effect.FinalPoints, err)
			}
			time.Sleep(2 * time.Millisecond)
			now := time.Now()
			grant.rewardAvailability.Refresh(now.Add(-time.Minute), now.Add(time.Minute))
			effect, _, err = s.competitiveSettlementRewardEffectsAtElapsed(owner, settlement, elapsed, false)
			if err != nil || (effect.FinalPoints == 0) != (elapsed < 30000) {
				t.Fatalf("observable result=%d elapsed=%d points=%d err=%v", result, elapsed, effect.FinalPoints, err)
			}
		}
	}
}
