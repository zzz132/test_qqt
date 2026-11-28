// Package disconnectdiag implements a bounded, read-only Windows observer for
// QQ堂 game-session disconnects.
//
// It attaches only to the exact runtime/client-patched/Client.exe of a verified
// install root, identifies each lifecycle by PID plus creation FILETIME, records
// that process's TCP table rows and local interface up/down summaries once per
// second, and reports the real Windows exit code when the process exits.
//
// TCP query failure is recorded as unknown and is never treated as zero
// connections. Connection creation, disappearance or a transition to zero are
// observations, not proof that the server kicked the client or that the local
// Internet failed. The tool never injects, registers global hotkeys, sends game
// traffic, or terminates the game.
//
// Auxiliary-client optimization is observed independently through a fixed
// whitelist of numeric diagnostic prefixes, mode flags and five hook sites in
// the exact hash-pinned formal 1.31 modules. Unknown versions are not read.
// Player objects, chat and packet payloads are never read. An explicit numeric
// snapshot file can replace the native reader. Missing or idle counters do not
// establish failure; TCP liveness never establishes that optimization works.
package disconnectdiag
