package petplan

import "testing"

func TestC12CardSaleCanonicalIDsAndUnknownRank(t *testing.T) {
	want := map[Rank]uint32{RankS: 40000, RankA: 800, RankB: 800, RankC: 200, RankD: 100}
	for _, pet := range All() {
		expected := want[pet.Rank]
		if pet.CardItemID == 28052 {
			expected = 4000
		}
		if got, ok := CardSalePrice(pet.CardItemID); !ok || got != expected {
			t.Fatalf("card %d rank %s price %d/%t", pet.CardItemID, pet.Rank, got, ok)
		}
		if _, ok := CardSalePrice(uint16(pet.PetTypeID)); ok {
			t.Fatalf("pet type %d accepted as card", pet.PetTypeID)
		}
	}
	for _, rank := range []Rank{"E", "s", "", "unknown"} {
		if _, ok := rankSalePrice(rank); ok {
			t.Fatalf("unknown rank %q accepted", rank)
		}
	}
	for _, id := range []uint16{0, 1, 28000, 65535} {
		if _, ok := CardSalePrice(id); ok {
			t.Fatalf("unknown card %d accepted", id)
		}
	}
}
