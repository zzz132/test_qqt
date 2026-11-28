package framewatch

import (
	"encoding/json"
	"strings"
	"testing"
)

func validPair() (Sample, Sample) {
	a := Sample{Second: 1, Game: true, Scene: 3, OwnerMatches: true, Map: 411, State: 1, Clock: 1000, Player: &Actor{Kind: "competitive-player", X: 60, Y: 380}, gameAddress: 0x12345678, actorAddress: 0x31415926, Frame: Frame{Enabled: true, Trace: true, Epoch: 123, Frames: 30}, Counters: Counters{Completed: 100, World: 64, HUDCalls: 30}, ProcessCPUSeconds: 1, CollectorCPUSeconds: 1}
	b := a
	b.Second = 2
	b.Clock = 2000
	b.Frame.Frames = 158
	b.Counters.Completed = 1124
	b.Counters.World = 128
	b.Counters.HUDCalls = 158
	b.ProcessCPUSeconds = 1.5
	b.CollectorCPUSeconds = 1.001
	b.Player = &Actor{Kind: "competitive-player", X: 90, Y: 380}
	a.OwnCounterSupported = true
	a.WorldCounterSupported = true
	a.HUDHookInstalled = true
	b.OwnCounterSupported = true
	b.WorldCounterSupported = true
	b.HUDHookInstalled = true
	return a, b
}
func TestSeparateRealCountersFromHUD(t *testing.T) {
	a, b := validPair()
	a.HUDFPS = 0
	b.HUDFPS = 0
	r := Measure(a, b)
	if !r.ValidScene || !r.Moving || r.MainLoop == nil || *r.MainLoop != 128 || r.OwnUpdates == nil || *r.OwnUpdates != 1024 || r.World == nil || *r.World != 64 || *r.CPUOneCore != 50 {
		t.Fatalf("bad independent rates: %+v", r)
	}
	// V5's missing competitive counter remains zero; drawing still advances.
	b.Counters.Completed = a.Counters.Completed
	a.OwnCounterSupported = false
	b.OwnCounterSupported = false
	r = Measure(a, b)
	if r.MainLoop == nil || *r.MainLoop != 128 || r.OwnUpdates != nil {
		t.Fatal("HUD/counter absence was promoted to a stopped display")
	}
}
func TestNeverBridgeResetOrRebuild(t *testing.T) {
	for _, kind := range []string{"epoch", "generation", "game", "actor", "rewind", "clock-jump", "end", "counter-reset"} {
		t.Run(kind, func(t *testing.T) {
			a, b := validPair()
			switch kind {
			case "epoch":
				b.Frame.Epoch++
			case "generation":
				b.Scene++
			case "game":
				b.gameAddress++
			case "actor":
				b.actorAddress++
			case "rewind":
				b.Clock = 500
			case "clock-jump":
				b.Clock = 9000
			case "end":
				b.Game = false
			case "counter-reset":
				b.Counters.Completed = 0
			}
			r := Measure(a, b)
			if kind == "epoch" {
				if r.MainLoop != nil {
					t.Fatal("bridged a resetting frame bucket")
				}
				return
			}
			if r.OwnUpdates != nil {
				t.Fatal("invented own updates across reset/reconstruction")
			}
		})
	}
}
func TestRejectStaleAndTornRateWindows(t *testing.T) {
	a, b := validPair()
	b.Second = 20
	if Measure(a, b).OwnUpdates != nil {
		t.Fatal("stale rate")
	}
	b.Second = 2
	b.Counters.Completed = 1 << 63
	if Measure(a, b).OwnUpdates != nil {
		t.Fatal("unbounded/torn counter")
	}
}
func TestReportOmitsAddressesAndIdentityFields(t *testing.T) {
	a, b := validPair()
	r := Measure(a, b)
	encoded, e := EncodeSample(b, &r)
	if e != nil {
		t.Fatal(e)
	}
	var tree map[string]any
	if e = json.Unmarshal(encoded, &tree); e != nil {
		t.Fatal(e)
	}
	text := strings.ToLower(string(encoded))
	for _, forbidden := range []string{"12345678", "31415926", "305419896", "826366246", "account", "uin", "nickname", "commandline", "keyboard", "packet", "gameaddress", "actoraddress"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("unexpected private data %s", forbidden)
		}
	}
}
