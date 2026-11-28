package probe

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"math"
	"strings"
	"time"

	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const (
	antiKickCardItemID       = uint16(100)
	ordinaryPigPetCardItemID = uint16(28007)
)

type competitivePointEffects struct {
	RewardIdentity      uint32 // same authoritative identity used by account math
	WorkbookReward      *workbookExperienceReward
	BossExperienceAward *persistence.CompetitiveExperienceAward
	BasePoints          uint32 // Original GM-scaled base; also the stable pet-roll seed input.
	DailyPointsCapped   bool   // Daily allowance clipped the base, not a rate/round/lifetime limit.
	BaseAllowance       uint32 // Granted base after divisor, round cap and daily allowance.
	EquipmentPercent    uint32
	WinMultiplier       uint32
	PetPercent          int32
	CodexBasisPoints    uint32
	PetDoubleChance     uint32
	PetDoubleApplied    bool
	ScenePoints         uint32
	FinalPoints         uint32
}

const vipCardItemID uint16 = 121

func profileOwnsActiveItem(profile game.PlayerProfile, itemID uint16) bool {
	return profileOwnsActiveItemAt(profile, itemID, time.Now())
}

func profileOwnsActiveItemAt(profile game.PlayerProfile, itemID uint16, now time.Time) bool {
	for _, item := range profile.Inventory {
		if item.ItemID == itemID && item.ActiveAt(now) {
			return true
		}
	}
	return false
}

func profileOwnsActiveUncollectedItem(profile game.PlayerProfile, itemID uint16) bool {
	now := time.Now()
	for _, item := range profile.Inventory {
		if item.ItemID == itemID && item.ActiveAt(now) && item.ItemStatus != game.ItemStatusCollected {
			return true
		}
	}
	return false
}

type petRewardEffects struct {
	BaseValue        uint32
	Percent          int32
	DoubleChance     uint32
	DoubleApplied    bool
	FinalValue       uint32
	CodexBasisPoints uint32
	// Fixed settlement bonuses use the same original base as pet and codex.
	AdditionalBasisPoints int64
}

func (server *Server) profileHasKickProtection(profile game.PlayerProfile) bool {
	now := time.Now()
	for _, item := range profile.Inventory {
		if item.ItemID == antiKickCardItemID && item.ActiveAt(now) {
			return true
		}
	}
	return false
}

// applyCompetitiveItemPointEffects evaluates only deterministic account and
// equipped-item promises. Pet talents/skills are intentionally a separate
// phase because they require resolving the currently carried pet and seeded
// chance rolls. Unknown catalog rules never affect progression.
func (server *Server) applyCompetitiveItemPointEffects(profile game.PlayerProfile, roleID byte, result game.GameResultCode, base uint32) competitivePointEffects {
	effects := competitivePointEffects{BasePoints: base, WinMultiplier: 1, FinalPoints: base}
	if server == nil || server.itemEffectCatalog == nil || base == 0 {
		return effects
	}
	effects.EquipmentPercent = server.equipmentRewardPercent(profile, roleID, itemeffect.KindPointsPercent, itemeffect.TriggerCompetitiveSettlement)
	now := time.Now()
	for _, item := range profile.Inventory {
		if !item.ActiveAt(now) {
			continue
		}
		definition, ok := server.itemEffectCatalog.Lookup(uint32(item.ItemID))
		if !ok {
			continue
		}
		for _, rule := range definition.Rules {
			if rule.Trigger != itemeffect.TriggerCompetitiveSettlement {
				continue
			}
			switch rule.Kind {
			case itemeffect.KindPointsMultiplier:
				if result == game.GameResultWin && uint32(rule.Multiplier) > effects.WinMultiplier {
					effects.WinMultiplier = uint32(rule.Multiplier)
				}
			}
		}
	}
	return finalizeCompetitivePointEffects(effects)
}

