package probe

import (
	"strings"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/protocol/game"
)

// roomDisplayNameGBK projects only a room's visible name. Keep the authoritative
// name unchanged and leave the protocol encoders strict for every other caller.
// ROOM_INFO has a 20-byte C-string slot, including its terminating NUL; the same
// display name also fits the fixed slots in quick-join and find-friend replies.
//
// A real room with an empty or whitespace-only display needs a visible
// card label, so project the fixed label "欢乐QQ堂". This changes only the
// outbound display text; the authoritative name and room rules stay untouched.
// Deletion tombstones are built by the push/cache adapters with no name and
// never pass through this projection; roomID 0 never receives a generated name.
func roomDisplayNameGBK(roomID uint16, name string) string {
	const maximum = game.RoomNameMaximumBytes - 1
	var display strings.Builder
	display.Grow(maximum)
	encoder := simplifiedchinese.GBK.NewEncoder()
	used := 0
	for _, char := range name {
		if used == maximum {
			break
		}
		if unicode.IsControl(char) {
			char = '?'
		}
		encoded, err := encoder.String(string(char))
		if err != nil {
			// Includes malformed UTF-8 decoded by range as U+FFFD, and
			// characters outside GBK. Never emit a control or embedded NUL.
			char, encoded = '?', "?"
		}
		if used+len(encoded) > maximum {
			break // Preserve a complete-character prefix, never a split DBCS byte.
		}
		display.WriteRune(char)
		used += len(encoded)
	}
	visible := display.String()
	// Check both the input (before control replacement) and the final bounded
	// prefix: truncation can remove the only nonblank character of a name.
	if roomID != 0 && (strings.TrimSpace(name) == "" || strings.TrimSpace(visible) == "") {
		// The fixed label is 8 GBK bytes; with its NUL it still fits the
		// native 20-byte name slot.
		return "欢乐QQ堂"
	}
	return visible
}
