package adventureicons

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"qqtang/internal/game/petassets"
	"testing"
)

// v3 hashes of the retained 31..38 medals: they must never be regenerated.
var retainedHashes = map[int]string{
	31: "a766df056e40d69693953e7dbb6eeb15373cb2ab2d1e0fe05524d842c11fb2f8",
	32: "090ebac38b2e7a47a7e25e4bf74190007151cbde5e1635cee4fd9d69e029fbb9",
	33: "4cbf3adbf283a503572f348eb2305818c56dd16859ac5fb6e70c6e31122f6c5a",
	34: "3b1fef2f0f464680f40b5f6f6a21b257b4abf96b24206a95c4a602ea5178c0d4",
	35: "710a953c7d617f303a50f6273077849d70e2c52bf5ed81081977569d81e33ade",
	36: "4aea2ba99187d176dc3eb4df4d3cb0685e95d621f6047413327e56334f95afdd",
	37: "611b888c50c7e65f2ecfb778f87c9ae45d797b24190d51b48d064c3f0f709aff",
	38: "1fbbc4ff4fd071018e990e898d37d33e33e2298db7f17b3a411c08d9a1285dca",
}

func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestTopRanksAnimateOnOneFixedSilhouette(t *testing.T) {
	m, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, level := range m.Levels {
		raw, err := Resource(manifestPath(level))
		if err != nil {
			t.Fatal(err)
		}
		if want, ok := retainedHashes[level]; ok && hash(raw) != want {
			t.Fatalf("level %d art changed", level)
		}
		frames, err := parseFrames(raw)
		if err != nil {
			t.Fatal(err)
		}
		wantFrames := 1
		if level >= 39 {
			wantFrames = 8
			if binary.LittleEndian.Uint32(raw[52:56]) != 3 {
				t.Fatal("retail RGB565+alpha format required")
			}
		}
		if len(frames) != wantFrames || m.Frames[fmt.Sprint(level)] != wantFrames {
			t.Fatalf("level %d frame count %d/%d want %d", level, len(frames), m.Frames[fmt.Sprint(level)], wantFrames)
		}
		for i, f := range frames {
			if !bytes.Equal(f.alpha, frames[0].alpha) {
				t.Fatalf("level %d frame %d moved the silhouette", level, i)
			}
			if seen[string(f.plane)] {
				t.Fatalf("level %d frame %d repeats another frame", level, i)
			}
			seen[string(f.plane)] = true
		}
		if level >= 39 {
			// The shimmer must be confined to the polished highlights: the
			// approved base is frame 0 and only part of it may change.
			changed := 0
			for i := range frames[0].plane {
				if frames[0].plane[i] != frames[4].plane[i] {
					changed++
				}
			}
			visible := 0
			for _, a := range frames[0].alpha {
				if a != 0 {
					visible++
				}
			}
			if changed == 0 || changed >= visible {
				t.Fatalf("level %d highlight coverage %d/%d is not a partial shimmer", level, changed, visible)
			}
		}
	}
}

func TestInstallIsClosedLoopAndIdempotent(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "object/ui/level/medal/030.img")
	if err := os.MkdirAll(filepath.Dir(legacy), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	m, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n != len(m.Files) {
		t.Fatalf("install: %d %v want %d files", n, err, len(m.Files))
	}
	if n, err := Install(root); err != nil || n != 0 {
		t.Fatalf("repeat install: %d %v", n, err)
	}
	if data, _ := os.ReadFile(legacy); !bytes.Equal(data, []byte("original")) {
		t.Fatal("legacy medal overwritten")
	}
	// Every declared file must be on disk with its declared hash.
	for path, want := range m.Files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		if hash(data) != want {
			t.Fatalf("installed bytes differ: %s", path)
		}
	}
}

func TestUpgradeFromV3TopRanksKeepsOtherArtAndDropsOldPlanes(t *testing.T) {
	root := t.TempDir()
	var old priorManifest
	raw, err := previousTopFS.ReadFile("previous-top/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	for rel, want := range old.Files {
		data, err := previousTopFS.ReadFile("previous-top/" + filepath.Base(rel))
		if err != nil {
			t.Fatal(err)
		}
		if hash(data) != want {
			t.Fatalf("previous-top fixture changed: %s", rel)
		}
		dest := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	oldIndex, err := previousTopFS.ReadFile("previous-top/index.bin")
	if err != nil {
		t.Fatal(err)
	}
	other := append([]byte{}, oldIndex[:92]...)
	binary.LittleEndian.PutUint32(other[8:12], 1)
	other[12] ^= 0x80
	installed, err := petassets.MergeIndex(oldIndex, other)
	if err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, "res/qqt-hd/index.bin")
	if err := os.MkdirAll(filepath.Dir(indexPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, installed, 0644); err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	current, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		t.Fatal(err)
	}
	want, err := petassets.MergeIndex(current, other)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("upgrade left stale top-rank keys or removed other art")
	}
	for _, key := range []string{
		"8c77e99655e31789a86675ec37afcbe56566351793029b1c680ac3e72d7980d6",
		"35e5109dd46e1d161a9eebce14b3354066a6c8a31a21ef14e3aedfe9a8be623b",
	} {
		rawKey, _ := hex.DecodeString(key)
		if bytes.Contains(got, rawKey) {
			t.Fatalf("superseded HD key survived: %s", key)
		}
	}
	if n, err := Install(root); err != nil || n != 0 {
		t.Fatalf("upgrade repeat install: %d %v", n, err)
	}
}

