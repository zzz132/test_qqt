package authoreditems

import (
	"strings"
	"testing"
)

func TestSingleNobleOfficialDistributionIdentity(t *testing.T) {
	for _, item := range List() {
		if item.ID != 32013 {
			continue
		}
		if item.Category != "bomb" || item.ResourceID != 1006 || item.Name != "单身贵族泡泡" || item.Frames != 4 || !GMOnly(item.ID) {
			t.Fatalf("single noble identity: %+v", item)
		}
		for _, text := range []string{"2026年11月11日", "由官方于活动当日下发", "不在商城出售"} {
			if !strings.Contains(item.Description, text) {
				t.Fatalf("description missing %q: %s", text, item.Description)
			}
		}
		if strings.Contains(item.Description, "GM") {
			t.Fatal("player-facing description still names GM")
		}
		return
	}
	t.Fatal("single noble bubble is not registered")
}
