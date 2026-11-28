package persistence

import "qqtang/internal/game/activities"

// LuckyMonthlyMigrationEnabled decides whether the one-time 31-prize Lucky Star
// pool upgrade runs during schema normalisation.
//
// Development and the explicit 1.4 profile enable the migration. The historical
// 1.2 no-Halloween profile keeps its excluded Lucky Star period untouched.
const LuckyMonthlyMigrationEnabled = !activities.ReleaseNoHalloween || activities.ReleaseActivity14