func finalizeCompetitivePointEffects(effects competitivePointEffects) competitivePointEffects {
	// Keep the formal competitive additive group without changing the
	// shared adventure/pet helper's triggered-double semantics.
	base, _ := petplan.RewardWithRemainder(effects.BasePoints,
		(int64(effects.EquipmentPercent)+int64(effects.PetPercent))*100+int64(effects.CodexBasisPoints), false, 0)
	points := uint64(base) * uint64(effects.WinMultiplier)
	points = min(points, uint64(math.MaxUint32))
	if effects.PetDoubleApplied {
		points = min(points*2, uint64(math.MaxUint32))
	}
	effects.FinalPoints = uint32(points)
	return effects
}

func (server *Server) applyCompetitiveSessionRewardEffects(session *connectionSession, result game.GameResultCode, basePoints, baseMoney uint32) (competitivePointEffects, petRewardEffects, error) {
	effects, moneyEffects, _, err := server.competitiveSessionRewardEffectsWithProfile(session, result, basePoints, baseMoney)
	return effects, moneyEffects, err
}

// Retain the effective profile so settlement can apply exactly the same
// account multipliers after resolving its capped base allowance. The pet roll
// still uses the original base, independent of the daily allowance remaining.
func (server *Server) competitiveSessionRewardEffectsWithProfile(session *connectionSession, result game.GameResultCode, basePoints, baseMoney uint32, codexAt ...time.Time) (competitivePointEffects, petRewardEffects, game.PlayerProfile, error) {
	profile, identityErr := server.effectivePublicProfile(context.Background(), session.UIN, session.Profile, time.Now())
	if identityErr != nil {
		return competitivePointEffects{}, petRewardEffects{}, game.PlayerProfile{}, identityErr
	}
	effects := server.applyCompetitiveItemPointEffects(profile, session.selectedRoleID(), result, basePoints)
	moneyEffects := petRewardEffects{BaseValue: baseMoney, FinalValue: baseMoney}
	codexBonuses, codexErr := server.sessionPetCodexBonuses(session, codexAt...)
	if codexErr != nil {
		return competitivePointEffects{}, petRewardEffects{}, game.PlayerProfile{}, codexErr
	}
	effects.CodexBasisPoints = codexBonuses["积分"]
	itemIDs, petID, petTypeID, err := server.carriedPetEffectItemIDs(session)
	if err != nil {
		return competitivePointEffects{}, petRewardEffects{}, game.PlayerProfile{}, err
	}
	if petID != 0 {
		effects.PetPercent, effects.PetDoubleChance = server.petRewardBonusesForType(petTypeID, itemIDs, "积分")
		effects.PetDoubleApplied = petRewardChanceRoll(session.CurrentGameID, session.UIN, petID, basePoints, effects.PetDoubleChance, "积分", 0)
		moneyEffects = server.applyPetRewardEffectsForType(session, itemIDs, petID, petTypeID, "糖币", baseMoney, 0)
	}
	moneyEffects.CodexBasisPoints = codexBonuses["糖币"]
	moneyEffects = finalizePetRewardEffects(moneyEffects)
	final := finalizeCompetitivePointEffects(effects)
	final.RewardIdentity = profile.Identity
	final.FinalPoints = server.applyAccountRewardMultipliers(profile, final.FinalPoints)
	return final, moneyEffects, profile, nil
}

func (server *Server) sessionPetCodexBonuses(session *connectionSession, codexAt ...time.Time) (map[string]uint32, error) {
	if server == nil || server.playerStore == nil || session == nil || session.UIN == 0 {
		return nil, nil
	}
	var at time.Time
	if len(codexAt) != 0 {
		at = codexAt[0]
	}
	return server.playerStore.PetCodexBonusesAt(context.Background(), session.UIN, petCodexSettlementTime(at))
}

func addPetCodexBasisPoints(value, basisPoints uint32) uint32 {
	result := uint64(value) + uint64(value)*uint64(basisPoints)/petplan.CodexBonusDenominator
	if result > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(result)
}

