package probe

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type adventureSettlementCommit struct {
	CodexAt                  time.Time
	AwardMultiplier          float64
	Deferred                 bool
	Reward                   *persistence.AdventureReward
	Result                   game.GameResultCode
	AdventurePoints          uint32
	OutcomeMultiplierPercent uint32
	CollectedItems           map[uint32]uint32

	// Frozen before a stage transition removes an eliminated player's stats.
	// Pet reductions are applied at the ordinary locked settlement boundary.
	RankingBaseCourage *uint32
}

type adventureRoomSettlementCommit struct {
	GameOver game.GameOverData
	Battle   *match.AdventureBattle
	// SettlementOwner identifies this settlement attempt so an internal retry
	// keeps its claim while a new terminal cannot refresh the retry budget.
	SettlementOwner string
	// Recipients receives the exact frozen reward recipients (UIN + stage
	// event) captured by the first attempt. Exhausted retries probe these, not
	// the battle roster, so a departed player's receipt cannot be mistaken for
	// the remaining party's.
	Recipients *[]roomSettlementRecipient
}

type competitiveSettlementCommit struct {
	// Frozen at departure, before that departure can conclude the room.
	// Inventory pickups remain eligible; only XP and currency are forfeited.
	ForfeitRewards bool
	// Set only from a server-confirmed Boss victory, including its countdown.
	BossVictory                   bool
	WorkbookExperience            *workbookExperiencePolicy
	DailyMode                     bool // Boss receives daily bonus but retains caps.
	BossExperience                *bossExperiencePolicy
	WorkbookExperienceUnavailable bool
	CodexAt                       time.Time
	Result                        game.GameResultCode
	Points                        uint32
	SceneExperience               uint32
	OutcomeBasePoints             uint32
	MoneyReward                   uint32
	DirectMoneyRequested          uint32
	CollectedItems                map[uint32]uint32
	PatternMode                   game.PatternGameMode
	PatternEnabled                bool
	BossRound                     bool
	PointCap                      uint32
}

// stampPatternAward marks a settlement as earning mode-rank progress for the
// client's mode-rank page (包子/比武/英雄). Only the three displayed modes
// participate; the credited score is the round's own competitive points,
// which the commit stamps once the reward effects are resolved.
// patternWinAward is the mode score one won round credits. The mode score is
// its own currency and is deliberately unrelated to competitive experience:
// the mode-rank page counts wins in that mode.
const patternWinAward uint32 = 1

// patternAwardFor resolves the mode score one settlement credits: one point
// for a won round in a displayed mode (包子/比武/英雄), nothing otherwise.
func patternAwardFor(settlement competitiveSettlementCommit) uint32 {
	if !settlement.ForfeitRewards && settlement.PatternEnabled && settlement.Result == game.GameResultWin &&
		(settlement.PatternMode == game.PatternGameModeBun ||
			settlement.PatternMode == game.PatternGameModeMatch ||
			settlement.PatternMode == game.PatternGameModeSculpture) {
		return patternWinAward
	}
	return 0
}

func stampPatternAward(settlement *competitiveSettlementCommit, battle *match.CompetitiveBattle) {
	if settlement == nil || battle == nil {
		return
	}
	mode, ok := competitivePatternMode(battle)
	if !ok {
		return
	}
	settlement.PatternMode = mode
	settlement.PatternEnabled = true
}

func competitivePatternMode(battle *match.CompetitiveBattle) (game.PatternGameMode, bool) {
	switch battle.Objective() {
	case match.CompetitiveObjectiveBun:
		return game.PatternGameModeBun, true
	case match.CompetitiveObjectiveWrestle:
		return game.PatternGameModeMatch, true
	case match.CompetitiveObjectiveSculpture:
		return game.PatternGameModeSculpture, true
	default:
		return 0, false
	}
}

type competitiveRoomSettlementCommit struct {
	// BossVictory selects asynchronous final-loot settlement, independent of
	// presentation duration. Other conclusions must not inherit this path.
	BossVictory bool
	// Ordered room delivery publishes these only after queuing GAME_OVER.
	deferredRefreshes *[]preparedCompetitiveRoomSettlement
	GameOver          game.GameOverData
	Battle            *match.CompetitiveBattle
	// RoomID is captured while dispatch still owns the original room actor.
	// Ordered transport delivery may finish after the producer has left.
	RoomID uint16
	// SettlementOwner identifies this settlement attempt; see the claim rules.
	SettlementOwner string
	// Recipients receives the exact frozen reward recipients of this attempt.
	Recipients *[]roomSettlementRecipient
}

