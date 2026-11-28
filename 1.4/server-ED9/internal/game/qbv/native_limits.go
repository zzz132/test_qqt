package qbv

import "fmt"

const (
	// Proven for Client.exe dd27a8b2...: QQT_MSG_DATA has an 800-byte
	// payload and bootstrap objects contain a 4096-byte payload buffer.
	// The on-disk integer width alone does not make larger bodies safe.
	NativeMaxEventDataSize     = 800
	NativeMaxBootstrapDataSize = 4096
)

// ValidateNativeLimits checks the fixed buffers/counts used by the supported
// original loader and this package's existing decompressed-size policy.
// Forensic Decode remains able to inspect empty or oversized-body archives
// within its general container budget; such input must not go to PlayRecord.
//
// This structural check deliberately does not bless event schemas, identity,
// initial game state, resource hashes, continuity or provenance. Passing it
// alone is never authorization to dispatch untrusted input to the old engine.
func ValidateNativeLimits(recording Recording) error {
	_, err := nativeSegmentSize(recording)
	return err
}

func nativeSegmentSize(recording Recording) (int, error) {
	if recording.Version != FormatVersion {
		return 0, fmt.Errorf("QBV version %d, want %d", recording.Version, FormatVersion)
	}
	players := recording.Header.PlayerCount
	if players == 0 || players > MaxPlayers {
		return 0, fmt.Errorf("QBV native player count %d is outside 1..%d", players, MaxPlayers)
	}
	if len(recording.Bootstrap) != int(players)+2 {
		return 0, fmt.Errorf("QBV native bootstrap count %d, want %d", len(recording.Bootstrap), int(players)+2)
	}
	// A zero count causes the original duration calculation to read before
	// its fixed event array. Incomplete/empty captures are journal evidence,
	// not playable native segments.
	if len(recording.Events) == 0 || len(recording.Events) > MaxEvents {
		return 0, fmt.Errorf("QBV native event count %d is outside 1..%d", len(recording.Events), MaxEvents)
	}
	// 4-byte magic + version + four header words + event count.
	size := uint64(28)
	for index, record := range recording.Bootstrap {
		if len(record.Data) > NativeMaxBootstrapDataSize {
			return 0, fmt.Errorf("QBV native bootstrap %d payload %d exceeds %d", index, len(record.Data), NativeMaxBootstrapDataSize)
		}
		size += 8 + uint64(len(record.Data))
	}
	var previousTime uint32
	for index, event := range recording.Events {
		if len(event.Data) > NativeMaxEventDataSize {
			return 0, fmt.Errorf("QBV native event %d payload %d exceeds %d", index, len(event.Data), NativeMaxEventDataSize)
		}
		if index != 0 && event.TimeMS < previousTime {
			return 0, fmt.Errorf("QBV event %d time %d precedes %d; a new native-clock segment is required", index, event.TimeMS, previousTime)
		}
		previousTime = event.TimeMS
		size += 20 + uint64(len(event.Data))
		if size > MaxDecodedSize {
			return 0, fmt.Errorf("QBV decompressed segment exceeds current %d-byte policy", MaxDecodedSize)
		}
	}
	return int(size), nil
}
