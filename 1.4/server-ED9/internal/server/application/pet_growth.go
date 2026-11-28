package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type petRound struct {
	gameID, petID uint32
	started       time.Time
	interval      time.Duration
	thresholds    []uint32
}

type petCareClock struct {
	token string
	last  time.Time
}

// PetRoundSettlement is filled only for a completed room, not a departure,
// practice round, or chat reward. ElapsedMS is an optional server battle cap.
type PetRoundSettlement struct {
	MatchTasks *persistence.MatchTaskPlan
	snapshot   *petRound
	snapshotAt time.Time
	// Set only from the application settlement's server-classified outcome.
	// A short round can earn mood even when it cannot earn pet experience.
	victoryMood       bool
	GameID, ElapsedMS uint32
	// Non-nil also represents an explicit zero eligible duration.
	ObservableElapsedMS *uint32
	// RewardEventID is the current stage's server-assigned ID. Unlike GameID,
	// it changes when an adventure proceeds to the next stage.
	RewardEventID uint32
	// Raw server-classified collected quantities. Fixed pet/codex percentages
	// and the frozen proc are resolved together by the durable fraction ledger.
	CodexMaterials  map[uint32]uint32
	MaterialEffects map[uint32]persistence.PetRewardBonus
	IntimacyEffect  persistence.PetRewardBonus
	MarriageBase    uint32
	// Server-owned first settlement projection time, shared by all five codex
	// rewards even when socket delivery or persistence crosses Beijing midnight.
	CodexAt time.Time
	// RoomClaim is set only by a room-wide terminal (never a departure or
	// activity). It rides this per-account structure so every existing
	// SaveMatchProfiles... variant writes the same-transaction credential.
	RoomClaim *persistence.RoomSettlementClaim
	// NewbieAward is the exact server-computed point entitlement of this
	// account. It is committed with the final reward transaction.
	NewbieAward *persistence.NewbiePointAward
}

// Capture the immutable clock before a participant can leave or start another
// round. No database read or account lock is needed for this sync.Map value.
func (service *PlayerService) SnapshotPetRound(uin uint32, requested PetRoundSettlement) PetRoundSettlement {
	requested.snapshotAt = time.Now()
	if value, ok := service.petRounds.Load(uin); ok {
		round := value.(petRound)
		if round.gameID == requested.GameID {
			requested.snapshot = &round
		}
	}
	return requested
}

func (round PetRoundSettlement) WithClockFrom(captured PetRoundSettlement) PetRoundSettlement {
	round.snapshot, round.snapshotAt = captured.snapshot, captured.snapshotAt
	return round
}

func (service *PlayerService) CancelPetRound(uin uint32) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	service.petRounds.Delete(uin)
}

func (service *PlayerService) StartPetRound(ctx context.Context, uin, gameID uint32, now time.Time, thresholds []uint32, seconds uint32) error {
	if uin == 0 || gameID == 0 || len(thresholds) < 2 {
		return nil
	}
	unlock := service.lockPlayer(uin)
	defer unlock()
	if value, ok := service.petRounds.Load(uin); ok && value.(petRound).gameID == gameID {
		return nil
	}
	service.petRounds.Delete(uin)
	pets, err := service.repository.ListPets(ctx, uin)
	if err != nil {
		return err
	}
	if seconds == 0 {
		seconds = 10
	}
	for _, pet := range pets {
		if pet.PetState == game.PetStateActive {
			service.petRounds.Store(uin, petRound{gameID: gameID, petID: pet.PetID, started: now, interval: time.Duration(seconds) * time.Second, thresholds: append([]uint32(nil), thresholds...)})
			break
		}
	}
	return nil
}

// Called with all participating account locks held by the settlement service.
func (service *PlayerService) saveSettlementPetsLocked(ctx context.Context, profiles map[uint32]game.PlayerProfile, rounds map[uint32]PetRoundSettlement, baseRankings map[uint32]persistence.BaseRankingChange, adventureRewards ...[]persistence.AdventureReward) error {
	return service.saveSettlementPetsWithExperienceLocked(ctx, profiles, rounds, baseRankings, nil, nil, nil, nil, nil, adventureRewards...)
}

