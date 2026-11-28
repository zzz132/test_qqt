package match

import "qqtang/internal/game/adventurereward"

// AdventureContributionTier binds one sealed reward tier to its original account.
type AdventureContributionTier struct {
	UIN uint32
	adventurereward.ContributionSnapshot
}

// AdventureContributionSnapshots freezes the sealed end evidence of every
// original participant that has a bound account, keyed by PlayerID for the
// settlement panel. Unavailable evidence is omitted so the original award is
// displayed and committed unchanged.
func (b *AdventureBattle) AdventureContributionSnapshots() map[uint16]AdventureContributionTier {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	snapshots := make(map[uint16]AdventureContributionTier, len(b.initialRewardParticipants))
	for player, uin := range b.initialRewardParticipants {
		damage, total, known := b.adventureContributionLocked(player, uin)
		if !known {
			continue
		}
		snapshots[player] = AdventureContributionTier{
			UIN: uin, ContributionSnapshot: adventurereward.ContributionSnapshotFor(damage, total),
		}
	}
	return snapshots
}

// AdventureContributionsByUIN freezes every original participant whose sealed
// v2 evidence is available. It is used for departed escrow rows at the final
// settlement, so their final ledger tier comes from the same end evidence as
// the connected members. Missing evidence is omitted and keeps the legacy
// award; it is never treated as measured zero damage.
func (b *AdventureBattle) AdventureContributionsByUIN() map[uint32]adventurereward.ContributionSnapshot {
	tiers := b.AdventureContributionSnapshots()
	if len(tiers) == 0 {
		return nil
	}
	snapshots := make(map[uint32]adventurereward.ContributionSnapshot, len(tiers))
	for _, tier := range tiers {
		snapshots[tier.UIN] = tier.ContributionSnapshot
	}
	return snapshots
}
