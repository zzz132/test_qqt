package probe

import (
	"fmt"
	"testing"

	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/server/persistence"
)

func TestAvatarForgeFailureReasonLocalizesMaterialShortage(t *testing.T) {
	tests := []struct {
		name string
		plan craftcatalog.ForgePlan
		want string
	}{
		{
			name: "split kubi gem",
			plan: craftcatalog.ForgePlan{Operation: craftcatalog.ForgeSplit, MaterialItemID: 1800, MaterialQuantity: 50},
			want: "酷比宝石不足，需要50个",
		},
		{
			name: "revert kubi gem",
			plan: craftcatalog.ForgePlan{Operation: craftcatalog.ForgeRevert, MaterialItemID: 1800, MaterialQuantity: 25},
			want: "酷比宝石不足，需要25个",
		},
		{
			name: "ordinary forge material",
			plan: craftcatalog.ForgePlan{Operation: craftcatalog.ForgeApply, MaterialItemID: 20051, MaterialQuantity: 1},
			want: "锻造材料不足，需要1个",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := fmt.Errorf("repository context: %w", persistence.ErrAvatarForgeMaterialMissing)
			if got := avatarForgeFailureReason(err, test.plan); got != test.want {
				t.Fatalf("reason = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAvatarForgeFailureReasonHidesUnexpectedInternalErrors(t *testing.T) {
	err := fmt.Errorf("database context")
	if got := avatarForgeFailureReason(err, craftcatalog.ForgePlan{}); got != "锻造操作失败" {
		t.Fatalf("reason = %q, want %q", got, "锻造操作失败")
	}
}
