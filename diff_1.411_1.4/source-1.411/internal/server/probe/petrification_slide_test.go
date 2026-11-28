package probe

import (
	"fmt"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func TestPetrificationSlideCapabilityNegotiation(t *testing.T) {
	s, owner, _, _ := petrificationProbeFixture(t)
	r := s.handlePetrificationCommand(owner, nil, []string{"petrify", "sync", "100", "3"})
	if r.result != "qqt_petrification_clock" || !owner.petrificationReady.Load() || !owner.petrificationSlide.Load() {
		t.Fatal("new handshake rejected", r.result)
	}
	r = s.handlePetrificationCommand(owner, nil, []string{"petrify", "sync", "101", "4"})
	if r.result != "qqt_petrification_rejected" || !owner.petrificationSlide.Load() {
		t.Fatal("unknown protocol changed capability")
	}
	r = s.handlePetrificationCommand(owner, nil, []string{"petrify", "sync", "102"})
	if r.result != "qqt_petrification_clock" || owner.petrificationSlide.Load() {
		t.Fatal("legacy handshake not preserved")
	}
}

func TestPetrificationSlideReliableStateAndMixedVersionFallback(t *testing.T) {
	for _, modern := range []bool{false, true} {
		t.Run(fmt.Sprint(modern), func(t *testing.T) {
			s, owner, peer, b := petrificationProbeFixture(t)
			owner.petrificationSlide.Store(true)
			peer.petrificationSlide.Store(modern)
			wires := retryTimerRecordWires(s, []*connectionSession{owner, peer})
			body, _ := (game.NPCUseSkillEvent{ObjectID: 2, Time: 1000, SkillID: 2}).MarshalNetworkBinary()
			r := sendReliableBossRuleEvent(t, s, owner, 1, game.NotifyNPCUseSkill, body)
			if r.afterResponse == nil {
				t.Fatal("cast not committed")
			}
			r.afterResponse()
			a, c := petrificationRecords(t, s, owner, wires[0]), petrificationRecords(t, s, peer, wires[1])
			if len(a) != 1 || len(c) != 1 || a[0] != c[0] || len(a[0]) > 900 {
				t.Fatal(a, c)
			}
			prefix := "QQT_PETRIFY|F2|"
			duration := uint64(5000)
			if modern {
				prefix = "QQT_PETRIFY|F3|"
				duration = 20000
			}
			_, casts := b.Petrifications(time.Now())
			if !strings.HasPrefix(a[0], prefix) || len(casts) != 1 || casts[0].NativeSlide != modern || casts[0].EndAt-casts[0].StartAt != duration {
				t.Fatal(a, casts)
			}
		})
	}
}

func TestPetrificationSlideCommandsBindAccountScopeAndTime(t *testing.T) {
	s, owner, peer, b := petrificationProbeFixture(t)
	owner.petrificationSlide.Store(true)
	peer.petrificationSlide.Store(true)
	wire, mapID, nonce := b.PetrificationIdentity()
	now := time.Now()
	p, ok := b.BeginPetrification(1, 30001, 2, 1000, now.Add(-14*time.Second))
	if !ok {
		t.Fatal("cast")
	}
	if !b.ConfirmPetrificationOrigin(2, p.Sequence, 400, 400, 0, now.Add(-10900*time.Millisecond)) {
		t.Fatal("origin")
	}
	args := strings.Fields(fmt.Sprintf("petrify slide %s %d %d %d 1000 480 400", nonce, wire, mapID, p.Sequence))
	if s.handlePetrificationCommand(owner, nil, args).result != "qqt_petrification_slide_rejected" {
		t.Fatal("other account moved target")
	}
	valid := s.handlePetrificationCommand(peer, nil, args)
	if valid.result != "qqt_petrification_slide_confirmed" || valid.postResponse == nil {
		t.Fatal(valid.result)
	}
	bad := append([]string(nil), args...)
	bad[2] = strings.Repeat("b", 32)
	if s.handlePetrificationCommand(peer, nil, bad).result != "qqt_petrification_slide_rejected" {
		t.Fatal("foreign nonce")
	}
	bad = append([]string(nil), args...)
	bad[7] = "1200"
	if s.handlePetrificationCommand(peer, nil, bad).result != "qqt_petrification_slide_rejected" {
		t.Fatal("same tick teleported")
	}
	if err := b.RecordTrapped(2); err != nil {
		t.Fatal(err)
	}
	if s.handlePetrificationCommand(peer, nil, args).result != "qqt_petrification_slide_rejected" {
		t.Fatal("jelly moved")
	}
}
