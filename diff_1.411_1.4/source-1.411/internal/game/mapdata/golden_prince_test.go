package mapdata

import (
	"os"
	"qqtang/internal/protocol/game"
	"testing"
)

func TestGoldenPrinceInnerCityAndOrderRequirement(t *testing.T) {
	candidates := LookupCompetitiveBossCandidates(218)
	if len(candidates) != 1 {
		t.Fatal("inner city must bind one distinct boss", candidates)
	}
	b := candidates[0]
	if b.ID != "golden_prince" || b.Entity.RoleID != 202 || b.Entity.HP != 10 || b.Entity.ValidateSkillProgram() != nil {
		t.Fatal("invalid gold boss profile", b)
	}
	if len(b.ItemOptions) != 1 || len(b.ItemOptions[0].Requirements) != 1 || b.ItemOptions[0].Requirements[0].ItemID != game.GeneralOrderItemID || b.ItemOptions[0].Requirements[0].Count != 1 {
		t.Fatal("wrong inner ticket requirement", b.ItemOptions)
	}
	outer := LookupCompetitiveBossCandidates(217)
	if len(outer) != 1 || outer[0].ID != "jie_prince" || outer[0].Entity.RoleID == 202 || outer[0].Entity.HP != 5 {
		t.Fatal("inner city modified outer boss", outer)
	}
	for _, id := range []uint32{219, 220} {
		if len(LookupCompetitiveBossCandidates(id)) != 0 {
			t.Fatal("item-field map acquired a boss", id)
		}
	}
}
func TestGoldenPrinceVerifiedInnerDropCapacity(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit client resource root required")
	}
	c, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := c.CompetitiveMap(218)
	if !ok || len(m.AirborneCells) < 32 || m.NativeRule != 1 {
		t.Fatalf("inner geometry cannot hold the terminal pool: %+v", m)
	}
}
