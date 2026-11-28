package probe

// One XP-only rule for every competitive mode, outcome and policy version.
// A missing/zero clock cannot establish eligibility. Currency and pet clocks
// deliberately retain their independent policies.
const competitiveMinimumExperienceMS uint32 = 30_000

func competitiveExperienceTooShort(elapsed uint32) bool {
	return elapsed < competitiveMinimumExperienceMS
}