// GameResultPetCourageFieldIndex is the fourth QQT_GAME_RESULT_DATA score
// slot: the live client never renders it as a settlement row but always adds
// it into the displayed courage total. This local build projects the carried
// pet courage bonus into it so the settlement screen shows the boosted total.
const GameResultPetCourageFieldIndex = game.GameResultModeSpecificFieldIndex

const (
	competitiveWinBasePoints           uint32 = 50
	competitiveLossBasePoints          uint32 = 25
	competitiveDrawBasePoints          uint32 = 30
	competitiveKillPoints              uint32 = 10
	competitiveRescuePoints            uint32 = 5
	competitiveActionCountCap          uint32 = 10
	adventureWinMultiplierNumerator    uint64 = 3
	adventureWinMultiplierDenominator  uint64 = 2
	adventureLossMultiplierNumerator   uint64 = 7
	adventureLossMultiplierDenominator uint64 = 10
)

func competitiveActionScore(count, pointsPerAction uint32) uint32 {
	if count > competitiveActionCountCap {
		count = competitiveActionCountCap
	}
	return count * pointsPerAction
}

func applyCompetitivePlayerStatistics(result *game.GameResultData, statistics match.CompetitivePlayerStatistics) {
	if result == nil {
		return
	}
	for len(result.Fields) < game.GameResultKnownFieldCount {
		result.Fields = append(result.Fields, game.GameResultField{})
	}
	killScore := competitiveActionScore(statistics.KillCount, competitiveKillPoints)
	rescueScore := competitiveActionScore(statistics.RescueCount, competitiveRescuePoints)
	result.Fields[game.GameResultKillFieldIndex] = game.GameResultField{Count: statistics.KillCount, Score: killScore}
	result.Fields[game.GameResultRescueFieldIndex] = game.GameResultField{Count: statistics.RescueCount, Score: rescueScore}
	result.Point = saturatingAddUint32(result.Point, killScore)
	result.Point = saturatingAddUint32(result.Point, rescueScore)
}

func applyCompetitiveBattleStatistics(data *game.GameOverData, battle *match.CompetitiveBattle) error {
	if data == nil || battle == nil {
		return fmt.Errorf("competitive statistics require game-over data and battle")
	}
	for index := range data.Results {
		statistics, err := battle.PlayerStatistics(data.Results[index].PlayerID)
		if err != nil {
			return err
		}
		applyCompetitivePlayerStatistics(&data.Results[index], statistics)
	}
	return nil
}

func adventureOutcomeMultiplier(result game.GameResultCode) (numerator, denominator uint64) {
	switch result {
	case game.GameResultWin:
		return adventureWinMultiplierNumerator, adventureWinMultiplierDenominator
	case game.GameResultLoss:
		return adventureLossMultiplierNumerator, adventureLossMultiplierDenominator
	default:
		return 1, 1
	}
}

func adventureOutcomeMultiplierPercent(result game.GameResultCode) uint32 {
	numerator, denominator := adventureOutcomeMultiplier(result)
	return uint32(numerator * 100 / denominator)
}

func competitiveSettlementForPlayer(data game.GameOverData, playerID uint16) (competitiveSettlementCommit, error) {
	if data.GameMode != game.SettlementGameModeCompetitive {
		return competitiveSettlementCommit{}, fmt.Errorf("competitive settlement has game mode %d", data.GameMode)
	}
	var found *game.GameResultData
	for index := range data.Results {
		if data.Results[index].PlayerID != playerID {
			continue
		}
		if found != nil {
			return competitiveSettlementCommit{}, fmt.Errorf("competitive GAME_OVER has duplicate result for player %d", playerID)
		}
		found = &data.Results[index]
	}
	if found == nil {
		return competitiveSettlementCommit{}, fmt.Errorf("competitive GAME_OVER has no result for player %d", playerID)
	}
	switch found.Result {
	case game.GameResultLoss, game.GameResultDraw, game.GameResultWin:
	default:
		return competitiveSettlementCommit{}, fmt.Errorf("competitive GAME_OVER player %d has unsupported result %d", playerID, found.Result)
	}
	return competitiveSettlementCommit{
		CodexAt: data.CodexAt,
		Result:  found.Result, Points: found.Point, OutcomeBasePoints: competitiveOutcomeBasePoints(found.Result),
	}, nil
}

