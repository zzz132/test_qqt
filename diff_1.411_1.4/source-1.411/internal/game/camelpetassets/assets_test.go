package camelpetassets

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/petassets"
)

func TestAnimationsShrinkTwentyFivePercentAndRetainCleanRGBA(t *testing.T) {
	m, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	if m.HDUploadKeys != 98 {
		t.Fatalf("HD frames = %d, want 96 animations + 2 portraits", m.HDUploadKeys)
	}
	for model, limit := range map[uint32][2]uint32{129: {95, 91}, 130: {119, 113}} {
		for _, action := range []string{"stand", "walk"} {
			raw, err := Resource(fmt.Sprintf("object/pet/pet%d_%s.img", model, action))
			if err != nil {
				t.Fatal(err)
			}
			if binary.LittleEndian.Uint32(raw[16:20]) != 24 || binary.LittleEndian.Uint32(raw[20:24]) != 4 {
				t.Fatal("native client needs six frames per direction")
			}
			cursor := 40
			for frame := 0; frame < 24; frame++ {
				x, y := int32(binary.LittleEndian.Uint32(raw[cursor+4:cursor+8])), int32(binary.LittleEndian.Uint32(raw[cursor+8:cursor+12]))
				mode, w, h := binary.LittleEndian.Uint32(raw[cursor+12:cursor+16]), binary.LittleEndian.Uint32(raw[cursor+16:cursor+20]), binary.LittleEndian.Uint32(raw[cursor+20:cursor+24])
				if mode != 8 || w == 0 || h == 0 || w > limit[0] || h > limit[1] || x+int32(w/2) != 50 || y+int32(h) != 86 {
					t.Fatalf("model %d %s frame %d: misplaced or oversized native sprite (%d,%d) %dx%d", model, action, frame, x, y, w, h)
				}
				pixels := raw[cursor+28 : cursor+28+int(w*h*4)]
				visible := 0
				for index := 3; index < len(pixels); index += 4 {
					if pixels[index] == 0 && (pixels[index-3] != 0 || pixels[index-2] != 0 || pixels[index-1] != 0) {
						t.Fatal("invisible RGB halo in native sprite")
					}
					if pixels[index] == 255 {
						visible++
					}
				}
				if visible < 50 {
					t.Fatal("empty native animation frame")
				}
				cursor += 28 + int(w*h*4)
			}
			if cursor != len(raw) {
				t.Fatal("animation has trailing data")
			}
		}
	}
}

func writeFixture(t *testing.T, root, relative string, data []byte) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRetainsOtherPetsAndHDIndexAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	prior := []byte("[Pet25029]\r\nLevel1=100\r\nLevel4=48\r\nLevel7=49\r\n\r\n[Pet25914]\r\nLevel1=100\r\nLevel4=127\r\nLevel7=128\r\n")
	writeFixture(t, root, "config/PetCfg.ini", prior)
	for _, name := range []string{"pet100_stand.img", "pet100_walk.img", "pet127_stand.img"} {
		writeFixture(t, root, "object/pet/"+name, []byte("unchanged "+name))
	}
	owned, _ := Resource("res/qqt-hd/index.bin")
	uiIndex := append([]byte{}, owned[:92]...)
	binary.LittleEndian.PutUint32(uiIndex[8:12], 1)
	for index := 12; index < 44; index++ {
		uiIndex[index] = 0xa5
	}
	writeFixture(t, root, "res/qqt-hd/index.bin", uiIndex)
	m, _ := Validate()
	if changed, err := Install(root); err != nil || changed != len(m.Files)+1 {
		t.Fatalf("install = %d, %v", changed, err)
	}
	config, _ := os.ReadFile(filepath.Join(root, "config", "PetCfg.ini"))
	if !bytes.HasPrefix(config, prior) || !bytes.Contains(config, []byte("Level1=100\r\nLevel4=129\r\nLevel7=130")) {
		t.Fatal("unrelated config or growth mapping changed")
	}
	for _, name := range []string{"pet100_stand.img", "pet100_walk.img", "pet127_stand.img"} {
		raw, _ := os.ReadFile(filepath.Join(root, "object", "pet", name))
		if string(raw) != "unchanged "+name {
			t.Fatal("original pet resource changed")
		}
	}
	merged, _ := os.ReadFile(filepath.Join(root, "res", "qqt-hd", "index.bin"))
	if binary.LittleEndian.Uint32(merged[8:12]) != uint32(m.HDUploadKeys+1) || !bytes.Contains(merged, uiIndex[12:]) {
		t.Fatal("existing HD UI entry lost")
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat install = %d, %v", changed, err)
	}
}

