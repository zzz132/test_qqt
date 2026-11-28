package contests

import "encoding/json"

// Prefer drawing data, with the existing battle-viewport JPEG recording as a
// compatibility path when a renderer cannot produce its first scene frame.
// The first validated video frame fixes the format for the run. If buffered
// events reach the bounded journal limit first, they select viewport format.
const NegotiatedReplayFormat = "scene-or-viewport-v1"
const maximumPendingArchiveBytes = 4 * maximumRecordBytes

type pendingArchiveEvent struct {
	elapsed uint32
	data    []byte
}

func (a *Archive) NegotiatingFormat() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.negotiating && !a.closed
}

func (a *Archive) AcceptsScene() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return (a.scene || a.negotiating) && !a.closed
}

// Called with a.mu held, after validating a frame or at bounded journal flush.
func (a *Archive) selectFormatLocked(scene bool) error {
	if !a.negotiating {
		return nil
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal(a.pendingMetadata, &metadata); err != nil {
		return err
	}
	if scene {
		metadata["replay_format"], _ = json.Marshal(SceneReplayFormat)
	} else {
		delete(metadata, "replay_format") // Legacy viewport replay wire format.
	}
	encoded, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	a.scene = scene
	a.sceneAssets = make(map[string]int)
	magic := archiveMagic
	if scene {
		magic = sceneArchiveMagic
	}
	if _, err = a.write([]byte(magic)); err != nil {
		return err
	}
	if err = a.record('M', 0, encoded); err != nil {
		return err
	}
	for _, event := range a.pendingEvents {
		if err = a.record('E', event.elapsed, event.data); err != nil {
			return err
		}
	}
	a.negotiating = false
	a.pendingMetadata, a.pendingEvents = nil, nil
	a.pendingBytes = 0
	return nil
}
