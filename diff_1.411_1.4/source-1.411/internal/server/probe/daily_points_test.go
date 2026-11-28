package probe

import "testing"

func TestDailyPointGainDiminishingCurve(t *testing.T) {
	rules := DailyPointRules{DailyCap: 100000, FullRatePoints: 50000, AboveRatePercent: 50}
	cases := []struct {
		name      string
		earned    uint32
		requested uint32
		want      uint32
	}{
		{"below threshold full rate", 10000, 800, 800},
		{"exactly at threshold", 50000, 800, 400},
		{"crosses threshold", 49800, 800, 500},                           // 200 full + 600*50%
		{"half rate region", 60000, 1000, 500},                           // 全部半额
		{"clamped by cap", 99900, 1000, 100},                             // 半额500截到剩余100
		{"cap reached", 100000, 1000, 0},                                 // 超过上限 0
		{"zero requested", 0, 0, 0},                                      // 无请求
		{"oversized request clamp", 0, 200000, 100000},                 // 50000 + 150000*50% 截到上限
		{"uncapped disables", 100000, 700, 700},                          // DailyCap=0 时不生效（下面单独构造）
	}
	for _, tc := range cases {
		used := rules
		if tc.name == "uncapped disables" {
			used = DailyPointRules{}
		}
		if got := dailyPointGain(tc.earned, tc.requested, used); got != tc.want {
			t.Fatalf("%s: dailyPointGain(%d,%d)=%d want %d", tc.name, tc.earned, tc.requested, got, tc.want)
		}
	}
}
