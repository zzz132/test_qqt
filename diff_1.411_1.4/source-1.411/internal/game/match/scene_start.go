package match

import "time"

// ConfirmSceneStart excludes the bounded loading barrier from elapsed reward
// checks and timeouts. Only the initial start may move the clock; replays and
// later adventure stages never reset an already running match.
func (b *CompetitiveBattle) ConfirmSceneStart(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.sceneStartConfirmed && !b.concluded && !now.Before(b.startedAt) {
		b.startedAt, b.sceneStartConfirmed = now, true
	}
}

func (b *AdventureBattle) ConfirmSceneStart(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.sceneStartConfirmed && !b.concluded && b.stageClockGeneration == 1 && !now.Before(b.startedAt) {
		b.startedAt, b.stageStartedAt, b.sceneStartConfirmed = now, now, true
	}
}
