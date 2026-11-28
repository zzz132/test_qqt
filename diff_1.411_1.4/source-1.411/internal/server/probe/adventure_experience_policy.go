package probe

// Strict mode keeps its existing deductions. Compatibility mode may opt into
// only adventure time-based deductions without restoring HP or behavior bans.
func (config Config) adventureExperiencePenaltiesEnabled() bool {
	return !config.EnableGameplayCompatibilityMode || config.EnableAdventureExperiencePenalties
}

func (config Config) adventureClearTimeGuardEnabled() bool {
	return config.EnableAdventureClearGuard && config.adventureExperiencePenaltiesEnabled()
}
