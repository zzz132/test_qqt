package activities

import "time"

// WithLinkedDeadline is applied when an existing period's redemption deadline
// changes. It does not rewrite historical snapshots or create missing features.
func (c Config) WithLinkedDeadline() Config {
	if c.Kind == "lottery" || c.ClaimEndsAt.IsZero() {
		return c
	}
	if len(c.CleanupItemIDs) > 0 || !c.CleanupAt.IsZero() {
		c.CleanupAt = c.ClaimEndsAt
	}
	if c.Convert != nil {
		rule := *c.Convert
		// The deadline is exclusive: midnight belongs to the preceding usable day.
		last := c.ClaimEndsAt.Add(-time.Nanosecond).In(Beijing)
		rule.StartsAt = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, Beijing)
		if rule.StartsAt.Before(c.StartsAt) {
			rule.StartsAt = c.StartsAt
		}
		rule.EndsAt = c.ClaimEndsAt
		c.Convert = &rule
	}
	return c
}
