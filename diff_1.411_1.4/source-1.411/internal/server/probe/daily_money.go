package probe

// Legacy default for tests and battles without a start policy. Live settlement
// reads the frozen GM policy and commits quota with the wallet transaction.
const competitiveDailyMoneyCap uint32 = 50_000
