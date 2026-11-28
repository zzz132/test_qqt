package petplan

import "testing"

func TestPreviewCatsDoNotChangeBossPoolsOrCodexBonuses(t *testing.T) {
	for rank, want := range map[Rank]int{RankA: 11, RankB: 14, RankC: 14, RankD: 14} {
		pool := BossPoolByRank(rank)
		if len(pool) != want {
			t.Fatalf("%s pool=%d", rank, len(pool))
		}
		for _, p := range pool {
			if IsPreviewCard(p.CardItemID) {
				t.Fatalf("preview pet in boss pool: %s", p.Name)
			}
		}
	}
	for _, pet := range BossPoolByRank(RankS) {
		if pet.CardItemID == StarfleeceCardItemID {
			t.Fatal("Starfleece entered the shared S pool")
		}
	}
	for _, id := range []uint16{28081, 28082, 28083, 28084, StarfleeceCardItemID} {
		p, ok := ByCardItem(id)
		if !ok {
			t.Fatalf("missing card %d", id)
		}
		if _, ok := CodexByPetType(p.PetTypeID); ok {
			t.Fatalf("unreviewed permanent bonus for %s", p.Name)
		}
	}
}
