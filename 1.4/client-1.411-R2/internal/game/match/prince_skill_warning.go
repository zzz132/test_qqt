package match

import (
	"time"

	"qqtang/internal/protocol/game"
)

const princeSkillWarningLead = 3 * time.Second

// pollPrinceSkillWarning reports changes to the scheduled deadline. An HP
// transition replaces next, so the old countdown is cancelled before a new one.
func pollPrinceSkillWarning(events []game.NPCUseSkillEvent, sent *time.Time, now, next, start time.Time, startTick uint32, index uint16) []game.NPCUseSkillEvent {
	if !sent.IsZero() && !sent.Equal(next) {
		events = append(events, game.NPCUseSkillEvent{
			Time: startTick + uint32(sent.Sub(start)/time.Millisecond), SkillID: game.PrinceSkillCancelBase + index,
		})
		*sent = time.Time{}
	}
	if sent.IsZero() && now.Before(next) && !now.Add(princeSkillWarningLead).Before(next) {
		events = append(events, game.NPCUseSkillEvent{
			Time: startTick + uint32(next.Sub(start)/time.Millisecond), SkillID: game.PrinceSkillWarnBase + index,
		})
		*sent = next
	}
	return events
}
