package activities

import "fmt"

// CarrierRule controls presentation sources independently of reward/quota rules.
// Nil on historical configs resolves to the new 120-second carrier policy;
// old config history and player counters are never rewritten or reset.
type CarrierRule struct {
	CompetitiveEnabled      bool   `json:"competitive_enabled"`
	BossEnabled             bool   `json:"boss_enabled"`
	AdventureEnabled        bool   `json:"adventure_enabled"`
	CompetitiveDelaySeconds uint32 `json:"competitive_delay_seconds"`
}

func DefaultCarrierRule() CarrierRule {
	return CarrierRule{true, true, true, 120}
}
func (c Config) CarrierSettings() CarrierRule {
	if c.Carrier == nil {
		return DefaultCarrierRule()
	}
	return *c.Carrier
}
func (c Config) CarrierSourceEnabled(source string) bool {
	rule := c.CarrierSettings()
	switch source {
	case SourceCompetitive:
		return rule.CompetitiveEnabled
	case SourceAdventureCandy, SourceAdventureBox:
		return rule.AdventureEnabled
	default:
		return rule.BossEnabled
	}
}
func (c Config) validateCarrier() error {
	if c.Carrier == nil {
		return nil
	}
	if c.Kind == "lottery" || c.Carrier.CompetitiveDelaySeconds < 1 || c.Carrier.CompetitiveDelaySeconds > 900 {
		return fmt.Errorf("彩雀投放：竞技延时应为 1～900 秒，抽奖活动不支持对局投放: %w", ErrInvalid)
	}
	return nil
}
