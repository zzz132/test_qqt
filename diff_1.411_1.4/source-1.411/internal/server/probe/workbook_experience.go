package probe

import (
	"math"
	"math/big"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

var workbookExperienceLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

const soloCompetitiveExperiencePercent uint32 = 80

func soloCompetitiveExperience(points uint32) uint32 {
	return uint32(uint64(points) * uint64(soloCompetitiveExperiencePercent) / 100)
}

type workbookExperiencePolicy struct {
	Award               persistence.CompetitiveExperienceAward
	GlobalNumerator     uint32 // denominator 200; exact two-decimal additive setting
	Humans              uint32
	FeaturedMode        uint32
	ModeID              uint32
	ExtraHundredths     int64
	BeijingDay          string
	PointDivisor        uint32
	MinimumRoundSeconds uint32
	ShortRoundPoints    uint32
}

type workbookExperienceReward struct {
	points           *big.Rat
	scene            uint32
	policy           workbookExperiencePolicy
	short            bool
	identity         uint32
	outcomeNumerator uint32
	vip              bool
}

func workbookGlobalNumerator(at time.Time, featured bool, extraHundredths int64) uint32 {
	base := int64(200)
	if featured {
		// Today's mode has one fixed two-times base. Do not stack its
		// calendar factor or multiply the separately configured GM extra.
		base = 200
	} else {
		day := at.In(workbookExperienceLocation).Weekday()
		if day == time.Saturday || day == time.Sunday {
			base = 150
		}
	}
	total := base + extraHundredths
	if total <= 0 {
		return 0
	}
	return uint32(total * 2)
}

// The initial roster is immutable even when a player leaves. Persisted account
// IDs prevent duplicate sessions from increasing rewards; virtual actors and
// spectators (never in this roster) cannot inflate the count. A missing UIN is
// not evidence of a real authenticated account and therefore earns no count.
func workbookInitialHumans(participants []match.CompetitiveParticipant) uint32 {
	accounts := make(map[uint32]bool)
	for _, p := range participants {
		if p.Source == match.CompetitiveParticipantHuman && p.UIN != 0 {
			accounts[p.UIN] = true
		}
	}
	return uint32(len(accounts))
}

func (server *Server) stampWorkbookExperience(settlement *competitiveSettlementCommit, battle *match.CompetitiveBattle) {
	if settlement == nil || battle == nil || settlement.WorkbookExperience != nil || battle.Objective() == match.CompetitiveObjectiveBoss {
		return
	}
	snapshot, exists := battle.ExperiencePolicy()
	if !exists {
		settlement.WorkbookExperienceUnavailable = true
		return
	}
	settlement.WorkbookExperienceUnavailable = false
	settlement.PointCap = snapshot.PointCap
	bucket := persistence.CompetitiveExperienceBucketOrdinary
	if snapshot.Featured {
		bucket = persistence.CompetitiveExperienceBucketFeatured
	}
	policy := workbookExperiencePolicy{
		Award:           persistence.CompetitiveExperienceAward{At: snapshot.At, Bucket: bucket, Limit: snapshot.DailyLimit, Uncapped: snapshot.Uncapped},
		GlobalNumerator: snapshot.GlobalNumerator, Humans: snapshot.InitialHumans, FeaturedMode: snapshot.FeaturedModeID,
		ModeID: snapshot.ModeID, ExtraHundredths: snapshot.ExtraHundredths, BeijingDay: snapshot.BeijingDay,
		PointDivisor: snapshot.PointDivisor, MinimumRoundSeconds: snapshot.MinimumRoundSeconds, ShortRoundPoints: snapshot.ShortRoundPoints,
	}
	settlement.WorkbookExperience = &policy
	// Keep original points for existing rankings and other projections.
	// New XP derives a winner-equivalent base separately and applies the
	// complete outcome ratio once, including scene experience.
	settlement.OutcomeBasePoints = workbookOutcomeBasePoints(settlement.Result)
}

// Called only by battle.PinExperiencePolicy while preparing GAME_BEGIN. Never re-read GM settings while rebuilding a later
// per-player settlement; all players and projections share this snapshot.
func (server *Server) buildWorkbookExperiencePolicy(at time.Time, mapID uint32, participants []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
	var mode uint32
	if server != nil && server.mapCatalog != nil {
		if entry, ok := server.mapCatalog.CompetitiveMap(mapID); ok {
			mode = entry.NativeRule
		}
	}
	extra := int64(0)
	pointCap := uint32(300)
	dailyBase := uint32(200_000)
	bossMultiplier, bossSmall, bossLarge := uint32(100), uint32(900), uint32(1800)
	bossDailyLimit, bossBaseLimit := uint32(400_000), uint32(0)
	var featuredMode uint32
	var rules DailyPointRules
	if server != nil {
		rules = server.config.DailyPointRules
		bossBaseLimit = game.DoubledDailyExperienceLimit(rules.DailyCap)
		if server.config.GMSettings != nil {
			settings := server.config.GMSettings.Snapshot()
			extra, pointCap = settings.CompetitiveExperienceExtraHundredths(), settings.CompetitiveOrdinaryPointCap
			dailyBase = settings.CompetitiveDailyExperienceBase
			bossMultiplier = uint32(math.Round(settings.ExperienceMultiplier * 100))
			bossSmall, bossLarge = settings.CompetitiveBossSmallPointCap, settings.CompetitiveBossLargePointCap
			bossDailyLimit = settings.CompetitiveDailyExperienceLimit()
			bossBaseLimit = game.DoubledDailyExperienceLimit(settings.CompetitiveDailyPointCap)
		}
		// Resolve once for the Beijing day; the battle snapshot retains it across
		// midnight and GM's tomorrow-only reservation never changes today's draw.
		featuredMode, _ = server.todayCompetitiveAt(at)
	}
	featured := mode != 0 && featuredMode == mode
	if featured {
		pointCap = 0
	}
	numerator := workbookGlobalNumerator(at, featured, extra)
	// Daily budgets count actual credited XP, independently of gain multipliers.
	// Today's selected mode has its own shared budget for ordinary and Boss play.
	limit := dailyBase
	if featured {
		limit = game.DoubledDailyExperienceLimit(dailyBase)
	}
	money := server.moneyRewardConfig().Competitive
	return match.CompetitiveExperiencePolicySnapshot{
		Money: &money,
		At:    at, BeijingDay: at.In(workbookExperienceLocation).Format("2006-01-02"),
		ModeID: mode, FeaturedModeID: featuredMode, ExtraHundredths: extra,
		InitialHumans: workbookInitialHumans(participants), GlobalNumerator: numerator,
		DailyLimit: limit, Featured: featured, PointCap: pointCap,
		PointDivisor: rules.PointDivisor, MinimumRoundSeconds: rules.MinimumRoundSeconds, ShortRoundPoints: rules.ShortRoundPoints,
		BossMultiplierHundredths: bossMultiplier, BossSmallPointCap: bossSmall, BossLargePointCap: bossLarge,
		BossDailyExperienceLimit: bossDailyLimit, BossDailyBaseLimit: bossBaseLimit,
		BossFullRatePoints: rules.FullRatePoints, BossAboveRatePercent: rules.AboveRatePercent,
	}
}

func workbookOutcomeBasePoints(result game.GameResultCode) uint32 {
	switch result {
	case game.GameResultWin:
		return 50
	case game.GameResultLoss:
		return 30
	case game.GameResultDraw:
		return 35
	default:
		return 0
	}
}

func workbookOutcomeNumerator(result game.GameResultCode) uint32 {
	switch result {
	case game.GameResultWin:
		return 10
	case game.GameResultLoss:
		return 6
	case game.GameResultDraw:
		return 7
	default:
		return 0
	}
}

func workbookShortRound(_ workbookExperiencePolicy, elapsed uint32) bool {
	return competitiveExperienceTooShort(elapsed)
}

func (server *Server) competitiveSettlementSceneExperience(settlement competitiveSettlementCommit, elapsed uint32) uint32 {
	if settlement.ForfeitRewards || competitiveExperienceTooShort(elapsed) {
		return 0
	}
	return settlement.SceneExperience
}

func workbookMultiply(value *big.Rat, numerator, denominator int64) {
	value.Mul(value, big.NewRat(numerator, denominator))
}

func workbookFloor(value *big.Rat) uint32 {
	if value.Sign() <= 0 {
		return 0
	}
	integral := new(big.Int).Quo(value.Num(), value.Denom())
	if !integral.IsUint64() || integral.Uint64() > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(integral.Uint64())
}

func (server *Server) workbookRewardEffects(session *connectionSession, settlement competitiveSettlementCommit, elapsed uint32) (competitivePointEffects, petRewardEffects, error) {
	// Normalize the server's legacy participation component before checking
	// observable time, so normalization cannot resurrect an ineligible award.
	winnerBase := saturatingAddUint32(settlement.Points, 50-competitiveOutcomeBasePoints(settlement.Result))
	eligibleBase := server.observableCompetitivePoints(session, winnerBase)
	effects, money, profile, err := server.competitiveSessionRewardEffectsWithProfile(session, settlement.Result, eligibleBase, settlement.MoneyReward, settlement.CodexAt)
	if err != nil {
		return competitivePointEffects{}, petRewardEffects{}, err
	}
	// Authority already added its legacy outcome participation score. Use
	// the equivalent winner's 50-point participation plus the same native
	// performance, without changing the original settlement/ranking points.
	points := big.NewRat(int64(eligibleBase), 1)
	short := workbookShortRound(*settlement.WorkbookExperience, elapsed)
	if short {
		points.SetInt64(0)
	} else if divisor := settlement.WorkbookExperience.PointDivisor; divisor > 1 {
		workbookMultiply(points, 1, int64(divisor))
	}
	if settlement.PointCap > 0 && points.Cmp(big.NewRat(int64(settlement.PointCap), 1)) > 0 {
		points.SetInt64(int64(settlement.PointCap))
	}
	effects.BaseAllowance = workbookFloor(points)
	if !short {
		// Competitive fixed bonuses share the original allowance, as in
		// formal 26dd17e2. Adventure retains its separate pet-group policy.
		bonus := (int64(effects.EquipmentPercent)+int64(effects.PetPercent))*100 + int64(effects.CodexBasisPoints)
		if bonus < 0 {
			bonus = 0
		}
		workbookMultiply(points, 10000+bonus, 10000)
		workbookMultiply(points, int64(effects.WinMultiplier), 1)
		if effects.PetDoubleApplied {
			workbookMultiply(points, 2, 1)
		}
	}
	scene := settlement.SceneExperience
	if short {
		scene = 0
	}
	effects.WorkbookReward = &workbookExperienceReward{points: points, scene: scene, policy: *settlement.WorkbookExperience, short: short, identity: profile.Identity, outcomeNumerator: workbookOutcomeNumerator(settlement.Result), vip: !short && profileOwnsActiveItemAt(profile, vipCardItemID, settlement.CodexAt)}
	effects.FinalPoints = finishWorkbookExperience(effects, 0)
	effects.ScenePoints = 0 // the exact finalization includes scene once
	return effects, money, nil
}

// The only rounding point for new XP. Individual bonuses retain their existing
// scope. Collected scene points keep their face value and never enter reward
// multipliers. The global factor and solo reduction do not alter the daily limit.
func finishWorkbookExperience(effects competitivePointEffects, marriagePercent uint32) uint32 {
	reward := effects.WorkbookReward
	if reward == nil {
		return effects.FinalPoints
	}
	points := new(big.Rat).Set(reward.points)
	// Marriage level no longer grants XP, including a captured old percentage.
	// Retain the exact role ratio until the single final floor below.
	bonus := game.PersonalIdentityExperienceBonusPercent(reward.identity)
	if reward.short {
		// Short rounds retain the existing exclusion of diamond/item bonuses.
		bonus = game.StaffExperienceBonusPercent(reward.identity)
	}
	workbookMultiply(points, int64(100+bonus), 100)
	workbookMultiply(points, int64(reward.outcomeNumerator), 10)
	global := int64(reward.policy.GlobalNumerator)
	if reward.vip {
		global += 200 // VIP adds one, rather than multiplying daily/global XP.
	}
	workbookMultiply(points, global, 200)
	// Two or more authenticated starters keep 100%. Additional players
	// no longer grant a population bonus; the initial roster still owns
	// eligibility and the existing solo reduction.
	switch humans := reward.policy.Humans; {
	case humans == 0:
		return 0
	case humans == 1:
		workbookMultiply(points, int64(soloCompetitiveExperiencePercent), 100)
	}
	points.Add(points, big.NewRat(int64(reward.scene), 1))
	return workbookFloor(points)
}

func workbookExperienceAward(settlement competitiveSettlementCommit) *persistence.CompetitiveExperienceAward {
	if settlement.ForfeitRewards {
		return nil
	}
	if settlement.BossExperience != nil {
		award := settlement.BossExperience.Award
		return &award
	}
	if settlement.WorkbookExperience == nil {
		return nil
	}
	award := settlement.WorkbookExperience.Award
	return &award
}
