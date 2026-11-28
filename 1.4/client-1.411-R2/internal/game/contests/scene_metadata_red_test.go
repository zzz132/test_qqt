package contests

import "testing"

func TestSceneMetadataCannotSilentlyRecordJPEG(t *testing.T) {
	a, err := NewArchive(t.TempDir(), "0123456789abcdef0123456789abcdef", []byte(`{"replay_format":"scene-v2"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(0)
	if err = a.Frame(0, []byte{255, 216, 255, 217}); err == nil {
		t.Fatal("JPEG image accepted for a scene-data recording")
	}
}
