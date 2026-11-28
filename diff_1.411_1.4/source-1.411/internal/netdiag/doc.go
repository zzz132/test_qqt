// Package netdiag implements the player-facing QQTang network diagnostic tool.
//
// The package only observes the local machine: it reads a fixed whitelist of
// client configuration files below the selected install root, performs a small
// number of bounded TCP connection checks against the configured endpoints, and
// samples OS connection tables for the game process. It never modifies settings,
// never injects into the game, never sends authentication data and never uploads
// anything.
package netdiag
