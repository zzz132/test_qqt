package match

import (
	"testing"
	"time"
)

func TestPetrificationSlideOriginAndAuthenticatedTrajectory(t *testing.T) {
	for direction := byte(0); direction < 4; direction++ {
		b := petrifyFixture(t, "great_nian")
		now := time.Now()
		p, ok := b.BeginPetrification(1, 30001, 2, 1000, now)
		if !ok {
			t.Fatal("cast")
		}
		if !b.ConfirmPetrificationOrigin(2, p.Sequence, 400, 400, direction, now.Add(3*time.Second)) {
			t.Fatal("origin")
		}
		if b.ConfirmPetrificationOrigin(2, p.Sequence, 400, 400, (direction+1)%4, now.Add(3200*time.Millisecond)) {
			t.Fatal("direction changed")
		}
		x, y := uint16(400), uint16(400)
		switch direction {
		case 0:
			x += 80
		case 1:
			y -= 80
		case 2:
			x -= 80
		case 3:
			y += 80
		}
		slideAt := now.Add(14 * time.Second)
		if b.ConfirmPetrificationSlide(2, p.Sequence, 1000, x, y, now.Add(4*time.Second)) || b.ConfirmPetrificationSlide(1, p.Sequence, 1000, x, y, slideAt) || b.ConfirmPetrificationSlide(2, p.Sequence+1, 1000, x, y, slideAt) || b.ConfirmPetrificationSlide(2, p.Sequence, 9000, x, y, slideAt) {
			t.Fatal("invalid slide accepted")
		}
		if !b.ConfirmPetrificationSlide(2, p.Sequence, 1000, x, y, slideAt) {
			t.Fatal("slide rejected", direction)
		}
		if b.ConfirmPetrificationSlide(2, p.Sequence, 900, x, y, slideAt) || b.ConfirmPetrificationSlide(2, p.Sequence, 1000, x+1, y, slideAt) {
			t.Fatal("reordered/changed sample accepted")
		}
		if !b.ConfirmPetrificationSlide(2, p.Sequence, 9000, x, y, now.Add(22*time.Second)) {
			t.Fatal("wall stop must remain a valid stone")
		}
		if !b.PetrificationBlocks(2, 22000, now.Add(22*time.Second)) {
			t.Fatal("wall stop released control")
		}
		if b.ConfirmPetrificationSlide(2, p.Sequence, 10000, x, y, now.Add(23*time.Second)) || b.PetrificationBlocks(2, 24000, now.Add(23*time.Second)) {
			t.Fatal("expiry")
		}
	}
}

func TestPetrificationTrapOverlayExpiryRescueAndBossDeath(t *testing.T) {
	for _, kind := range []string{"expiry", "rescue", "boss-death", "player-death"} {
		t.Run(kind, func(t *testing.T) {
			b := petrifyFixture(t, "ghost_griffin")
			now := time.Now()
			p, _ := b.BeginPetrification(1, 30001, 2, 1000, now)
			if err := b.RecordTrapped(2); err != nil {
				t.Fatal(err)
			}
			_, casts := b.Petrifications(now.Add(4 * time.Second))
			if len(casts) != 1 || !casts[0].Trapped || casts[0].EndAt != p.EndAt {
				t.Fatal("trap removed/restarted stone", casts)
			}
			if b.ConfirmPetrificationSlide(2, p.Sequence, 1000, 200, 100, now.Add(14*time.Second)) {
				t.Fatal("trapped actor slid")
			}
			at := now.Add(5 * time.Second)
			switch kind {
			case "expiry":
				at = now.Add(23 * time.Second)
			case "rescue":
				if err := b.RecordRescue(1, 2); err != nil {
					t.Fatal(err)
				}
			case "boss-death":
				b.bossAlive[30001] = false
			case "player-death":
				b.alive[2] = false
			}
			_, casts = b.Petrifications(at)
			if len(casts) != 0 {
				t.Fatal("stone not removed", casts)
			}
			if kind == "rescue" {
				if b.trapped[2] {
					t.Fatal("rescue failed")
				}
			} else if !b.trapped[2] {
				t.Fatal("stone expiry/death cleared jelly")
			}
		})
	}
	b := petrifyFixture(t, "ghost_griffin")
	now := time.Now()
	p, _ := b.BeginPetrificationObservedWithSlide(1, 30001, 2, 1000, now, false)
	if p.NativeSlide || p.EndAt-p.StartAt != PetrifyLegacyDurationMS {
		t.Fatal("mixed-room compatibility", p)
	}
}
