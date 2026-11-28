package petplan

import "testing"

func TestReleaseCodexPlanCoversEveryRatedPetAndTotalsRewards(t *testing.T) {
	entries := AllCodex()
	if len(entries) != 65 {
		t.Fatalf("codex count = %d", len(entries))
	}
	rates := map[Rank]uint32{RankD: 100, RankC: 150, RankB: 200, RankA: 250, RankS: 500}
	counts := map[Rank]int{RankD: 14, RankC: 14, RankB: 14, RankA: 12, RankS: 11}
	gotCounts, totals := make(map[Rank]int), make(map[string]uint32)
	seen := make(map[uint32]bool)
	for _, entry := range entries {
		if seen[entry.PetTypeID] {
			t.Fatal("duplicate pet type")
		}
		seen[entry.PetTypeID] = true
		gotCounts[entry.Rank]++
		attributes := 1
		if entry.Rank == RankA || entry.Rank == RankS {
			attributes = 2
		}
		if len(entry.Bonuses) != attributes {
			t.Fatalf("%s attributes = %v", entry.Name, entry.Bonuses)
		}
		for _, bonus := range entry.Bonuses {
			if bonus.BasisPoints != rates[entry.Rank] {
				t.Fatalf("%s has wrong rate %+v", entry.Name, bonus)
			}
			totals[bonus.Target] += bonus.BasisPoints
		}
	}
	for rank, count := range counts {
		if gotCounts[rank] != count {
			t.Fatalf("rank %s count = %d", rank, gotCounts[rank])
		}
	}
	var total uint32
	for _, target := range CodexTargets {
		want := uint32(4550)
		switch target {
		case "积分":
			want = 4800
		case "勇气":
			want = 5050
		case "糖币":
			want = 4300
		case "材料":
			want = 4600
		}
		if totals[target] != want {
			t.Fatalf("%s total = %d, want %d", target, totals[target], want)
		}
		total += totals[target]
	}
	if total != 23300 {
		t.Fatalf("total = %d basis points, want 23300", total)
	}
	entries[0].Bonuses[0].BasisPoints = 1
	if AllCodex()[0].Bonuses[0].BasisPoints != 500 {
		t.Fatal("caller mutated canonical plan")
	}
}
