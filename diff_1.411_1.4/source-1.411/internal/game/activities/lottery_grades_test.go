package activities

import "testing"

func TestLotteryGradesDoNotChangePrizeOrPity(t *testing.T) {
	cfg := DefaultConfigs()[1]
	grades := map[string]string{"money-3333": "D", "rescue-pack": "D", "small-bugle": "C", "stamina-big": "C", "money-6888": "B", "true-tome": "B", "vip-three-day": "B", "stamina-large": "B", "hazelnut-chocolate": "B", "satan-bubble": "A", "satan-background": "A", "satan-namecard": "A", "night-cat": "S",
		"bubble-4034": "A", "bubble-1487": "A", "bubble-1365": "A",
		"boss-32990": "A", "boss-32991": "A", "boss-32992": "A", "boss-32993": "A", "boss-32994": "A", "boss-32995": "A",
		"boss-32996": "A", "boss-32997": "A", "boss-32998": "A", "boss-32999": "A", "boss-34000": "A", "boss-34001": "A",
		"starfleece-pet": "S"}
	for _, p := range cfg.Lottery.Prizes {
		if p.DisplayGrade() != grades[p.ID] {
			t.Fatal(p)
		}
	}
	for id, grade := range map[string]string{"money": "D", "cyan-crystal": "C", "blue-crystal": "B", "purple-crystal": "A", "frost-moon-cat": "S"} {
		if (Prize{ID: id}).DisplayGrade() != grade {
			t.Fatal("legacy grade", id)
		}
	}
	for i := range cfg.Lottery.Prizes {
		cfg.Lottery.Prizes[i].Grade = "A"
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if p, g, err := cfg.Lottery.PrizeAt(0, 199, false); err != nil || !g || p.ID != "night-cat" {
		t.Fatal(p, g, err)
	}
	if p, g, err := cfg.Lottery.PrizeAt(0, 199, true); err != nil || g || p.ID != LuckyStarMoneyDedicatedPrizeID {
		t.Fatal(p, g, err)
	}
	cfg.Lottery.Prizes[0].Grade = "Z"
	if cfg.Validate() == nil {
		t.Fatal("invalid grade accepted")
	}
}