func TestUpgradeFrom20pxRetainsOtherArtAndHasExactIndexUnion(t *testing.T) {
	root := t.TempDir()
	for level := 31; level <= 40; level++ {
		data, err := previous20.ReadFile(fmt.Sprintf("previous20/%03d.img", level))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, fmt.Sprintf("object/ui/level/adventure/%03d.img", level))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := previous20.ReadFile("previous20/index.bin")
	other := append([]byte{}, old[:92]...)
	binary.LittleEndian.PutUint32(other[8:12], 1)
	other[12] ^= 0x80
	index, err := petassets.MergeIndex(old, other)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "res/qqt-hd/index.bin")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, index, 0644); err != nil {
		t.Fatal(err)
	}
	m, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n != len(m.Files) {
		t.Fatal(n, err)
	}
	current, _ := Resource("res/qqt-hd/index.bin")
	want, _ := petassets.MergeIndex(current, other)
	got, _ := os.ReadFile(path)
	if !bytes.Equal(got, want) {
		t.Fatal("upgrade left stale badge keys or removed other art")
	}
	if n, err := Install(root); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	old[60] ^= 1
	if _, err := withoutPreviousBadgeIndex(old); err == nil {
		t.Fatal("unknown HD modification accepted")
	}
}

func TestInstallRejectsUnknownOwnedPathBeforeWriting(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "object/ui/level/adventure/040.img")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("someone else's art"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(root); err == nil {
		t.Fatal("collision accepted")
	}
	if _, err := os.Stat(filepath.Join(root, "object/ui/level/adventure/031.img")); !os.IsNotExist(err) {
		t.Fatal("partial install before preflight")
	}
}

func TestParseFramesRejectsInconsistentDeclarations(t *testing.T) {
	raw := mustResource(t, manifestPath(31))
	broken := append([]byte{}, raw...)
	binary.LittleEndian.PutUint32(broken[16:20], 2)
	if _, err := parseFrames(broken); err == nil {
		t.Fatal("declared frame count mismatch accepted")
	}
	trailing := append(append([]byte{}, raw...), 0)
	if _, err := parseFrames(trailing); err == nil {
		t.Fatal("trailing bytes accepted")
	}
	staleHeader := append([]byte{}, raw...)
	binary.LittleEndian.PutUint32(staleHeader[12:16], 25)
	if _, err := parseFrames(staleHeader); err == nil {
		t.Fatal("non-retail header size accepted")
	}
	offsetFrame := append([]byte{}, raw...)
	binary.LittleEndian.PutUint32(offsetFrame[44:48], 1)
	if _, err := parseFrames(offsetFrame); err == nil {
		t.Fatal("shifted frame origin accepted")
	}
	// The installer must not accept an index whose record bytes drifted from
	// the exact superseded allowlist.
	old, err := previousTopFS.ReadFile("previous-top/index.bin")
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte{}, old...)
	tampered[60] ^= 1
	if _, err := withoutSupersededTopIndex(tampered); err == nil {
		t.Fatal("unknown top-rank HD modification accepted")
	}
}

func TestIndexRejectsMalformedDimsAndUnreferencedRecords(t *testing.T) {
	index := mustResource(t, "res/qqt-hd/index.bin")
	// MergeIndex accepts any 2x relation, so a 25x20/50x40 record has to be
	// refused by the adventure loader itself.
	squashed := append([]byte{}, index...)
	record := squashed[12:92]
	binary.LittleEndian.PutUint32(record[36:40], 20)
	binary.LittleEndian.PutUint32(record[44:48], 40)
	if _, err := petassets.MergeIndex(nil, squashed); err != nil {
		t.Fatalf("fixture should still satisfy MergeIndex: %v", err)
	}
	if _, err := parseIndex(squashed); err == nil {
		t.Fatal("non-square HD record accepted")
	}
	duplicate := append(append([]byte{}, index...), index[12:92]...)
	binary.LittleEndian.PutUint32(duplicate[8:12], binary.LittleEndian.Uint32(index[8:12])+1)
	if _, err := parseIndex(duplicate); err == nil {
		t.Fatal("duplicate HD key accepted")
	}
	records, err := parseIndex(index)
	if err != nil {
		t.Fatal(err)
	}
	referenced := map[[32]byte]frameIndex{}
	for key, value := range records {
		if len(referenced) == 1 {
			break
		}
		referenced[key] = value
	}
	if err := indexCoversExactly(records, referenced); err == nil {
		t.Fatal("unreferenced HD record accepted")
	}
	if err := indexCoversExactly(referenced, referenced); err != nil {
		t.Fatal(err)
	}
	other := map[[32]byte]frameIndex{{1}: {frame: 0}}
	otherRecords := map[[32]byte]frameIndex{{2}: {frame: 0}}
	if err := indexCoversExactly(otherRecords, other); err == nil {
		t.Fatal("unreferenced key accepted")
	}
}

func mustResource(t *testing.T, path string) []byte {
	t.Helper()
	data, err := Resource(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
