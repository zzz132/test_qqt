package mapdata

// FootballBossRoundDurationMS is the paired native/server deadline for the
// summoned Boss on soccer maps 701 and 702. Ordinary rule-2 matches retain
// their native four-minute limit.
const FootballBossRoundDurationMS uint32 = 270_000

// RoundDurationMS resolves the native rule contract plus an active map overlay.
// Zero means that the map has no registered competitive rule. Callers must use
// this deadline rather than GAME_BEGIN.GameTime, whose legacy value is also
// retained by native three-minute rules.
func (entry CompetitiveMap) RoundDurationMS(bossActive bool) uint32 {
	rule, ok := LookupCompetitiveRuleByNativeID(entry.NativeRule)
	if !ok {
		return 0
	}
	if bossActive && entry.NativeRule == 2 && (entry.ID == 701 || entry.ID == 702) {
		return FootballBossRoundDurationMS
	}
	return rule.RoundDurationMS
}
