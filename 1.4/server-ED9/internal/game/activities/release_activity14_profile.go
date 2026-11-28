//go:build qqt_release_activity14

package activities

// ReleaseActivity14 is the explicit v1.4 opt-in release profile. It only narrows
// the v1.2 "no Halloween" exclusion so the Lucky Star (欢乐星) period returns;
// Halloween stays excluded and the Starfleece period keeps its existing rules.
// It is a modifier of the v1.2 profile, never a replacement for it.
const ReleaseActivity14 = true