func competitiveOutcomeBasePoints(result game.GameResultCode) uint32 {
	switch result {
	case game.GameResultWin:
		return competitiveWinBasePoints
	case game.GameResultDraw:
		return competitiveDrawBasePoints
	case game.GameResultLoss:
		return competitiveLossBasePoints
	default:
		return 0
	}
}

func competitiveOutcomeMoney(result game.GameResultCode) uint32 {
	return competitiveOutcomeBasePoints(result)
}

func addOutcomeBaseRewardScore(result *game.GameResultData, score uint32) {
	if result == nil || score == 0 {
		return
	}
	for len(result.Fields) < game.GameResultKnownFieldCount {
		result.Fields = append(result.Fields, game.GameResultField{})
	}
	result.Fields[game.GameResultRewardFieldIndex].Score = saturatingAddUint32(
		result.Fields[game.GameResultRewardFieldIndex].Score,
		score,
	)
}

// addCompetitiveOutcomeBasePoints adds the server-owned participation award
// to the native competitive score and mirrors it into the settlement UI's
// reward-score row. Competitive persistence consumes Point only, so the UI
// projection does not award the same points twice. Callers apply this exactly
// once at the authority boundary.
func addCompetitiveOutcomeBasePoints(data *game.GameOverData) {
	if data == nil {
		return
	}
	for index := range data.Results {
		base := competitiveOutcomeBasePoints(data.Results[index].Result)
		data.Results[index].Point = saturatingAddUint32(
			data.Results[index].Point,
			base,
		)
		addOutcomeBaseRewardScore(&data.Results[index], base)
	}
}

// competitiveGameOverDisplayProjection adds scene experience pickups to the
// GAME_OVER body shown by the legacy client. The settlement transaction reads
// the unmodified authoritative body and adds the same SceneRewards separately,
// so this function must always return a deep copy: mutating the commit would
// credit every picked-up flame twice.
func competitiveGameOverDisplayProjection(data game.GameOverData, battle *match.CompetitiveBattle) game.GameOverData {
	projected := data
	projected.Results = make([]game.GameResultData, len(data.Results))
	for index := range data.Results {
		projected.Results[index] = data.Results[index]
		projected.Results[index].Fields = append([]game.GameResultField(nil), data.Results[index].Fields...)
	}
	if battle == nil {
		return projected
	}
	if competitiveExperienceTooShort(battle.ElapsedMilliseconds()) {
		for i := range projected.Results {
			projected.Results[i].Point = 0
			for f := range projected.Results[i].Fields {
				projected.Results[i].Fields[f].Score = 0
			}
		}
		return projected
	}
	rewards := battle.SceneRewards()
	for index := range projected.Results {
		experience := rewards[projected.Results[index].PlayerID].Experience
		projected.Results[index].Point = saturatingAddUint32(projected.Results[index].Point, experience)
		addOutcomeBaseRewardScore(&projected.Results[index], experience)
	}
	return projected
}

