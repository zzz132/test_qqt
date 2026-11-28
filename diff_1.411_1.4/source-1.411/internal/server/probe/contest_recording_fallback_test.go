package probe

import (
	"bytes"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestContestNoSceneFirstFrameNegotiatesRealViewportWithoutApprovingMissingEvidence(t *testing.T) {
	for _, partialAssets := range []bool{false, true} {
		name := "no_scene_data"
		if partialAssets {
			name = "materials_without_frame"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, _ := contestTestParty(t)
			run := server.contest(99)
			parts := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
			if len(parts) != 6 {
				t.Fatal(parts)
			}
			ticket := parts[3]
			call := func(kind byte, data []byte) []byte {
				return server.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, kind, data))
			}
			if demand := string(call('Q', nil)); demand != "S" && demand != "B" {
				t.Fatalf("first request did not prefer drawing data: %s", demand)
			}
			server.screenMu.Lock()
			grant := server.screenGrants[ticket]
			grant.sceneProbeAt = time.Now().Add(-2100 * time.Millisecond)
			if partialAssets {
				grant.scene = &scenePublisher{assets: map[string]sceneAsset{}}
			}
			server.screenMu.Unlock()
			run.mu.Lock()
			run.recordingProbeAt = time.Now().Add(-2100 * time.Millisecond)
			run.mu.Unlock()
			if demand := string(call('Q', nil)); demand != "A" {
				t.Fatalf("a renderer with no first frame remained permanently scene-only: %s", demand)
			}
			var frame bytes.Buffer
			if err := jpeg.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
				t.Fatal(err)
			}
			if got := server.spectatorScreenReply("192.0.2.1:1", screenRequest(ticket, 'P', frame.Bytes())); string(got) != "E" || !run.archive.NegotiatingFormat() {
				t.Fatal("fallback bypassed authenticated-source checks")
			}
			for index := 0; index < 2; index++ {
				server.screenMu.Lock()
				grant.lastUpload = time.Time{}
				server.screenMu.Unlock()
				if got := string(call('P', frame.Bytes())); got != "A" {
					t.Fatalf("real viewport frame rejected: %s", got)
				}
			}
			if run.archive.NegotiatingFormat() || run.archive.SceneFormat() {
				t.Fatal("successful fallback was not fixed for the remainder of this run")
			}
			run.mu.Lock()
			run.finishingAt, run.finishStatus = time.Now(), "failed"
			run.mu.Unlock()
			server.finalizeContest(99)
			result, err := server.playerStore.ContestResult(t.Context(), run.id)
			if err != nil || !result.VideoComplete || result.InformationComplete {
				t.Fatalf("recording compatibility silently approved missing damage attestation: %+v %v", result, err)
			}
			if err := server.playerStore.SelectContest(t.Context(), owner.UIN, run.id, time.Now()); err != nil {
				t.Fatalf("recorded own result could not be published: %v", err)
			}
			viewer := &connectionSession{UIN: 3, Profile: game.DefaultPlayerProfile(), localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9010"}
			viewer.liveUIN.Store(3)
			view := strings.Split(server.createContestReplay(viewer, result), "|")
			if len(view) != 7 || view[2] != "VIEW" {
				t.Fatalf("saved viewport replay unavailable: %v", view)
			}
			server.screenMu.Lock()
			server.screenGrants[view[3]].replayStart = time.Now().Add(-time.Second)
			server.screenMu.Unlock()
			got := server.spectatorScreenReply("127.0.0.1:9020", screenRequest(view[3], 'V', make([]byte, 4)))
			if len(got) <= 5 || got[0] != 'F' || !bytes.Equal(got[5:], frame.Bytes()) {
				t.Fatal("fallback did not replay its actual authenticated battle viewport")
			}
			server.screenMu.Lock()
			replay := server.screenGrants[view[3]].replay
			delete(server.screenGrants, view[3])
			server.screenMu.Unlock()
			replay.Close()
		})
	}
}
