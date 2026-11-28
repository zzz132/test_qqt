package activities

import "testing"

func TestCarrierHistoricalDefaultsAndValidation(t *testing.T) {
	c := DefaultConfigs()[0]
	c.Carrier = nil
	if c.CarrierSettings().CompetitiveDelaySeconds != 120 {
		t.Fatal("historical configuration must use 120 seconds")
	}
	for _, source := range []string{SourceCompetitive, SourceBoss5, SourceBossHigh, SourceAdventureCandy, SourceAdventureBox, "boss:sailor:sugar"} {
		if !c.CarrierSourceEnabled(source) {
			t.Fatal(source)
		}
	}
	for _, seconds := range []uint32{0, 901} {
		r := DefaultCarrierRule()
		r.CompetitiveDelaySeconds = seconds
		c.Carrier = &r
		if c.Validate() == nil {
			t.Fatal(seconds)
		}
	}
	r := DefaultCarrierRule()
	r.BossEnabled = false
	c.Carrier = &r
	if c.Validate() != nil || c.CarrierSourceEnabled("boss:sailor:sugar") || !c.CarrierSourceEnabled(SourceAdventureCandy) {
		t.Fatal("source switches are not independent")
	}
}