// competitiveDisplay previews the same award that settlement will persist.
// It reads the daily counter without incrementing it before GAME_OVER is sent.
func (server *Server) competitiveDisplay(data game.GameOverData, battle *match.CompetitiveBattle, roomID uint16) game.GameOverData {
	if battle != nil {
		data.CodexAt = battle.PetCodexSettlementTime(time.Now())
	}
	projected := competitiveGameOverDisplayProjection(data, battle)
	if battle == nil || roomID == 0 {
		return projected
	}
	members := server.liveRoomRoutingSessions(roomID)
	byPlayer := make(map[uint16]*connectionSession, len(members))
	for _, member := range members {
		byPlayer[uint16(member.livePlayerID.Load())] = member
	}
	marriageBonuses := server.marriageExperienceBonuses(members)
	sceneRewards := battle.SceneRewards()
	for i := range projected.Results {
		result := &projected.Results[i]
		member := byPlayer[result.PlayerID]
		if member == nil {
			continue
		}
		settlement, err := competitiveSettlementForPlayer(data, result.PlayerID)
		if err != nil {
			continue
		}
		reward := sceneRewards[result.PlayerID]
		settlement.SceneExperience = reward.Experience
		settlement.MoneyReward = reward.Money
		server.applyCompetitiveEconomyRules(&settlement, battle)
		effects, _, err := server.competitiveSettlementRewardEffectsAtElapsed(member, settlement, battle.ElapsedMilliseconds(), false)
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "competitive_display_award_failed", ConnectionID: member.connectionID, ErrorContext: err.Error()})
			continue
		}
		points := effects.FinalPoints
		if effects.WorkbookReward != nil {
			points = finishWorkbookExperience(effects, marriageBonuses[member.UIN])
		} else {
			if !server.isShortCompetitiveSettlement(settlement, battle.ElapsedMilliseconds()) {
				points = addMarriageExperienceBonus(points, marriageBonuses[member.UIN])
			}
			points = applyStaffSettlementRewardBonus(effects.RewardIdentity, points, server.isShortCompetitiveSettlement(settlement, battle.ElapsedMilliseconds()))
			points = saturatingAddUint32(points, effects.ScenePoints)
		}
		info := server.progressionPreviewGameInfo(member)
		points = application.CompetitiveProgressionReward(info.Point, points, progressionScenePoints(effects))
		_, progression := game.ApplyCompetitiveExperience(info, points)
		awarded := progression.AppliedPoints
		if server.playerStore != nil && member.UIN != 0 && (workbookExperienceAward(settlement) != nil || server.playerStore.CompetitiveDailyExperienceLimit() != 0) {
			var allowed uint32
			var previewErr error
			if award := workbookExperienceAward(settlement); award != nil {
				allowed, previewErr = server.playerStore.PreviewCompetitiveExperienceAward(context.Background(), member.UIN, points, *award)
			} else {
				allowed, previewErr = server.playerStore.PreviewCompetitiveExperience(context.Background(), member.UIN, points, time.Now().UTC())
			}
			if previewErr != nil {
				server.log(logEvent{Level: "error", Event: "competitive_display_final_daily_exp_failed", AccountID: fmt.Sprint(member.UIN), ErrorContext: previewErr.Error()})
				awarded = 0
			} else {
				awarded = allowed
			}
		}
		if result.TotalFieldScore() == 0 {
			for len(result.Fields) < game.GameResultKnownFieldCount {
				result.Fields = append(result.Fields, game.GameResultField{})
			}
			result.Fields[game.GameResultRewardFieldIndex].Score = awarded
		} else {
			scaleGameResultFieldsToTotal(result, awarded)
		}
		result.Point = awarded
	}
	return projected
}

// applyAdventureOutcomeCourageMultiplier scales the total earned courage at
// the authority boundary: victory adds 50% and failure deducts 30%. Counts
// remain unchanged. Integer remainders are distributed across existing score
// fields so their sum exactly matches the rounded total multiplier.
func applyAdventureOutcomeCourageMultiplier(data *game.GameOverData) {
	if data == nil {
		return
	}
	for index := range data.Results {
		result := &data.Results[index]
		numerator, denominator := adventureOutcomeMultiplier(result.Result)
		if denominator == 0 || len(result.Fields) == 0 {
			continue
		}
		type remainderField struct {
			index     int
			remainder uint64
		}
		remainders := make([]remainderField, 0, len(result.Fields))
		var total, allocated uint64
		for fieldIndex := range result.Fields {
			score := uint64(result.Fields[fieldIndex].Score)
			total += score
			scaled := score * numerator
			base := scaled / denominator
			if base > uint64(^uint32(0)) {
				base = uint64(^uint32(0))
			}
			result.Fields[fieldIndex].Score = uint32(base)
			allocated += base
			remainders = append(remainders, remainderField{index: fieldIndex, remainder: scaled % denominator})
		}
		target := (total*numerator + denominator/2) / denominator
		maximum := uint64(len(result.Fields)) * uint64(^uint32(0))
		if target > maximum {
			target = maximum
		}
		sort.SliceStable(remainders, func(i, j int) bool { return remainders[i].remainder > remainders[j].remainder })
		for _, candidate := range remainders {
			if allocated >= target {
				break
			}
			if result.Fields[candidate.index].Score == ^uint32(0) {
				continue
			}
			result.Fields[candidate.index].Score++
			allocated++
		}
	}
}