// accountCalendarRewardMultiplier contains only the account promises shared
// by courage and points: VIP card ×2,
// ordinary 紫钻 ×1.3 and Friday..Sunday ×2. Staff accounts defer their
// diamond's 30 points to the final additive staff+diamond identity stage.
func accountCalendarRewardMultiplier(profile game.PlayerProfile, now time.Time) (uint64, uint64) {
	numerator, denominator := uint64(1), uint64(1)
	if profileOwnsActiveItemAt(profile, vipCardItemID, now) {
		numerator *= 2
	}
	if profile.Identity&uint32(game.IdentityPurpleDiamond) != 0 && game.StaffExperienceBonusPercent(profile.Identity) == 0 {
		numerator *= 13
		denominator *= 10
	}
	switch now.Weekday() {
	case time.Friday, time.Saturday, time.Sunday:
		numerator *= 2
	}
	return numerator, denominator
}

// applyAccountRewardMultipliers scales one award by the player's account and
// calendar bonuses.
func (server *Server) applyAccountRewardMultipliers(profile game.PlayerProfile, value uint32) uint32 {
	numerator, denominator := accountCalendarRewardMultiplier(profile, time.Now())
	if numerator == denominator || value == 0 {
		return value
	}
	scaled := uint64(value) * numerator / denominator
	if scaled > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(scaled)
}

func (server *Server) carriedPetEffectItemIDs(session *connectionSession) ([]uint16, uint32, uint32, error) {
	if session == nil || session.Profile.GameInfo.PetID == 0 || server.playerStore == nil || server.itemEffectCatalog == nil {
		return nil, 0, 0, nil
	}
	petID := session.Profile.GameInfo.PetID
	players, err := server.players()
	if err != nil {
		return nil, 0, 0, err
	}
	pets, err := players.ListPets(context.Background(), session.UIN)
	if err != nil {
		return nil, 0, 0, err
	}
	var carried *game.PetInfo
	for index := range pets {
		if pets[index].PetID == petID && pets[index].PetState == game.PetStateActive {
			carried = &pets[index]
			break
		}
	}
	if carried == nil {
		return nil, 0, 0, nil
	}
	itemIDs := make([]uint16, 0, 1+len(carried.Skills))
	if itemID := server.petCardID(carried.PetTypeID); itemID != 0 {
		itemIDs = append(itemIDs, itemID)
	}
	for _, skillID := range carried.Skills {
		if itemID := server.petSkillItemByID[skillID]; itemID != 0 {
			itemIDs = append(itemIDs, itemID)
		}
	}
	return itemIDs, carried.PetID, carried.PetTypeID, nil
}

func (server *Server) competitivePetPointBonuses(itemIDs []uint16) (percent int32, doubleChance uint32) {
	return server.petRewardBonuses(itemIDs, "积分")
}

func (server *Server) petRewardBonuses(itemIDs []uint16, target string) (percent int32, doubleChance uint32) {
	// 普通的小猪的“勇气之光-100%”是禁止获得勇气，而不是一个可被
	// 后续正向技能抵消的普通加减项。先做卡片级裁决，确保已学习的
	// 勇气技能、双倍概率以及账户倍率都不能把最终勇气重新抬到零以上。
	if target == "勇气" {
		for _, itemID := range itemIDs {
			if itemID == ordinaryPigPetCardItemID {
				return -100, 0
			}
		}
	}
	for _, itemID := range itemIDs {
		definition, ok := server.itemEffectCatalog.Lookup(uint32(itemID))
		if !ok {
			continue
		}
		for _, rule := range definition.Rules {
			prefix := target + ":"
			if rule.Kind != itemeffect.KindPetTalent || !strings.HasPrefix(rule.Target, prefix) {
				continue
			}
			switch strings.TrimPrefix(rule.Target, prefix) {
			case "deterministic_percent":
				percent += rule.Percent
			case "chance_double":
				doubleChance += uint32(rule.Chance)
			}
		}
	}
	if doubleChance > 100 {
		doubleChance = 100
	}
	return percent, doubleChance
}

