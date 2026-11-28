package probe

import (
	"context"
	"errors"
	"fmt"
	"math"

	"qqtang/internal/server/persistence"
)

// Competitive marriage XP remains disabled, including a captured old award.
// Its helpers keep their historical names because the competitive settlement,
// Boss policy and their tests still call them; each is pinned to zero/identity,
// so the percent unit carried by those signatures is inert. Adventure courage
// below is a separate policy expressed only in basis points (1bp = 0.01%).
func marriageExperienceBonusPercent(level uint16) uint32 { return 0 }

func addMarriageExperienceBonus(points, percent uint32) uint32 { return points }

func (server *Server) marriageExperienceBonuses(members []*connectionSession) map[uint32]uint32 {
	return nil
}

// Restore the pre-48e18c4c adventure marriage promise at one tenth of its
// historical percentage: the original table was
// 0, 8, 10, 12, 15, 18, 21, 24, 28, 32, 36, 40, 48, 60, 75 percent.
// Keeping the values in basis points preserves the fraction exactly, so the
// level-14 award is 750bp (7.5%) rather than an integer-truncated 7%. The
// bonus multiplies the running courage award, never the final settlement
// total, and the competitive bonus above must stay disabled.
var adventureMarriageExperienceBasisPointTable = [...]uint32{
	0, 80, 100, 120, 150, 180, 210, 240, 280, 320, 360, 400, 480, 600, 750,
}

// adventureMarriageExperienceBasisPoints returns the level's tenth-scale
// courage bonus in basis points. Levels past the historical level-14 cap keep
// using the capped value.
func adventureMarriageExperienceBasisPoints(level uint16) uint32 {
	if int(level) >= len(adventureMarriageExperienceBasisPointTable) {
		level = uint16(len(adventureMarriageExperienceBasisPointTable) - 1)
	}
	return adventureMarriageExperienceBasisPointTable[level]
}

// addAdventureMarriageExperienceBasisPoints applies base + floor(base*bp/10000).
// The product is widened to uint64 so a maximum award with any table value
// cannot overflow, and the sum saturates at uint32 like the other reward paths.
func addAdventureMarriageExperienceBasisPoints(points, basisPoints uint32) uint32 {
	bonus := uint64(points) * uint64(basisPoints) / 10000
	return uint32(min(uint64(math.MaxUint32), uint64(points)+bonus))
}

// adventureMarriageExperienceBonuses resolves eligibility from the persistent
// marriage record plus the same-match participant list: both spouses must be
// present, and the stored relation must name the other participant as spouse.
func (server *Server) adventureMarriageExperienceBonuses(members []*connectionSession) map[uint32]uint32 {
	bonuses := make(map[uint32]uint32)
	if server == nil || server.playerStore == nil || len(members) < 2 {
		return bonuses
	}
	participants := make(map[uint32]struct{}, len(members))
	for _, member := range members {
		if member != nil && member.UIN != 0 {
			participants[member.UIN] = struct{}{}
		}
	}
	for uin := range participants {
		marriage, err := server.playerStore.LoadMarriage(context.Background(), uin)
		if err != nil {
			if !errors.Is(err, persistence.ErrMarriageNotFound) {
				server.log(logEvent{Level: "warn", Event: "adventure_marriage_experience_lookup_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
			}
			continue
		}
		if _, together := participants[marriage.SpouseUIN]; together && marriage.SpouseUIN != uin {
			bonuses[uin] = adventureMarriageExperienceBasisPoints(marriage.Level)
		}
	}
	return bonuses
}
