package contests

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sceneZipFixture(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := zlib.NewWriter(&out)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func sceneMaterialFixture(t *testing.T, large bool) (string, []byte) {
	t.Helper()
	width := uint16(2)
	if large {
		width = 256
	}
	raw := append([]byte("QSA2"), make([]byte, 32)...)
	raw = binary.LittleEndian.AppendUint16(raw, width)
	raw = binary.LittleEndian.AppendUint16(raw, width)
	raw = append(raw, []byte("RGBA")...)
	pixels := make([]byte, int(width)*int(width)*4)
	random := rand.New(rand.NewSource(47))
	random.Read(pixels)
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 255
	}
	raw = append(raw, pixels...)
	key := sha256.Sum256(raw[36:])
	copy(raw[4:36], key[:])
	return hex.EncodeToString(key[:]), sceneZipFixture(t, raw)
}
func sceneFrameFixture(t *testing.T, sequence uint32, key string) []byte {
	t.Helper()
	raw := append([]byte("QSC2"), make([]byte, 16)...)
	binary.LittleEndian.PutUint32(raw[4:], sequence)
	binary.LittleEndian.PutUint16(raw[8:], 800)
	binary.LittleEndian.PutUint16(raw[10:], 600)
	binary.LittleEndian.PutUint16(raw[12:], 2)
	clear := make([]byte, 66)
	clear[2] = 48
	binary.LittleEndian.PutUint32(clear[16:], 0xff182030)
	binary.LittleEndian.PutUint16(clear[24:], 800)
	binary.LittleEndian.PutUint16(clear[26:], 600)
	binary.LittleEndian.PutUint32(clear[28:], math.Float32bits(1))
	raw = append(raw, clear...)
	draw := make([]byte, 66)
	draw[0] = 1
	draw[1] = 5
	draw[2] = 17
	copy(draw[4:16], []byte{5, 6, 8, 4, 0, 108, 4, 2, 3, 4, 2, 3})
	binary.LittleEndian.PutUint16(draw[24:], 800)
	binary.LittleEndian.PutUint16(draw[26:], 600)
	binary.LittleEndian.PutUint32(draw[28:], math.Float32bits(1))
	decoded, _ := hex.DecodeString(key)
	copy(draw[32:64], decoded)
	binary.LittleEndian.PutUint16(draw[64:], 4)
	raw = append(raw, draw...)
	for _, v := range [][5]float32{{20, 30, 1, 0, 0}, {180, 30, 1, 1, 0}, {20, 190, 1, 0, 1}, {180, 190, 1, 1, 1}} {
		for _, f := range v {
			raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(f))
		}
		raw = binary.LittleEndian.AppendUint32(raw, 0xffffffff)
	}
	return sceneZipFixture(t, raw)
}
func TestSceneArchiveRoundTripDeduplicatesMaterialsAndHasNoJPEGRecords(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	a, err := NewArchive(root, id, []byte(`{"replay_format":"scene-v2","map_id":1650}`))
	if err != nil {
		t.Fatal(err)
	}
	key, asset := sceneMaterialFixture(t, false)
	assets := map[string][]byte{key: asset}
	for index, at := range []uint32{0, 1000, 2000} {
		if err = a.Scene(at, sceneFrameFixture(t, uint32(index+1), key), assets); err != nil {
			t.Fatal(err)
		}
	}
	if err = a.Event(1000, []byte(`{"kind":"stage"}`)); err != nil {
		t.Fatal(err)
	}
	summary, err := a.Close(2500)
	if err != nil || !summary.VideoComplete || summary.Frames != 3 {
		t.Fatalf("%+v %v", summary, err)
	}
	raw, err := os.ReadFile(filepath.Join(root, id+".qcr"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte(sceneArchiveMagic)) {
		t.Fatal("wrong data format")
	}
	counts := map[byte]int{}
	for at := len(sceneArchiveMagic); at < len(raw); {
		if at+13 > len(raw) {
			t.Fatal("truncated record")
		}
		kind := raw[at]
		size := binary.BigEndian.Uint32(raw[at+9:])
		at += 13 + int(size)
		if at > len(raw) {
			t.Fatal("oversize record")
		}
		counts[kind]++
	}
	if counts['A'] != 1 || counts['S'] != 3 || counts['V'] != 0 {
		t.Fatalf("wrong data records %v", counts)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if !replay.SceneFormat() || !replay.CompleteVideo(2500) {
		t.Fatal("drawing coverage not verified")
	}
	if _, _, err = replay.Frame(1000); err == nil {
		t.Fatal("data replay exposed as JPEG")
	}
	blobs, err := replay.SceneFrame(0, map[string]bool{})
	if err != nil || len(blobs) != 2 || blobs[0].Kind != 'A' || blobs[1].Kind != 'S' {
		t.Fatalf("missing initial material dependencies %v %v", blobs, err)
	}
}
func TestSceneArchiveMissingAndTamperedMaterialsCannotProduceCertifiedReplay(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	a, err := NewArchive(root, id, []byte(`{"replay_format":"scene-v2"}`))
	if err != nil {
		t.Fatal(err)
	}
	key, asset := sceneMaterialFixture(t, false)
	frame := sceneFrameFixture(t, 1, key)
	if err = a.Scene(0, frame, nil); err == nil {
		t.Fatal("missing material accepted")
	}
	if err = a.Scene(0, frame, map[string][]byte{key: append(asset, 0)}); err == nil {
		t.Fatal("trailing compressed material accepted")
	}
	for _, at := range []uint32{0, 5000} {
		if err = a.Scene(at, frame, map[string][]byte{key: asset}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := a.Close(5000)
	if err != nil || summary.VideoComplete {
		t.Fatal("long gap certified", summary, err)
	}
	data, err := os.ReadFile(filepath.Join(root, id+".qcr"))
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 1
	if err = os.WriteFile(filepath.Join(root, id+".qcr"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = OpenReplay(root, id, summary.SHA256); err == nil {
		t.Fatal("archive corruption accepted")
	}
}
func TestSceneReplayFragmentationBootstrapsBeforeAdvancingAndSendsMaterialsOnce(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	a, err := NewArchive(root, id, []byte(`{"replay_format":"scene-v2"}`))
	if err != nil {
		t.Fatal(err)
	}
	key, asset := sceneMaterialFixture(t, true)
	for index, at := range []uint32{1200, 2200} {
		if err = a.Scene(at, sceneFrameFixture(t, uint32(index+1), key), map[string][]byte{key: asset}); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := a.Close(2500)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	stream := NewSceneStream(replay)
	now := time.Unix(1700000000, 0)
	var partial []byte
	materials, frames, chunks := 0, 0, 0
	for frames < 1 {
		chunk, err := stream.ChunkAt(now.Add(time.Duration(chunks)*time.Hour), 2500)
		if err != nil || len(chunk) < 16 || len(chunk) > 58015 || chunk[0] != 'C' {
			t.Fatalf("chunk %v %v", chunk, err)
		}
		offset := binary.BigEndian.Uint32(chunk[11:15])
		total := binary.BigEndian.Uint32(chunk[7:11])
		if int(offset) != len(partial) {
			t.Fatal("out of order chunk")
		}
		partial = append(partial, chunk[15:]...)
		chunks++
		if len(partial) == int(total) {
			z, err := zlib.NewReader(bytes.NewReader(partial))
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(z)
			z.Close()
			if err != nil {
				t.Fatal(err)
			}
			if chunk[1] == 'A' {
				materials++
				if string(raw[:4]) != "QSA2" {
					t.Fatal("material is an image frame")
				}
			} else {
				frames++
				if string(raw[:4]) != "QSC2" || binary.LittleEndian.Uint32(raw[4:]) != 1 {
					t.Fatal("startup skipped first snapshot")
				}
			}
			partial = nil
		}
		if chunks > 100 {
			t.Fatal("bootstrap did not finish")
		}
	}
	if materials != 1 || chunks < 3 {
		t.Fatalf("fragmentation not exercised materials=%d chunks=%d", materials, chunks)
	}
	chunk, err := stream.ChunkAt(now.Add(time.Duration(chunks-1)*time.Hour+2*time.Second), 2500)
	if err != nil || len(chunk) < 16 || chunk[1] != 'S' {
		t.Fatal("material resent or next snapshot missing", err)
	}
}
