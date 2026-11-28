package game

// The positive lifetime cap (MaxAdventureExperience, 10^13) is independent of
// the level-40 threshold. Only the positive side was raised: penalties and
// minimum-victory deductions still saturate at the reviewed -47195712785 debt
// floor, so this change never widens allowed debt. Balances and differences
// remain exact in SQLite int64 and the GM browser's Number type.
const MinAdventureExperience int64 = -FinalAdventureLevelPoints