func (service *PlayerService) saveSettlementPetsWithExperienceLocked(ctx context.Context, profiles map[uint32]game.PlayerProfile, rounds map[uint32]PetRoundSettlement, baseRankings map[uint32]persistence.BaseRankingChange, experienceAwards map[uint32]persistence.CompetitiveExperienceAward, expectedRevisions map[uint32]uint64, committedExperience map[uint32]uint32, moneyAwards map[uint32]persistence.MoneyAward, committedMoney map[uint32]persistence.MoneyCredit, adventureRewards ...[]persistence.AdventureReward) error {
	growth := make(map[uint32]persistence.PetGrowth)
	now := time.Now()
	for uin, requested := range rounds {
		growth[uin] = persistence.PetGrowth{MatchTasks: requested.MatchTasks, CodexMaterials: requested.CodexMaterials, MaterialEffects: requested.MaterialEffects, IntimacyEffect: requested.IntimacyEffect, MarriageBase: requested.MarriageBase, CodexAt: requested.CodexAt, RoomClaim: requested.RoomClaim, NewbieAward: requested.NewbieAward}
		value, ok := service.petRounds.Load(uin)
		at := now
		if !requested.snapshotAt.IsZero() {
			at = requested.snapshotAt
			ok = requested.snapshot != nil
			if ok {
				value = *requested.snapshot
			}
		}
		if !ok || requested.GameID == 0 {
			continue
		}
		round := value.(petRound)
		if round.gameID != requested.GameID {
			continue
		}
		if requested.victoryMood {
			entry := growth[uin]
			entry.PetID, entry.VictoryMood = round.petID, true
			growth[uin] = entry
		}
		elapsed := at.Sub(round.started)
		if requested.ElapsedMS != 0 && time.Duration(requested.ElapsedMS)*time.Millisecond < elapsed {
			elapsed = time.Duration(requested.ElapsedMS) * time.Millisecond
		}
		if elapsed <= 30*time.Second {
			continue
		}
		// Keep the existing short-round rule on actual match duration. After
		// that gate, credit only the observable portions, including recovery.
		if requested.ObservableElapsedMS != nil && time.Duration(*requested.ObservableElapsedMS)*time.Millisecond < elapsed {
			elapsed = time.Duration(*requested.ObservableElapsedMS) * time.Millisecond
		}
		xp := uint64(elapsed / round.interval)
		if xp > uint64(^uint32(0)) {
			xp = uint64(^uint32(0))
		}
		entry := growth[uin]
		entry.PetID, entry.Experience, entry.Thresholds = round.petID, uint32(xp), round.thresholds
		growth[uin] = entry
	}
	repository, ok := service.repository.(interface {
		SaveMatchProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, map[uint32]uint32, string, ...map[uint32]persistence.BaseRankingChange) error
	})
	if !ok {
		return fmt.Errorf("repository does not support event-keyed atomic match settlement")
	}
	stageIDs := make(map[uint32]uint32, len(rounds))
	for uin, round := range rounds {
		stageIDs[uin] = round.RewardEventID
		if stageIDs[uin] == 0 {
			stageIDs[uin] = round.GameID
		}
	}
	var err error
	if len(moneyAwards) != 0 {
		repo, ok := service.repository.(interface {
			SaveMoneyMatchProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, map[uint32]uint32, string, []persistence.AdventureReward, map[uint32]persistence.BaseRankingChange, map[uint32]persistence.CompetitiveExperienceAward, map[uint32]uint64, map[uint32]persistence.MoneyAward) (map[uint32]uint32, map[uint32]persistence.MoneyCredit, error)
		})
		if !ok {
			return fmt.Errorf("repository does not support atomic money settlement")
		}
		var rewards []persistence.AdventureReward
		if len(adventureRewards) != 0 {
			rewards = adventureRewards[0]
		}
		var xp map[uint32]uint32
		var credits map[uint32]persistence.MoneyCredit
		xp, credits, err = repo.SaveMoneyMatchProfilesWithPetGrowth(ctx, profiles, growth, stageIDs, service.rewardRunNonce, rewards, baseRankings, experienceAwards, expectedRevisions, moneyAwards)
		if err == nil {
			for u, v := range xp {
				committedExperience[u] = v
			}
			for u, v := range credits {
				committedMoney[u] = v
			}
		}
	} else if len(adventureRewards) != 0 && len(adventureRewards[0]) != 0 {
		adventureRepository, supported := service.repository.(interface {
			SaveAdventureMatchProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, map[uint32]uint32, string, []persistence.AdventureReward, ...map[uint32]persistence.BaseRankingChange) error
		})
		if !supported {
			return fmt.Errorf("repository does not support atomic adventure reward settlement")
		}
		err = adventureRepository.SaveAdventureMatchProfilesWithPetGrowth(ctx, profiles, growth, stageIDs, service.rewardRunNonce, adventureRewards[0], baseRankings)
	} else if len(experienceAwards) != 0 {
		experienceRepository, supported := service.repository.(interface {
			SaveCompetitiveMatchProfilesWithPetGrowth(context.Context, map[uint32]game.PlayerProfile, map[uint32]persistence.PetGrowth, map[uint32]uint32, string, map[uint32]persistence.CompetitiveExperienceAward, map[uint32]uint64, ...map[uint32]persistence.BaseRankingChange) (map[uint32]uint32, error)
		})
		if !supported {
			return fmt.Errorf("repository does not support atomic competitive experience buckets")
		}
		var applied map[uint32]uint32
		applied, err = experienceRepository.SaveCompetitiveMatchProfilesWithPetGrowth(ctx, profiles, growth, stageIDs, service.rewardRunNonce, experienceAwards, expectedRevisions, baseRankings)
		if err == nil {
			for uin, points := range applied {
				committedExperience[uin] = points
			}
		}
	} else {
		err = repository.SaveMatchProfilesWithPetGrowth(ctx, profiles, growth, stageIDs, service.rewardRunNonce, baseRankings)
	}
	if err == nil || errors.Is(err, persistence.ErrMatchSettlementAlreadyApplied) {
		for uin, requested := range rounds {
			if value, ok := service.petRounds.Load(uin); ok && value.(petRound).gameID == requested.GameID {
				service.petRounds.Delete(uin)
			}
		}
	}
	return err
}

