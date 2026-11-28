package probe

import (
	"context"
	"os"
	"qqtang/internal/game/activities"
	"testing"
	"time"
)

func TestActivityCarrierSourceSwitchesPreserveProgress(t *testing.T) {
	for _, source := range []string{activities.SourceCompetitive, activities.SourceBoss5, activities.SourceBossHigh} {
		t.Run(source, func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
			if err != nil {
				t.Fatal(err)
			}
			r := activities.DefaultCarrierRule()
			if source == activities.SourceCompetitive {
				r.CompetitiveEnabled = false
			} else {
				r.BossEnabled = false
			}
			cfg.Carrier = &r
			if _, err = f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "carrier-test"); err != nil {
				t.Fatal(err)
			}
			if got := f.drop(t, source); len(got) != 0 {
				t.Fatal("disabled source generated materials", got)
			}
			state := f.state(t, f.owner)
			if len(state.DailyCounts) != 0 {
				t.Fatal("configuration touched quota", state.DailyCounts)
			}
		})
	}
}

// Opt-in wall-clock acceptance test: production timer, no mocked clock.
func TestActivityCarrierReal120SecondTimer(t *testing.T) {
	if os.Getenv("QQT_TEST_CARRIER_REAL_TIMER") != "1" {
		t.Skip("set QQT_TEST_CARRIER_REAL_TIMER=1 for 122-second acceptance run")
	}
	f := newActivityProbeFixture(t, "")
	cfg, err := f.server.playerStore.GetActivityConfig(context.Background(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	// Historical configs (including their old 60..120 delay fields) must use
	// the new default. Fixture probability is 100% solely for deterministic QA.
	cfg.Carrier = nil
	for i := range cfg.DropSources {
		cfg.DropSources[i].DelayMinSeconds = 60
		cfg.DropSources[i].DelayMaxSeconds = 120
	}
	if _, err = f.server.playerStore.SaveActivityConfig(context.Background(), cfg, "carrier-timer-test"); err != nil {
		t.Fatal(err)
	}
	f.round.started = false
	start := time.Now()
	f.server.startActivityRound(f.owner.RoomID, f.round.matchID)
	f.server.startActivityRound(f.owner.RoomID, f.round.matchID) // duplicate begin
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var first time.Duration
	for now := range ticker.C {
		elapsed := now.Sub(start)
		f.round.mu.Lock()
		count := len(f.round.items)
		f.round.mu.Unlock()
		if elapsed < 120*time.Second && count != 0 {
			t.Fatalf("early drop at %s", elapsed)
		}
		if count != 0 {
			if count != 2 {
				t.Fatalf("duplicate or wrong quantity: %d", count)
			}
			if first == 0 {
				first = time.Since(start)
			}
		}
		if elapsed >= 122*time.Second {
			break
		}
	}
	if first < 120*time.Second || first > 122*time.Second {
		t.Fatalf("expected one dispatch after 120 seconds, got %s", first)
	}
	t.Logf("first dispatch after %s; exactly 2 items and duplicate start ignored", first)
}
