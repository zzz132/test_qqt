package probe

func (server *Server) contestCaptureScene(r *contestRuntime, encoded []byte, materials map[string][]byte) {
	if r == nil || r.archive == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.finishSnapshot != nil || !r.archive.AcceptsScene() {
		return
	}
	if err := r.archive.Scene(r.recordingElapsed(), encoded, materials); err != nil {
		r.failImageRecording()
	}
}