func (service *PlayerService) flushPetCareLocked(ctx context.Context, uin uint32, now time.Time) (bool, error) {
	value, ok := service.petCare.Load(uin)
	if !ok {
		return false, nil
	}
	clock := value.(petCareClock)
	elapsed := now.Sub(clock.last).Milliseconds()
	if elapsed <= 0 {
		return false, nil
	}
	repository, ok := service.repository.(interface {
		AdvanceActivePetCare(context.Context, uint32, int64) (bool, error)
	})
	if !ok {
		return false, fmt.Errorf("repository does not support pet care")
	}
	changed, err := repository.AdvanceActivePetCare(ctx, uin, elapsed)
	if err == nil {
		clock.last = clock.last.Add(time.Duration(elapsed) * time.Millisecond)
		service.petCare.Store(uin, clock)
	}
	return changed, err
}

// Primary connections only. Auxiliary shop sockets must not advance time.
func (service *PlayerService) TickPetCare(ctx context.Context, uin uint32, token string, now time.Time) (bool, error) {
	unlock := service.lockPlayer(uin)
	defer unlock()
	value, ok := service.petCare.Load(uin)
	if !ok || value.(petCareClock).token != token {
		service.petCare.Store(uin, petCareClock{token: token, last: now})
		return false, nil
	}
	return service.flushPetCareLocked(ctx, uin, now)
}

func (service *PlayerService) StopPetCare(ctx context.Context, uin uint32, token string, now time.Time) error {
	unlock := service.lockPlayer(uin)
	defer unlock()
	value, ok := service.petCare.Load(uin)
	if !ok || value.(petCareClock).token != token {
		return nil
	}
	_, err := service.flushPetCareLocked(ctx, uin, now)
	service.petCare.Delete(uin)
	service.petRounds.Delete(uin)
	return err
}