// applyAdventurePetCourageBonus restores adventure's sequential equipment, pet,
// codex, marriage and contest rewards. Mentoring/damage share one capped base.
// Competitive rewards remain on their separate existing policy. A controlled
// client probe proved that this slot never renders as a settlement row but
// always participates in the displayed courage total, so the kill/rescue/
// reward rows keep their native values while both the displayed and the
// committed courage include the pet bonus. Commit paths read this same table,
// so they must not apply the courage bonus a second time.
func (server *Server) applyAdventurePetCourageBonus(data *game.GameOverData, members []*connectionSession, battles ...*match.AdventureBattle) {
	if data == nil || len(data.Results) == 0 || len(members) == 0 {
		return
	}
	data.CodexAt = petCodexSettlementTime(data.CodexAt)
	data.AdventureBalanceBefore = make(map[uint16]int64, len(members))
	sessionByPlayer := make(map[uint16]*connectionSession, len(members))
	for _, member := range members {
		if member == nil || member.Profile.PlayerID == 0 {
			continue
		}
		sessionByPlayer[member.Profile.PlayerID] = member
	}
	var partyPercent, partyHumans, partyLow uint32
	if len(battles) > 0 && battles[0] != nil {
		humans, lowLevels := battles[0].ExperiencePartyRewardSnapshot()
		partyHumans, partyLow = humans, lowLevels
		partyPercent = adventurereward.PartyBonusPercent(humans, lowLevels)
	}
	var newbieBattle *match.AdventureBattle
	if len(battles) > 0 {
		newbieBattle = battles[0]
	}
	newbieCount := server.adventureNewbieCount(members, newbieBattle)
	marriageMembers := make([]*connectionSession, 0, len(sessionByPlayer))
	for _, result := range data.Results {
		member := sessionByPlayer[result.PlayerID]
		if member == nil || member.UIN == 0 {
			continue
		}
		if len(battles) > 0 && battles[0] != nil && !battles[0].OriginalRewardParticipant(result.PlayerID, member.UIN) {
			continue
		}
		marriageMembers = append(marriageMembers, member)
	}
	marriageBonuses := server.adventureMarriageExperienceBonuses(marriageMembers)
	for index := range data.Results {
		result := &data.Results[index]
		member, ok := sessionByPlayer[result.PlayerID]
		if !ok {
			continue
		}
		data.AdventureBalanceBefore[result.PlayerID] = server.progressionPreviewGameInfo(member).ExtPoint
		base := result.TotalFieldScore()
		equipmentPercent := server.equipmentRewardPercent(member.Profile, member.selectedRoleID(), itemeffect.KindCouragePercent, itemeffect.TriggerAdventureSettlement)
		equipmentBase := addEquipmentRewardPercent(base, equipmentPercent)
		itemIDs, petID, petTypeID, err := server.carriedPetEffectItemIDs(member)
		effects := petRewardEffects{BaseValue: equipmentBase, FinalValue: equipmentBase}
		if err != nil {
			server.log(logEvent{
				Level: "warn", Event: "adventure_pet_courage_bonus_lookup_failed",
				ConnectionID: member.connectionID, AccountID: fmt.Sprint(member.UIN),
				ErrorContext: err.Error(),
			})
		} else {
			// Historical seed and award both use the equipment-adjusted base.
			effects = server.applyPetRewardEffectsForType(member, itemIDs, petID, petTypeID, "勇气", equipmentBase, 0)
		}
		rewardProfile, identityErr := server.effectivePublicProfile(context.Background(), member.UIN, member.Profile, time.Now())
		if identityErr != nil {
			server.log(logEvent{Level: "warn", Event: "adventure_timed_identity_lookup_failed", ConnectionID: member.connectionID, AccountID: fmt.Sprint(member.UIN), ErrorContext: identityErr.Error()})
			rewardProfile = member.Profile
		}
		codexBonuses, codexErr := server.sessionPetCodexBonuses(member, data.CodexAt)
		if codexErr != nil {
			server.log(logEvent{Level: "warn", Event: "adventure_pet_codex_lookup_failed", ConnectionID: member.connectionID, AccountID: fmt.Sprint(member.UIN), ErrorContext: codexErr.Error()})
		}
		// Fixed pet, learned skills, codex and a triggered double share the
		// equipment-adjusted base; the original chance seed stays unchanged.
		effects.CodexBasisPoints = codexBonuses["勇气"]
		effects = finalizePetRewardEffects(effects)
		var contestPercent uint32
		if server.playerStore != nil {
			if percent, err := server.playerStore.ContestCourageBonus(context.Background(), member.UIN, time.Now()); err == nil {
				contestPercent = percent
			} else {
				server.log(logEvent{Level: "error", Event: "contest_bonus_lookup_failed", AccountID: fmt.Sprint(member.UIN), ErrorContext: err.Error()})
			}
		}
		memberPartyPercent := partyPercent
		var highestDamage, highestDamageKnown bool
		var contributionDamage, contributionTotal uint64
		var contributionKnown bool
		if len(battles) > 0 && battles[0] != nil {
			contributionDamage, contributionTotal, contributionKnown = battles[0].AdventureContribution(member.Profile.PlayerID, member.UIN)
			if !contributionKnown {
				highestDamage, highestDamageKnown = battles[0].HighestAdventureDamage(member.Profile.PlayerID, member.UIN)
				if highestDamageKnown {
					memberPartyPercent = adventurereward.MentoringAndDamageBonusPercent(partyHumans, partyLow, &highestDamage)
				}
			}
		}
		if len(battles) == 0 || battles[0] == nil || !battles[0].OriginalRewardParticipant(member.Profile.PlayerID, member.UIN) {
			memberPartyPercent = 0
		}
		// New positive party bonuses must not enlarge a legacy negative award.
		// Existing equipment, pet, codex and account penalty bases stay intact.
		if (memberPartyPercent != 0 || contributionKnown) && result.Result == game.GameResultWin && server.config.adventureExperiencePenaltiesEnabled() {
			battle := battles[0]
			if battle.ClearTimeViolated() || match.AdventureExperiencePenaltyMultiplier(battle.ElapsedMilliseconds()) != 0 || match.AdventureCouragePenaltyMultiplier(battle.ShortestCompletedStageMilliseconds()) != 0 {
				memberPartyPercent = 0
				contributionKnown = false
			}
		}
		accountFinal := server.applyAdventureAccountRewardMultipliers(rewardProfile, effects.FinalValue, data.CodexAt)
		// Adventure marriage courage is a tenth of the historical percentage,
		// carried in basis points so 75% becomes the exact 750bp (7.5%) award.
		accountFinal = addAdventureMarriageExperienceBasisPoints(accountFinal, marriageBonuses[member.UIN])
		accountFinal = applyStaffFinalRewardBonus(rewardProfile.Identity, accountFinal)
		// The weekly role bonus is active only in a room with at least two
		// actual newbie participants. Salary, colour and guardian powers are
		// independent of this room condition.
		if newbieCount >= 2 {
			accountFinal = applyNewbieRoleRewardBonus(game.NewbieRole(rewardProfile.NewbieRole), accountFinal)
		}
		accountFinal = addEquipmentRewardPercent(accountFinal, contestPercent)
		accountFinal = addEquipmentRewardPercent(accountFinal, memberPartyPercent)
		if contributionKnown {
			// The tier is deliberately not applied here: the display policy and
			// the durable projection both apply it after the route/time,
			// low-balance and active-item multipliers. Keep the frozen evidence
			// in this log so the later final tier can be audited.
			percent, _ := adventurereward.ContributionPercent(contributionDamage, contributionTotal)
			server.log(logEvent{Level: "debug", Event: "adventure_contribution_reward", AccountID: fmt.Sprint(member.UIN),
				Result: fmt.Sprintf("credited_%d_total_%d_percent_%d_deferred_to_final_settlement_experience_before_%d", contributionDamage, contributionTotal, percent, data.AdventureBalanceBefore[result.PlayerID])})
		}
		if accountFinal == base {
			continue
		}
		if accountFinal > base {
			// Display mapping (matches the settlement panel's two visible
			// rows): 杀敌得分 = base courage, 奖励得分 = the pet + account
			// bonus portion. The table total then equals the committed
			// experience exactly, so what the player sees is what they get.
			for index := range result.Fields {
				if index != game.GameResultKillFieldIndex && index != game.GameResultRewardFieldIndex {
					result.Fields[index].Score = 0
				}
			}
			result.Fields[game.GameResultKillFieldIndex].Score = base
			result.Fields[game.GameResultRewardFieldIndex].Score = accountFinal - base
			server.log(logEvent{
				Level: "info", Event: "adventure_pet_reward_effects", ConnectionID: member.connectionID,
				AccountID: fmt.Sprint(member.UIN),
				Result:    fmt.Sprintf("courage_base_%d_equipment_percent_%d_pet_percent_%d_codex_bp_%d_contest_percent_%d_marriage_bp_%d_party_percent_%d_highest_damage_known_%t_highest_%t_double_chance_%d_double_applied_%t_final_%d_projected_into_settlement_total", base, equipmentPercent, effects.Percent, effects.CodexBasisPoints, contestPercent, marriageBonuses[member.UIN], memberPartyPercent, highestDamageKnown, highestDamage, effects.DoubleChance, effects.DoubleApplied, accountFinal),
			})
			continue
		}
		// Negative talent totals (e.g. 勇气之光-100%) scale the whole result
		// table down to the reduced value so the displayed rows and the
		// committed experience both honour the malus.
		scaleGameResultFieldsToTotal(result, accountFinal)
		server.log(logEvent{
			Level: "info", Event: "adventure_pet_reward_effects", ConnectionID: member.connectionID,
			AccountID: fmt.Sprint(member.UIN),
			Result:    fmt.Sprintf("courage_base_%d_equipment_percent_%d_pet_percent_%d_codex_bp_%d_contest_percent_%d_marriage_bp_%d_party_percent_%d_highest_damage_known_%t_highest_%t_final_%d_scaled_down_into_settlement_total", base, equipmentPercent, effects.Percent, effects.CodexBasisPoints, contestPercent, marriageBonuses[member.UIN], memberPartyPercent, highestDamageKnown, highestDamage, accountFinal),
		})
	}
}