func TestCollisionPreflightLeavesClientUntouched(t *testing.T) {
	for _, test := range []struct{ name, config, occupied, want string }{
		{"pet type", "[Pet25915]\r\nLevel1=100\r\nLevel4=48\r\nLevel7=49\r\n", "", "different growth models"},
		{"adjacent duplicate", "[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n", "", "duplicate"},
		{"other species model", "[Pet25029]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=49\r\n", "", "already used"},
		{"animation path", "[PetExperience]\r\nExpTable=0,180,580\r\n", "object/pet/pet129_stand.img", "already assigned"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, "config/PetCfg.ini", []byte(test.config))
			if test.occupied != "" {
				writeFixture(t, root, test.occupied, []byte("other artwork"))
			}
			if changed, err := Install(root); changed != 0 || err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("preflight = %d, %v", changed, err)
			}
			config, _ := os.ReadFile(filepath.Join(root, "config", "PetCfg.ini"))
			if string(config) != test.config {
				t.Fatal("failed preflight changed config")
			}
			if _, err := os.Stat(filepath.Join(root, "res")); !os.IsNotExist(err) {
				t.Fatal("partial assets written after collision")
			}
		})
	}
}

func TestUpgradeRetiresOnlyKnownPreviousHDPlanes(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "config/PetCfg.ini", []byte("[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n"))
	other := append([]byte{}, previousIndex[:92]...)
	binary.LittleEndian.PutUint32(other[8:12], 1)
	for i := 12; i < 44; i++ {
		other[i] = 0xa5
	}
	combined, err := petassets.MergeIndex(previousIndex, other)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, root, "res/qqt-hd/index.bin", combined)
	if _, err := Install(root); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "res/qqt-hd/index.bin"))
	current, _ := Resource("res/qqt-hd/index.bin")
	want, _ := petassets.MergeIndex(current, other)
	if !bytes.Equal(got, want) {
		t.Fatal("upgrade retained dead camel keys or removed other assets")
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat upgrade: %d %v", changed, err)
	}
	// A same-key record with an unknown interpretation is never silently removed.
	damaged := append([]byte{}, previousIndex...)
	damaged[60] ^= 1
	if _, err := withoutPreviousCamelIndex(damaged); err == nil {
		t.Fatal("changed previous plane accepted")
	}
}

func TestPreviousAssetAllowlistIsExact(t *testing.T) {
	var old map[string]string
	if err := json.Unmarshal(previousDigestsJSON, &old); err != nil {
		t.Fatal(err)
	}
	if len(old) != 7 {
		t.Fatal("previous asset allowlist must contain exactly seven known resources")
	}
	for path, hash := range old {
		if !strings.HasSuffix(path, ".img") || len(hash) != 64 {
			t.Fatal("invalid prior digest")
		}
		raw, err := Resource(path)
		if err != nil {
			t.Fatal(err)
		}
		if digest(raw) == hash {
			t.Fatal("expected new source-derived art differs from shipped low resolution art")
		}
	}
}

func TestEveryCamelFrameHasIndependentDoubleResolutionPlane(t *testing.T) {
	index, _ := Resource("res/qqt-hd/index.bin")
	records := map[string][]byte{}
	for p := 12; p < len(index); p += 80 {
		records[string(index[p:p+32])] = index[p : p+80]
	}
	for _, model := range []int{129, 130} {
		maxHeight := uint32(0)
		for _, action := range []string{"stand", "walk"} {
			raw, _ := Resource(fmt.Sprintf("object/pet/pet%d_%s.img", model, action))
			p := 40
			for frame := 0; frame < 24; frame++ {
				w, h := binary.LittleEndian.Uint32(raw[p+16:p+20]), binary.LittleEndian.Uint32(raw[p+20:p+24])
				if h > maxHeight {
					maxHeight = h
				}
				plane := raw[p+28 : p+28+int(w*h*4)]
				key := append([]byte("QQTHDS01"), raw[p+12:p+24]...)
				key = append(key, plane...)
				sum := sha256.Sum256(key)
				record, ok := records[string(sum[:])]
				if !ok {
					t.Fatal("missing animation HD mapping")
				}
				if binary.LittleEndian.Uint32(record[40:44]) != w*2 || binary.LittleEndian.Uint32(record[44:48]) != h*2 {
					t.Fatal("not double resolution")
				}
				pixels, err := Resource("res/qqt-hd/pixels/" + hex.EncodeToString(record[48:80]) + ".bin")
				if err != nil {
					t.Fatal(err)
				}
				if len(pixels) != 16+int(w*h*16) || string(pixels[:8]) != "QTHDPIX1" {
					t.Fatal("bad HD plane")
				}
				// Independent sampling must retain more than a nearest-neighbour native enlargement.
				different := false
				for y := uint32(0); y < h*2 && !different; y++ {
					for x := uint32(0); x < w*2; x++ {
						native := ((y/2)*w + x/2) * 4
						physical := (y*w*2+x)*4 + 16
						if !bytes.Equal(plane[native:native+4], pixels[physical:physical+4]) {
							different = true
							break
						}
					}
				}
				if !different {
					t.Fatal("HD is merely an enlarged low-resolution sprite")
				}
				p += 28 + int(w*h*4)
			}
		}
		target := uint32(91)
		if model == 130 {
			target = 113
		}
		if maxHeight != target {
			t.Fatal("camel no longer matches 75 percent of shipped enlarged height")
		}
	}
}

