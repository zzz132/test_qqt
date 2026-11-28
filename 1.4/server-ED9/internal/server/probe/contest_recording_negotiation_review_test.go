package probe

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/match"
)

func reviewContestSource(t *testing.T, rewardProof bool) (*Server, *contestRuntime, *spectatorScreenGrant, string) {
	t.Helper()
	server, owner, battle := contestTestParty(t)
	if rewardProof {
		battle.EnableRewardAvailability()
		server.battles = map[uint32]*match.AdventureBattle{99: battle}
	}
	parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 {
		t.Fatal(parts)
	}
	return server, server.contest(99), server.screenGrants[parts[3]], parts[3]
}

func reviewViewportJPEG(t *testing.T) []byte {
	t.Helper()
	var frame bytes.Buffer
	if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	return frame.Bytes()
}

func TestContestSceneProbeDeadlineCannotBeRenewedByActualAssetTraffic(t *testing.T) {
	server, run, _, ticket := reviewContestSource(t, false)
	if demand := string(server.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'Q', nil))); demand != "S" {
		t.Fatal(demand)
	}
	_, encoded := sceneTestAsset(t)
	if got := sceneTestUpload(t, server, ticket, 'A', 1, encoded, 13); got != 'S' {
		t.Fatalf("real fragmented scene material failed: %c", got)
	}
	run.mu.Lock()
	deadlineStart := time.Now().Add(-2100 * time.Millisecond)
	run.recordingProbeAt = deadlineStart
	run.mu.Unlock()
	// Every G renews the legacy mobile-probe clock. This real second material
	// upload must still honor the contest's fixed no-first-frame deadline.
	if got := sceneTestUpload(t, server, ticket, 'A', 2, encoded, 58000); got != 'A' {
		t.Fatalf("material activity kept a zero-frame recording scene-only: %c", got)
	}
	run.mu.Lock()
	probeAt := run.recordingProbeAt
	run.mu.Unlock()
	if !run.archive.NegotiatingFormat() || !probeAt.Equal(deadlineStart) {
		t.Fatal("a material selected the video format or extended its first-frame deadline")
	}
}

func TestContestInitialRewardProofJPEGDoesNotStealSceneNegotiation(t *testing.T) {
	server, run, _, ticket := reviewContestSource(t, true)
	call := func(kind byte, data []byte) string {
		return string(server.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, kind, data)))
	}
	if demand := call('Q', nil); demand != "B" {
		t.Fatalf("real match's initial render proof did not request both streams: %q", demand)
	}
	if got := call('P', reviewViewportJPEG(t)); got == "E" {
		t.Fatal("legitimate initial reward proof rejected")
	}
	if !run.archive.NegotiatingFormat() {
		t.Fatal("initial reward-proof JPEG selected legacy before the two-second scene-first window")
	}
	raw, encoded := sceneTestAsset(t)
	if got := sceneTestUpload(t, server, ticket, 'A', 1, encoded, 58000); got != 'S' && got != 'B' {
		t.Fatal("capable source material rejected", got)
	}
	if got := sceneTestUpload(t, server, ticket, 'S', 2, sceneTestZip(t, sceneTestFrame(1, raw[4:36])), 58000); got != 'S' && got != 'B' {
		t.Fatal("capable source first scene rejected", got)
	}
	if !run.archive.SceneFormat() {
		t.Fatal("available scene was not preferred after the ordinary reward proof")
	}
}

func TestContestViewportFallbackRejectsHeaderOnlyJPEG(t *testing.T) {
	server, run, grant, ticket := reviewContestSource(t, false)
	call := func(kind byte, data []byte) string {
		return string(server.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, kind, data)))
	}
	call('Q', nil)
	run.mu.Lock()
	run.recordingProbeAt = time.Now().Add(-2100 * time.Millisecond)
	run.mu.Unlock()
	full := reviewViewportJPEG(t)
	if got := call('P', full); got != "A" {
		t.Fatalf("valid fallback JPEG failed: %q", got)
	}
	sos := bytes.Index(full, []byte{0xff, 0xda})
	if sos < 0 {
		t.Fatal("fixture has no JPEG start-of-scan")
	}
	headerOnly := full[:sos+2+int(binary.BigEndian.Uint16(full[sos+2:sos+4]))]
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(headerOnly)); err != nil || cfg.Width != 600 || cfg.Height != 520 {
		t.Fatal("header-only fixture does not reach the actual DecodeConfig gate", cfg, err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(headerOnly)); err == nil {
		t.Fatal("fixture unexpectedly contains decodable image pixels")
	}
	server.screenMu.Lock()
	grant.lastUpload = time.Time{}
	server.screenMu.Unlock()
	call('P', headerOnly)
	// The transport may retain its original ACK. The recording must reject the
	// non-video and fail certification, outside the global spectator lock.
	run.mu.Lock()
	complete := run.complete
	run.mu.Unlock()
	summary, err := run.archive.Close(100)
	if err != nil || summary.Frames != 1 || summary.VideoComplete || complete {
		t.Fatalf("header-only non-video counted as complete evidence: %+v, info=%t, err=%v", summary, complete, err)
	}
}

func TestContestSourceReconnectDoesNotRestartSceneFirstFrameDeadline(t *testing.T) {
	server, run, grant, ticket := reviewContestSource(t, false)
	call := func(value string) string {
		return string(server.spectatorScreenReply("127.0.0.1:9300", screenRequest(value, 'Q', nil)))
	}
	if demand := call(ticket); demand != "S" {
		t.Fatal(demand)
	}
	// Use the real elapsed deadline and real authenticated source replacement;
	// no clock field or frame sequence is manufactured for this regression.
	time.Sleep(2100 * time.Millisecond)
	if demand := call(ticket); demand != "A" {
		t.Fatalf("first source never reached JPEG fallback: %q", demand)
	}
	parts := strings.Split(server.executeSpectatorScreenCommand(grant.owner, []string{"screen", "source"}), "|")
	if len(parts) != 6 || parts[3] == ticket {
		t.Fatal("source retry did not actually replace its ticket", parts)
	}
	if demand := call(parts[3]); demand != "A" || !run.archive.NegotiatingFormat() {
		t.Fatalf("source reconnect renewed the recording's expired first-frame deadline: %q", demand)
	}
}