// scaleGameResultFieldsToTotal rescales a result table's field scores so
// their sum equals target (up or down). Rescaling is proportional, and the
// last non-zero field absorbs the rounding remainder so the total is exact.
func scaleGameResultFieldsToTotal(result *game.GameResultData, target uint32) {
	total := result.TotalFieldScore()
	if total == 0 || total == target {
		return
	}
	lastNonZero := -1
	for index := range result.Fields {
		if result.Fields[index].Score != 0 {
			lastNonZero = index
		}
	}
	if lastNonZero < 0 {
		return
	}
	var others uint64
	for index := range result.Fields {
		if index == lastNonZero {
			continue
		}
		field := &result.Fields[index]
		if field.Score == 0 {
			continue
		}
		scaled := uint64(field.Score) * uint64(target) / uint64(total)
		if scaled > math.MaxUint32 {
			scaled = math.MaxUint32
		}
		field.Score = uint32(scaled)
		others += uint64(scaled)
	}
	remainder := uint64(target)
	if remainder > others {
		remainder -= others
	} else {
		remainder = 0
	}
	result.Fields[lastNonZero].Score = uint32(remainder)
}

func validateCompetitiveGameOver(data game.GameOverData, battle *match.CompetitiveBattle) error {
	if battle == nil {
		return fmt.Errorf("competitive battle is nil")
	}
	participants := battle.Participants()
	if len(data.Results) != len(participants) {
		return fmt.Errorf("competitive GAME_OVER has %d results for %d participants", len(data.Results), len(participants))
	}
	for _, participant := range participants {
		if _, err := competitiveSettlementForPlayer(data, participant.PlayerID); err != nil {
			return err
		}
	}
	return nil
}

