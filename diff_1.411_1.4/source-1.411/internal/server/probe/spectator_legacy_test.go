package probe

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// The original desktop module uses exactly response[0] == 'A' to enable JPEG.
// A phone's new scene request must not disable that source for desktop patrol.
func TestSpectatorLegacyJPEGSurvivesUnansweredSceneDemand(t *testing.T) {
	s, m, _, ticket := mobileTestServer(t)
	g := s.screenGrants[ticket]
	now := time.Now()
	m.sessions["scene-test"] = &mobileSession{uin: 1, expires: now.Add(time.Minute), watch: &mobileWatch{scene: true, source: g, seen: now}}
	admin := &connectionSession{UIN: 1, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9001"}
	admin.liveUIN.Store(1)
	view := strings.Split(s.executeSpectatorScreenCommand(admin, []string{"screen", "watch", "63"}), "|")
	if len(view) != 6 || view[2] != "VIEW" {
		t.Fatal(view)
	}
	if got := s.sceneDemandLocked(g, now); got != 'B' {
		t.Fatalf("initial discovery = %c", got)
	}
	// Advance only the compatibility clock, keeping both actual viewer tickets live.
	if got := s.sceneDemandLocked(g, now.Add(2500*time.Millisecond)); got != 'A' {
		t.Fatalf("old response[0]=='A' publisher remains stopped after scene probe: %c", got)
	}
	jpeg := validRewardProof(t)
	if got := s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'P', jpeg)); string(got) != "A" {
		t.Fatalf("legacy publisher ack %q", got)
	}
	got := s.spectatorScreenReply("127.0.0.1:9301", screenRequest(view[3], 'V', make([]byte, 4)))
	if len(got) < 5 || got[0] != 'F' || !bytes.Equal(got[5:], jpeg) {
		t.Fatal("desktop did not receive original JPEG")
	}
	// A slow, scene-capable source can still prove its capability later.
	_, asset := sceneTestAsset(t)
	if reply := sceneTestUpload(t, s, ticket, 'A', 1, asset, 64); reply != 'B' {
		t.Fatalf("late scene-capable source did not recover: %c", reply)
	}
}

func TestSpectatorLegacyPublishingControlsStayPrivate(t *testing.T) {
	s, _, owner, _ := mobileTestServer(t)
	owner.Profile.MutedUntil = time.Now().Add(time.Hour).Unix()
	if err := s.playerStore.Save(t.Context(), owner.UIN, owner.Profile); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"/qqt screen source", "/qqt screen off", "/kinchat off"} {
		request := spectatorWhisperRequest(t, owner.UIN, 1, command)
		result := s.handleChatMessage(owner, "legacy-muted-screen", request)
		if !result.handled || len(result.response) != 0 || !strings.HasPrefix(result.result, "qqt_spectator_") {
			t.Fatalf("private transport control %q was not handled privately: %s", command, result.result)
		}
	}
	for _, command := range []string{"/qqt screen spoof text", "/qqt screen off extra"} {
		result := s.handleChatMessage(owner, "legacy-muted-human", spectatorWhisperRequest(t, owner.UIN, 1, command))
		if !result.handled || len(result.response) != 0 {
			t.Fatalf("unsupported private control reached chat: %q", command)
		}
	}
}
