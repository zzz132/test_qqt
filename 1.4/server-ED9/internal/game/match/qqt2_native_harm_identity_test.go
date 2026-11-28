package match

import "testing"

func TestQQT2NativeHarmIdentityIgnoresLossMarker(t *testing.T) {
	for _, avatar := range []bool{false, true} {
		battle, err := NewCompetitiveBattleWithRules(77, 1301, 1, []CompetitiveParticipant{
			{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2},
		}, CompetitiveConclusionClientRule, CompetitivePlayerNativeDurability)
		if err != nil {
			t.Fatal(err)
		}
		want := byte(3)
		if avatar {
			want = 4
		}
		for i, loss := range []uint16{0, 25, 500, 65535, 0} {
			remaining, fresh, err := battle.RecordNativeHarm(2, 100, 40, 80, avatar, loss)
			if err != nil || remaining != want || fresh != (i == 0) {
				t.Fatalf("avatar=%v loss=%d remaining=%d fresh=%v err=%v; want %d and one hit", avatar, loss, remaining, fresh, err, want)
			}
		}
		// Duplicate scalar variants must not manufacture extra pending death
		// credits either. A later physical hit still consumes another layer.
		if battle.nativeDurability.pendingReports[2] != 1 {
			t.Fatal("duplicate created death credits")
		}
		remaining, fresh, err := battle.RecordNativeHarm(2, 200, 40, 80, false, 25)
		if err != nil || !fresh || remaining != want-1 {
			t.Fatalf("distinct hit lost: %d %v %v", remaining, fresh, err)
		}
		remaining, fresh, err = battle.RecordNativeHarm(1, 100, 40, 80, false, 0)
		if err != nil || !fresh || remaining != 3 {
			t.Fatalf("other participant's hit lost: %d %v %v", remaining, fresh, err)
		}
	}
}
