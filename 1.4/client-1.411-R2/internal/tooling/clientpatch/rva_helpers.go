package clientpatch

// maxRVA returns the larger of two RVAs - used to size the .text virtual region
// that a patch extends when it owns more than one independent cave tail (the
// staff title patch writes both the lobby/in-room title cave and the bugle
// title cave, and the required .text virtual size must cover the farther one).
func maxRVA(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}
