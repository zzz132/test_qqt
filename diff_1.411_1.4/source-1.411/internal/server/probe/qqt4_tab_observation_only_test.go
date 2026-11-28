//go:build qqt_effect_test

package probe

import (
	"strconv"
	"strings"
	"testing"
)

func TestQQT4TABObservationCannotTriggerGameplayOrPublicMessages(t *testing.T) {
	for _, single := range []bool{false, true} {
		for _, signature := range []string{"manual", "tab-a", "tab-b", "tab-dinput"} {
			t.Run(signature+map[bool]string{false: "_room", true: "_single"}[single], func(t *testing.T) {
				server, actor, read := qqt4EffectFixture(t, single)
				server.config.EnableSecurityEffectTest = true
				args := []string{"effect-test", "tab", "80", "120", "3000"}
				if signature != "manual" {
					args = []string{"effect-test", "report", signature, "77", strconv.Itoa(int(actor.routingPlayerID())), "3000", "80", "120"}
				}
				sequence := server.gameDataSeq.Load()
				reply, run := server.executeLocalEffectTest(actor, args)
				if run == nil {
					t.Fatal(reply)
				}
				run()
				run()
				if raw := read(); len(raw) != 0 {
					t.Fatalf("TAB observation emitted %d bytes of gameplay or public messages", len(raw))
				}
				if server.gameDataSeq.Load() != sequence {
					t.Fatal("TAB observation reserved a game-data sequence")
				}
				if strings.Contains(reply, "触发测试效果") {
					t.Fatal("reply promised a disabled effect")
				}
				if server.playerStore != nil {
					t.Fatal("TAB observation touched a player database")
				}
			})
		}
	}
}
