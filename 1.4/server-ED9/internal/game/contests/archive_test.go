package contests

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveRoundTripTimingAndTamperDetection(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	a, err := NewArchive(root, id, []byte(`{"map_id":1650,"role_id":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Event(0, []byte(`{"kind":"begin"}`)); err != nil {
		t.Fatal(err)
	}
	first, second := []byte{255, 216, 1, 255, 217}, []byte{255, 216, 2, 255, 217}
	if err = a.Frame(0, first); err != nil {
		t.Fatal(err)
	}
	if err = a.Frame(1000, second); err != nil {
		t.Fatal(err)
	}
	summary, err := a.Close(1500)
	if err != nil {
		t.Fatal(err)
	}
	if !summary.VideoComplete || summary.Frames != 2 || summary.Events != 1 {
		t.Fatalf("summary %+v", summary)
	}
	r, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	seq, data, err := r.Frame(999)
	if err != nil || seq == 0 || !bytes.Equal(data, first) {
		t.Fatalf("first %d %v %v", seq, data, err)
	}
	if seq, _, err = r.Frame(999); err != nil || seq != 0 {
		t.Fatalf("repeated frame %d %v", seq, err)
	}
	seq, data, err = r.Frame(1000)
	if err != nil || seq == 0 || !bytes.Equal(data, second) {
		t.Fatalf("second %d %v %v", seq, data, err)
	}
	r.Close()
	path := filepath.Join(root, id+".qcr")
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[20] ^= 1
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenReplay(root, id, summary.SHA256); err == nil {
		t.Fatal("modified recording accepted")
	}
}

func TestArchiveIncompleteVideoCannotCertifyFirstPlace(t *testing.T) {
	a, err := NewArchive(t.TempDir(), "0123456789abcdef0123456789abcdef", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []uint32{0, 100, 5000, 10000} {
		if err = a.Frame(at, []byte{255, 216, 255, 217}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := a.Close(20000)
	if err != nil {
		t.Fatal(err)
	}
	if summary.VideoComplete || summary.MaximumFrameGapMS != 5000 {
		t.Fatalf("gap accepted %+v", summary)
	}
	if _, err = NewArchive(t.TempDir(), "../outside", []byte(`{}`)); err == nil {
		t.Fatal("path accepted")
	}
}