// normalizeCompetitiveNoWinnerDraw applies the ordinary opposed-team timeout
// rule. A native rule may emit a result table with no winner when its clock
// expires; in that case every participant drew, regardless of which neutral
// animation code an old rule object placed in individual rows. Cooperative
// Boss uploads are excluded: early timeouts wait for the authoritative server
// draw in handleMatchGameOver, while actual team elimination remains a loss.
func normalizeCompetitiveNoWinnerDraw(data *game.GameOverData, battle *match.CompetitiveBattle) bool {
	if data == nil || battle == nil || battle.IsCooperative() {
		return false
	}
	for _, result := range data.Results {
		if result.Result == game.GameResultWin {
			return false
		}
	}
	changed := false
	for index := range data.Results {
		if data.Results[index].Result != game.GameResultDraw {
			data.Results[index].Result = game.GameResultDraw
			changed = true
		}
	}
	return changed
}

// normalizeCompetitiveTeamOutcome separates a participant's eliminated/alive
// state from the final team outcome. Native rule objects can report an already
// eliminated teammate as a loss even when another member of the same colour
// wins the round. The server-owned room teams are authoritative: once exactly
// one team has a winning row, every participant on that team wins.
// Cooperative Boss rounds use the same rule with one effective team.
func normalizeCompetitiveTeamOutcome(data *game.GameOverData, battle *match.CompetitiveBattle) (bool, error) {
	if data == nil || battle == nil {
		return false, nil
	}
	participants := battle.Participants()
	teamByPlayer := make(map[uint16]byte, len(participants))
	for _, participant := range participants {
		teamByPlayer[participant.PlayerID] = participant.TeamID
	}
	winnerTeams := make(map[byte]struct{})
	for _, result := range data.Results {
		teamID, exists := teamByPlayer[result.PlayerID]
		if !exists {
			return false, fmt.Errorf("competitive GAME_OVER contains unknown player %d", result.PlayerID)
		}
		if result.Result == game.GameResultWin {
			winnerTeams[teamID] = struct{}{}
		}
	}
	if len(winnerTeams) == 0 {
		return false, nil
	}
	if len(winnerTeams) != 1 {
		return false, fmt.Errorf("competitive GAME_OVER names %d winning teams", len(winnerTeams))
	}
	var winnerTeam byte
	for teamID := range winnerTeams {
		winnerTeam = teamID
	}
	changed := false
	for index := range data.Results {
		outcome := game.GameResultLoss
		if teamByPlayer[data.Results[index].PlayerID] == winnerTeam {
			outcome = game.GameResultWin
		}
		if data.Results[index].Result != outcome {
			data.Results[index].Result = outcome
			changed = true
		}
	}
	return changed, nil
}

