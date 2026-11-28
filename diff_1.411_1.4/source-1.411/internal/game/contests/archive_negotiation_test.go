package contests

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"testing"
)

func negotiatedViewportJPEG(t *testing.T) []byte {
	t.Helper()
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func negotiatedArchive(t *testing.T) (*Archive, string, string) {
	t.Helper()
	root, id := t.TempDir(), "0123456789abcdef0123456789abcdef"
	metadata, _ := json.Marshal(map[string]any{"replay_format": NegotiatedReplayFormat, "map_id": 1650})
	a, err := NewArchive(root, id, metadata)
	if err != nil {
		t.Fatal(err)
	}
	if !a.NegotiatingFormat() || !a.AcceptsScene() || a.SceneFormat() {
		t.Fatal("archive chose a video format before any validated frame")
	}
	if err = a.Event(0, []byte(`{"kind":"begin"}`)); err != nil {
		t.Fatal(err)
	}
	return a, root, id
}

func TestNegotiatedArchiveFirstScenePreservesEventsAndStrictCoverage(t *testing.T) {
	a, root, id := negotiatedArchive(t)
	key, asset := sceneMaterialFixture(t, false)
	first := sceneFrameFixture(t, 1, key)
	if err := a.Scene(100, first, nil); err == nil || !a.NegotiatingFormat() {
		t.Fatal("an incomplete snapshot selected the format")
	}
	for index, at := range []uint32{100, 1100, 2100} {
		if err := a.Scene(at, sceneFrameFixture(t, uint32(index+1), key), map[string][]byte{key: asset}); err != nil {
			t.Fatal(err)
		}
	}
	if a.NegotiatingFormat() || !a.SceneFormat() {
		t.Fatal("first scene did not freeze the drawing-data format")
	}
	if err := a.Frame(2200, []byte{255, 216, 255, 217}); err == nil {
		t.Fatal("late JPEG changed a scene archive")
	}
	summary, err := a.Close(2500)
	if err != nil || !summary.VideoComplete || summary.Events != 1 || summary.Frames != 3 {
		t.Fatalf("%+v %v", summary, err)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if !replay.SceneFormat() || !replay.CompleteVideo(2500) {
		t.Fatal("negotiated drawing recording cannot be verified or replayed")
	}
}

func TestNegotiatedArchiveViewportFallbackRetainsEventsAndFreezesFormat(t *testing.T) {
	a, root, id := negotiatedArchive(t)
	if err := a.Frame(2000, []byte("invalid")); err == nil || !a.NegotiatingFormat() {
		t.Fatal("invalid JPEG selected the format")
	}
	first := negotiatedViewportJPEG(t)
	for _, at := range []uint32{2500, 3500, 4500} {
		if err := a.Frame(at, first); err != nil {
			t.Fatal(err)
		}
	}
	if a.NegotiatingFormat() || a.AcceptsScene() || a.SceneFormat() {
		t.Fatal("viewport fallback did not freeze its own format")
	}
	key, asset := sceneMaterialFixture(t, false)
	if err := a.Scene(4600, sceneFrameFixture(t, 1, key), map[string][]byte{key: asset}); err == nil {
		t.Fatal("late scene changed the viewport archive")
	}
	summary, err := a.Close(5000)
	if err != nil || !summary.VideoComplete || summary.Events != 1 {
		t.Fatalf("%+v %v", summary, err)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if replay.SceneFormat() || !replay.CompleteVideo(5000) {
		t.Fatal("viewport fallback bypassed or failed actual coverage checking")
	}
	_, frame, err := replay.Frame(2500)
	if err != nil || !bytes.Equal(frame, first) {
		t.Fatal("fallback replay lost its first real frame")
	}
}

func TestNegotiatedArchiveMissingOrGappedVideoNeverBecomesComplete(t *testing.T) {
	for _, frames := range [][]uint32{nil, {6000, 7000}, {0, 4000}, {0, 1000}} {
		a, _, _ := negotiatedArchive(t)
		frame := negotiatedViewportJPEG(t)
		for _, at := range frames {
			if err := a.Frame(at, frame); err != nil {
				t.Fatal(err)
			}
		}
		summary, err := a.Close(10000)
		if err != nil || summary.VideoComplete || summary.Events != 1 {
			t.Fatalf("missing beginning, middle or end certified: %+v %v", summary, err)
		}
	}
}

func TestNegotiatedArchivePendingJournalIsBoundedAndCountedOnce(t *testing.T) {
	a, _, _ := negotiatedArchive(t)
	payload, _ := json.Marshal(map[string]string{"kind": string(bytes.Repeat([]byte{'x'}, maximumRecordBytes-100))})
	for index := 0; index < 6; index++ {
		if err := a.Event(uint32(index), payload); err != nil {
			t.Fatal(err)
		}
	}
	if a.NegotiatingFormat() || a.pendingBytes != 0 || len(a.pendingEvents) != 0 {
		t.Fatal("missing video allowed the in-memory journal to grow without bound")
	}
	summary, err := a.Close(1000)
	if err != nil || summary.VideoComplete || summary.Events != 7 {
		t.Fatalf("journal lost or double counted events: %+v %v", summary, err)
	}
}