func TestEveryFrameIs75PercentOfEnlargedAndKeepsSignedAnchor(t *testing.T) {
	negativeOffsets := 0
	for _, model := range []int{129, 130} {
		for _, action := range []string{"stand", "walk"} {
			relative := fmt.Sprintf("object/pet/pet%d_%s.img", model, action)
			old, err := os.ReadFile(filepath.Join("testdata", "previous-enlarged", filepath.FromSlash(relative)))
			if err != nil {
				t.Fatal(err)
			}
			current, err := Resource(relative)
			if err != nil {
				t.Fatal(err)
			}
			a, b := 40, 40
			for frame := 0; frame < 24; frame++ {
				ow, oh := binary.LittleEndian.Uint32(old[a+16:a+20]), binary.LittleEndian.Uint32(old[a+20:a+24])
				w, h := binary.LittleEndian.Uint32(current[b+16:b+20]), binary.LittleEndian.Uint32(current[b+20:b+24])
				x, y := int32(binary.LittleEndian.Uint32(current[b+4:b+8])), int32(binary.LittleEndian.Uint32(current[b+8:b+12]))
				if w != (ow*75+50)/100 || h != (oh*75+50)/100 || x+int32(w/2) != 50 || y+int32(h) != 86 {
					t.Fatalf("%s frame%d size/anchor", relative, frame)
				}
				if x < 0 || y < 0 {
					negativeOffsets++
				}
				a += 28 + int(ow*oh*4)
				b += 28 + int(w*h*4)
			}
		}
	}
	if negativeOffsets == 0 {
		t.Fatal("signed frame offsets not exercised")
	}
	var stable map[string]string
	if err := json.Unmarshal(previousStableDigestsJSON, &stable); err != nil {
		t.Fatal(err)
	}
	for path, expected := range stable {
		if strings.HasPrefix(path, "res/") {
			raw, err := Resource(path)
			if err != nil || digest(raw) != expected {
				t.Fatalf("unrequested portrait/card change: %s", path)
			}
		}
	}
}

func TestShippedAndMixedIndexUpgradesAreExactAndIdempotent(t *testing.T) {
	for _, test := range []struct {
		name, fixture  string
		index, digests []byte
		mixed          bool
	}{
		{"stable", "previous-stable", previousStableIndex, previousStableDigestsJSON, false},
		{"stable-mixed", "previous-stable", previousStableIndex, previousStableDigestsJSON, true},
		{"enlarged", "previous-enlarged", previousEnlargedIndex, previousEnlargedDigestsJSON, false},
		{"enlarged-mixed", "previous-enlarged", previousEnlargedIndex, previousEnlargedDigestsJSON, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			config := []byte("[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n")
			writeFixture(t, root, "config/PetCfg.ini", config)
			var hashes map[string]string
			if err := json.Unmarshal(test.digests, &hashes); err != nil {
				t.Fatal(err)
			}
			for _, model := range []int{129, 130} {
				for _, action := range []string{"stand", "walk"} {
					rel := fmt.Sprintf("object/pet/pet%d_%s.img", model, action)
					raw, err := os.ReadFile(filepath.Join("testdata", test.fixture, filepath.FromSlash(rel)))
					if err != nil {
						t.Fatal(err)
					}
					if digest(raw) != hashes[rel] {
						t.Fatal("historical fixture differs from shipped asset allowlist")
					}
					writeFixture(t, root, rel, raw)
				}
			}
			index := test.index
			if test.mixed {
				var err error
				index, err = petassets.MergeIndex(index, previousIndex)
				if err != nil {
					t.Fatal(err)
				}
				index, err = petassets.MergeIndex(index, previousStableIndex)
				if err != nil {
					t.Fatal(err)
				}
			}
			other := append([]byte{}, test.index[:92]...)
			binary.LittleEndian.PutUint32(other[8:12], 1)
			for i := 12; i < 44; i++ {
				other[i] = 0xa5
			}
			index, err := petassets.MergeIndex(index, other)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, root, "res/qqt-hd/index.bin", index)
			if _, err := Install(root); err != nil {
				t.Fatal(err)
			}
			installed, _ := os.ReadFile(filepath.Join(root, "res/qqt-hd/index.bin"))
			want, _ := Resource("res/qqt-hd/index.bin")
			want, err = petassets.MergeIndex(want, other)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(installed, want) {
				t.Fatal("obsolete known planes not retired exactly")
			}
			if changed, err := Install(root); err != nil || changed != 0 {
				t.Fatalf("repeat upgrade %d %v", changed, err)
			}
			// Unknown mutations of otherwise known stable assets fail before any write.
			raw, _ := os.ReadFile(filepath.Join(root, "object/pet/pet129_stand.img"))
			raw[len(raw)-1] ^= 1
			writeFixture(t, root, "object/pet/pet129_stand.img", raw)
			if changed, err := Install(root); err == nil || changed != 0 {
				t.Fatal("unknown asset overwritten")
			}
			after, _ := os.ReadFile(filepath.Join(root, "object/pet/pet129_stand.img"))
			if !bytes.Equal(after, raw) {
				t.Fatal("failed preflight mutated client")
			}
		})
	}
}