// normalizeAdventureTeamOutcome applies the cooperative final-stage rule to a
// client-originated GAME_OVER. Only participants still carried by the current
// stage are changed: a player settled out before a stage transition keeps that
// earlier loss, while a teammate who died during the final stage shares the
// surviving team's victory.
func normalizeAdventureTeamOutcome(data *game.GameOverData, battle *match.AdventureBattle) (bool, error) {
	if data == nil || battle == nil {
		return false, nil
	}
	participants := battle.Participants()
	active := make(map[uint16]struct{}, len(participants))
	for _, participant := range participants {
		active[participant.PlayerID] = struct{}{}
	}
	results := make(map[uint16]int, len(data.Results))
	teamWon := false
	for index, result := range data.Results {
		if _, exists := active[result.PlayerID]; !exists {
			continue
		}
		if _, duplicate := results[result.PlayerID]; duplicate {
			return false, fmt.Errorf("adventure GAME_OVER has duplicate result for player %d", result.PlayerID)
		}
		results[result.PlayerID] = index
		teamWon = teamWon || result.Result == game.GameResultWin
	}
	for playerID := range active {
		if _, exists := results[playerID]; !exists {
			return false, fmt.Errorf("adventure GAME_OVER has no result for active player %d", playerID)
		}
	}
	if !teamWon {
		return false, nil
	}
	changed := false
	for playerID, index := range results {
		if _, exists := active[playerID]; exists && data.Results[index].Result != game.GameResultWin {
			data.Results[index].Result = game.GameResultWin
			changed = true
		}
	}
	return changed, nil
}

func adventureSettlementForPlayer(data game.GameOverData, playerID uint16) (adventureSettlementCommit, error) {
	if data.GameMode != game.SettlementGameModeAdventure {
		return adventureSettlementCommit{}, fmt.Errorf("adventure settlement has game mode %d", data.GameMode)
	}
	var found *game.GameResultData
	for index := range data.Results {
		if data.Results[index].PlayerID != playerID {
			continue
		}
		if found != nil {
			return adventureSettlementCommit{}, fmt.Errorf("NOTIFY_GAME_OVER has duplicate result for player %d", playerID)
		}
		found = &data.Results[index]
	}
	if found == nil {
		return adventureSettlementCommit{}, fmt.Errorf("NOTIFY_GAME_OVER has no result for player %d", playerID)
	}
	switch found.Result {
	case game.GameResultLoss, game.GameResultWin:
	default:
		return adventureSettlementCommit{}, fmt.Errorf("NOTIFY_GAME_OVER player %d has unsupported result %d", playerID, found.Result)
	}
	return adventureSettlementCommit{
		CodexAt: data.CodexAt,
		Result:  found.Result, AdventurePoints: found.TotalFieldScore(),
		OutcomeMultiplierPercent: adventureOutcomeMultiplierPercent(found.Result),
	}, nil
}

func attachAdventureCollectedItems(battle *match.AdventureBattle, playerID uint16, settlement *adventureSettlementCommit) error {
	if settlement == nil {
		return fmt.Errorf("adventure settlement is nil")
	}
	items, err := battle.CollectedItems(playerID)
	if err != nil {
		return err
	}
	settlement.CollectedItems = items
	return nil
}
