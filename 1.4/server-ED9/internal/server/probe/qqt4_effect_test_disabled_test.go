//go:build !qqt_effect_test

package probe

import "testing"

func TestQQT4LocalEffectTestAbsentFromRelease(t *testing.T) {
	t.Setenv("QQT_LOCAL_EFFECTS_TEST", "1")
	server := &Server{config: Config{EnableSecurityEffectTest: true}}
	for _, args := range [][]string{{"effect-test", "tab", "20", "20", "1000"}, {"effect-test", "kill"}} {
		message, run := server.executeLocalEffectTest(nil, args)
		if message == "" || run != nil {
			t.Fatal("release build exposed a test action")
		}
	}
}
