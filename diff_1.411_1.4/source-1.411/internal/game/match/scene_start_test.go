package match

import (
	"testing"
	"time"
)

func TestSceneStartConfirmationExcludesLoadingAndCannotRestart(t *testing.T) {
	b := petrifyFixture(t, "great_nian")
	start := b.startedAt.Add(10 * time.Second)
	b.ConfirmSceneStart(start)
	b.ConfirmSceneStart(start.Add(time.Second))
	if b.startedAt != start {
		t.Fatal("competitive start replay reset clock")
	}
	a := &AdventureBattle{startedAt: start.Add(-10 * time.Second), stageStartedAt: start.Add(-10 * time.Second), stageClockGeneration: 1}
	a.ConfirmSceneStart(start)
	_, deadline := a.StageClock()
	a.ConfirmSceneStart(start.Add(time.Second))
	if a.startedAt != start || a.stageStartedAt != start || deadline != start.Add(AdventureTimeLimit) {
		t.Fatal("adventure loading leaked into deadline")
	}
	late := &AdventureBattle{startedAt: start, stageStartedAt: start.Add(time.Minute), stageClockGeneration: 2}
	late.ConfirmSceneStart(start.Add(2 * time.Minute))
	if late.stageStartedAt != start.Add(time.Minute) {
		t.Fatal("later stage clock was reset")
	}
}