func (server *Server) petRewardBonusesForType(petTypeID uint32, itemIDs []uint16, target string) (percent int32, doubleChance uint32) {
	pet, planned := petplan.ByPetType(petTypeID)
	if !planned && server.activityContent != nil {
		pet, planned = server.activityContent.PetPlan(petTypeID)
	}
	if !planned {
		return server.petRewardBonuses(itemIDs, target)
	}
	for _, talent := range pet.Talents {
		if talent.Target != target {
			continue
		}
		switch talent.Kind {
		case petplan.TalentLight:
			percent += int32(talent.Percent)
		case petplan.TalentShine:
			doubleChance += uint32(talent.Percent)
		}
	}
	// Learned skill books remain additive. The card's old client description is
	// intentionally skipped because the spreadsheet plan is authoritative for
	// these pets.
	cardItemID := server.petCardID(petTypeID)
	learnedItems := make([]uint16, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		if itemID != cardItemID {
			learnedItems = append(learnedItems, itemID)
		}
	}
	learnedPercent, learnedChance := server.petRewardBonuses(learnedItems, target)
	percent += learnedPercent
	doubleChance += learnedChance
	if doubleChance > 100 {
		doubleChance = 100
	}
	return percent, doubleChance
}

func (server *Server) applyPetRewardEffects(session *connectionSession, itemIDs []uint16, petID uint32, target string, base, salt uint32) petRewardEffects {
	return server.applyPetRewardEffectsForType(session, itemIDs, petID, 0, target, base, salt)
}

func (server *Server) applyPetRewardEffectsForType(session *connectionSession, itemIDs []uint16, petID, petTypeID uint32, target string, base, salt uint32) petRewardEffects {
	effects := petRewardEffects{BaseValue: base, FinalValue: base}
	if base == 0 || petID == 0 {
		return effects
	}
	effects.Percent, effects.DoubleChance = server.petRewardBonusesForType(petTypeID, itemIDs, target)
	effects.DoubleApplied = petRewardChanceRoll(session.CurrentGameID, session.UIN, petID, base, effects.DoubleChance, target, salt)
	return finalizePetRewardEffects(effects)
}

// Pet, skills, codex and a triggered double share the same unboosted base.
// A pet's explicit -100% prohibition wins over positive codex/account bonuses.
func finalizePetRewardEffects(effects petRewardEffects) petRewardEffects {
	if effects.Percent <= -100 {
		effects.FinalValue = 0
		return effects
	}
	effects.FinalValue, _ = petplan.RewardWithRemainder(effects.BaseValue, int64(effects.Percent)*100+int64(effects.CodexBasisPoints)+effects.AdditionalBasisPoints, effects.DoubleApplied, 0)
	return effects
}

// Capture the actual active pet, including learned skills, before persistence.
// The frozen proc belongs to this complete stage ID, not a worker's later pet.
func (server *Server) settlementPetIntimacy(session *connectionSession) (persistence.PetRewardBonus, error) {
	items, petID, petTypeID, err := server.carriedPetEffectItemIDs(session)
	if err != nil {
		return persistence.PetRewardBonus{}, err
	}
	if petID == 0 {
		return persistence.PetRewardBonus{Captured: true}, nil
	}
	percent, chance := server.petRewardBonusesForType(petTypeID, items, "亲密")
	return persistence.PetRewardBonus{Captured: true, BasisPoints: int64(percent) * 100, DoubleChance: chance,
		DoubleApplied: petRewardChanceRoll(settlementStageGameID(session), session.UIN, petID, 0, chance, "亲密", 0)}, nil
}

func petRewardChanceRoll(gameID, uin, petID, value, chance uint32, target string, salt uint32) bool {
	if chance == 0 {
		return false
	}
	if chance >= 100 {
		return true
	}
	var input [24]byte
	binary.BigEndian.PutUint32(input[0:4], gameID)
	binary.BigEndian.PutUint32(input[4:8], uin)
	binary.BigEndian.PutUint32(input[8:12], petID)
	binary.BigEndian.PutUint32(input[12:16], value)
	binary.BigEndian.PutUint32(input[16:20], chance)
	binary.BigEndian.PutUint32(input[20:24], salt)
	hash := fnv.New32a()
	_, _ = hash.Write(input[:])
	_, _ = hash.Write([]byte(target))
	return hash.Sum32()%100 < chance
}
