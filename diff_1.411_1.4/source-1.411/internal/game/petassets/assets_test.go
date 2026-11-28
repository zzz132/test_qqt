package petassets

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAllGrowthAnimationsKeepAnchorsAndCarryFourDirections(t *testing.T) {
	if _, err := Validate(); err != nil {
		t.Fatal(err)
	}
	for model, cap := range map[uint32][2]uint32{126: {24, 28}, 127: {48, 45}, 128: {96, 90}} {
		for _, action := range []string{"stand", "walk"} {
			raw, err := Resource("object/pet/pet" + map[uint32]string{126: "126", 127: "127", 128: "128"}[model] + "_" + action + ".img")
			if err != nil {
				t.Fatal(err)
			}
			if binary.LittleEndian.Uint32(raw[16:20]) != 24 || binary.LittleEndian.Uint32(raw[20:24]) != 4 {
				t.Fatal("growth animation must have six frames in each of four directions")
			}
			cursor := 40
			for frame := 0; frame < 24; frame++ {
				x, y := int32(binary.LittleEndian.Uint32(raw[cursor+4:cursor+8])), int32(binary.LittleEndian.Uint32(raw[cursor+8:cursor+12]))
				mode, w, h := binary.LittleEndian.Uint32(raw[cursor+12:cursor+16]), binary.LittleEndian.Uint32(raw[cursor+16:cursor+20]), binary.LittleEndian.Uint32(raw[cursor+20:cursor+24])
				if mode != 8 || w > cap[0] || h > cap[1] || y+int32(h) != 75 || x+int32(w/2) != 50 {
					t.Fatalf("model %d %s frame %d drift/oversize: (%d,%d) %dx%d", model, action, frame, x, y, w, h)
				}
				pixels := raw[cursor+28 : cursor+28+int(w*h*4)]
				visible := 0
				for offset := 3; offset < len(pixels); offset += 4 {
					if pixels[offset] > 128 {
						visible++
					}
				}
				if visible < 50 {
					t.Fatal("empty growth sprite")
				}
				cursor += 28 + int(w*h*4)
			}
			if cursor != len(raw) {
				t.Fatal("trailing animation bytes")
			}
		}
	}
}

func TestGrowthFramesRetainApprovedProportionsAtEightyPercent(t *testing.T) {
	for _, action := range []string{"stand", "walk"} {
		growth, err := os.ReadFile(filepath.Join("testdata", "previous-approved-growth-adult", "object", "pet", "pet127_"+action+".img"))
		if err != nil {
			t.Fatal(err)
		}
		adult, err := Resource("object/pet/pet127_" + action + ".img")
		if err != nil {
			t.Fatal(err)
		}
		g, a := 40, 40
		for frame := 0; frame < 24; frame++ {
			gw, gh := binary.LittleEndian.Uint32(growth[g+16:g+20]), binary.LittleEndian.Uint32(growth[g+20:g+24])
			aw, ah := binary.LittleEndian.Uint32(adult[a+16:a+20]), binary.LittleEndian.Uint32(adult[a+20:a+24])
			if aw != (gw*2*80+50)/100 || ah != (gh*2*80+50)/100 {
				t.Fatalf("%s frame %d: growth %dx%d is not eighty percent of the previous doubled growth %dx%d", action, frame, aw, ah, gw, gh)
			}
			g += 28 + int(gw*gh*4)
			a += 28 + int(aw*ah*4)
		}
	}
}

func TestInstallPreservesExistingUIIndexAndIsIdempotent(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(config), 0755); err != nil {
		t.Fatal(err)
	}
	priorConfig := []byte("[PetExperience]\r\nExpTable=0,180,580\r\n")
	if err := os.WriteFile(config, priorConfig, 0644); err != nil {
		t.Fatal(err)
	}
	owned, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		t.Fatal(err)
	}
	uiIndex := append([]byte{}, owned[:12+80]...)
	binary.LittleEndian.PutUint32(uiIndex[8:12], 1)
	for i := 12; i < 44; i++ {
		uiIndex[i] = 0xa5
	}
	indexPath := filepath.Join(root, "res", "qqt-hd", "index.bin")
	if err := os.MkdirAll(filepath.Dir(indexPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPath, uiIndex, 0644); err != nil {
		t.Fatal(err)
	}
	manifest, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := Install(root); err != nil || changed != len(manifest.Files)+1 {
		t.Fatalf("first install %d, %v", changed, err)
	}
	installed, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(installed[8:12]) != binary.LittleEndian.Uint32(owned[8:12])+1 || !bytes.Contains(installed, uiIndex[12:]) {
		t.Fatal("existing UI index was discarded")
	}
	actual, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(actual, priorConfig) || !bytes.Contains(actual, []byte("Level1=100\r\nLevel4=127\r\nLevel7=128")) {
		t.Fatal("original config/growth mapping was not retained")
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat install %d, %v", changed, err)
	}
	for i := 44; i < 48; i++ {
		uiIndex[i] = 0
	}
	if _, err := MergeIndex(installed, uiIndex); err == nil {
		t.Fatal("conflicting HD source was accepted")
	}
}

func TestApprovedGrowthUpgradePreservesPreviousArtworkAndIsIdempotent(t *testing.T) {
	for _, fixture := range []string{"previous-growth-adult", "previous-approved-growth-adult"} {
		t.Run(fixture, func(t *testing.T) { testApprovedGrowthUpgrade(t, fixture) })
	}
}

func testApprovedGrowthUpgrade(t *testing.T, fixture string) {
	t.Helper()
	root := t.TempDir()
	config := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(config), 0755); err != nil {
		t.Fatal(err)
	}
	priorConfig := []byte("[Pet25029]\r\nLevel1=100\r\nLevel4=48\r\nLevel7=49\r\n\r\n[Pet25914]\r\nLevel1=100\r\nLevel4=127\r\nLevel7=128\r\n")
	if err := os.WriteFile(config, priorConfig, 0644); err != nil {
		t.Fatal(err)
	}
	oldFiles := []string{
		"object/pet/pet127_stand.img", "object/pet/pet127_walk.img",
		"object/pet/pet128_stand.img", "object/pet/pet128_walk.img",
		"res/uiRes/icon/pet/pet127.img", "res/uiRes/icon/pet/pet128.img",
		"res/uiRes/icon/petcard/petcard28079.img",
	}
	for _, relative := range oldFiles {
		prior, err := os.ReadFile(filepath.Join("testdata", fixture, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, prior, 0644); err != nil {
			t.Fatal(err)
		}
	}
	indexPath := filepath.Join(root, "res", "qqt-hd", "index.bin")
	priorIndex, indexErr := os.ReadFile(filepath.Join("testdata", fixture, "res", "qqt-hd", "index.bin"))
	if indexErr == nil {
		if err := os.MkdirAll(filepath.Dir(indexPath), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(indexPath, priorIndex, 0644); err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(indexErr) {
		t.Fatal(indexErr)
	}
	if _, err := Install(root); err != nil {
		t.Fatal(err)
	}
	for _, relative := range oldFiles {
		prior, _ := os.ReadFile(filepath.Join("testdata", fixture, filepath.FromSlash(relative)))
		current, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		want, _ := Resource(relative)
		if err != nil || !bytes.Equal(current, want) {
			t.Fatalf("new artwork not installed: %s, %v", relative, err)
		}
		if !bytes.Equal(prior, want) {
			backup, err := os.ReadFile(filepath.Join(root, "res", "qqt-pet-backups", digest(prior)+".img"))
			if err != nil || !bytes.Equal(backup, prior) {
				t.Fatalf("prior artwork not preserved: %s, %v", relative, err)
			}
		}
	}
	if indexErr == nil {
		current, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		for offset := 12; offset < len(priorIndex); offset += 80 {
			if !bytes.Contains(previousLargeIndex[12:], priorIndex[offset:offset+80]) && !bytes.Contains(current[12:], priorIndex[offset:offset+80]) {
				t.Fatal("upgrade discarded an existing HD upload")
			}
		}
	}
	if current, _ := os.ReadFile(config); !bytes.Equal(current, priorConfig) {
		t.Fatal("upgrade changed starter or another pet mapping")
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat artwork upgrade %d, %v", changed, err)
	}
}

func TestModelCollisionFailsBeforeInstallingAnyFiles(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	config := []byte("[Pet25914]\r\nLevel1=1\r\nLevel4=2\r\nLevel7=3\r\n")
	if err := os.WriteFile(path, config, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(root); err == nil {
		t.Fatal("occupied pet type was overwritten")
	}
	actual, _ := os.ReadFile(path)
	if !bytes.Equal(actual, config) {
		t.Fatal("collision changed the original config")
	}
	if _, err := os.Stat(filepath.Join(root, "object")); !os.IsNotExist(err) {
		t.Fatal("partial assets were installed after collision")
	}
}

func TestSharedStarterMappingUpgradePreservesOriginalArtworkAndOtherPets(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		t.Fatal(err)
	}
	originalPet := "[Pet25029]\r\nLevel1 = 100\r\nLevel4 = 48\r\nLevel7 = 49\r\n\r\n"
	original := []byte(originalPet + "[Pet25914]\r\nLevel1 = 126\r\nLevel4 = 127\r\nLevel7 = 128\r\n\r\n[public]\r\nversion=1\r\n")
	if err := os.WriteFile(configPath, original, 0644); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"stand", "walk"} {
		path := filepath.Join(root, "object", "pet", "pet100_"+action+".img")
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("original shared starter "+action), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Install(root); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(configPath)
	want := bytes.Replace(original, []byte("Level1 = 126"), []byte("Level1 = 100"), 1)
	if err != nil || !bytes.Equal(current, want) {
		t.Fatalf("starter migration changed unrelated configuration: %q, %v", current, err)
	}
	for _, action := range []string{"stand", "walk"} {
		current, err := os.ReadFile(filepath.Join(root, "object", "pet", "pet100_"+action+".img"))
		if err != nil || string(current) != "original shared starter "+action {
			t.Fatalf("original shared starter image changed: %s, %v", action, err)
		}
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat shared-starter migration %d, %v", changed, err)
	}
}

func TestBallStageUpgradePreservesPreviousOwnedImages(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(config), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("[PetExperience]\r\nExpTable=0,180,580\r\n"), 0644); err != nil {
		t.Fatal(err)
	}
	oldFiles := map[string]string{
		"object/pet/pet126_stand.img":   "pet126_stand.img",
		"object/pet/pet126_walk.img":    "pet126_walk.img",
		"res/uiRes/icon/pet/pet126.img": "pet126.img",
	}
	for relative, filename := range oldFiles {
		data, err := os.ReadFile(filepath.Join("testdata", "previous-young", filename))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Install(root); err != nil {
		t.Fatal(err)
	}
	for relative, filename := range oldFiles {
		old, _ := os.ReadFile(filepath.Join("testdata", "previous-young", filename))
		backup, err := os.ReadFile(filepath.Join(root, "res", "qqt-pet-backups", digest(old)+".img"))
		if err != nil || !bytes.Equal(backup, old) {
			t.Fatalf("previous image was not preserved: %s, %v", relative, err)
		}
		current, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		want, _ := Resource(relative)
		if err != nil || !bytes.Equal(current, want) || bytes.Equal(current, old) {
			t.Fatalf("ball revision was not installed: %s, %v", relative, err)
		}
	}
	if changed, err := Install(root); err != nil || changed != 0 {
		t.Fatalf("repeat ball upgrade %d, %v", changed, err)
	}
}

func TestVisibleFireDragonFramesAreEightyPercentAndIconsUnchanged(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "previous-large-frame-sizes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var frames []struct {
		Model  int       `json:"model"`
		Action string    `json:"action"`
		Frame  int       `json:"frame"`
		Size   [2]uint32 `json:"logical_size"`
	}
	if err := json.Unmarshal(raw, &frames); err != nil {
		t.Fatal(err)
	}
	expected := map[string][][2]uint32{}
	for _, f := range frames {
		k := fmt.Sprintf("%d_%s", f.Model, f.Action)
		expected[k] = append(expected[k], f.Size)
	}
	count := 0
	for key, sizes := range expected {
		data, err := Resource("object/pet/pet" + key + ".img")
		if err != nil {
			t.Fatal(err)
		}
		p := 40
		for _, old := range sizes {
			w, h := binary.LittleEndian.Uint32(data[p+16:p+20]), binary.LittleEndian.Uint32(data[p+20:p+24])
			want := old
			if !strings.HasPrefix(key, "126_") {
				want = [2]uint32{(old[0]*80 + 50) / 100, (old[1]*80 + 50) / 100}
				count++
			}
			if w != want[0] || h != want[1] {
				t.Fatalf("%s: %dx%d expected %v", key, w, h, want)
			}
			p += 28 + int(w*h*4)
		}
	}
	if count != 96 {
		t.Fatal("missing visible frames")
	}
	var digests map[string]string
	if err := json.Unmarshal(previousLargeDigestsJSON, &digests); err != nil {
		t.Fatal(err)
	}
	for path, old := range digests {
		if strings.HasPrefix(path, "res/") || strings.Contains(path, "pet126_") {
			data, err := Resource(path)
			if err != nil || digest(data) != old {
				t.Fatalf("unrequested icon/first-stage change %s", path)
			}
		}
	}
}

func TestRetirePriorLargeDragonIndexPreservesUnrelatedPlanes(t *testing.T) {
	other := append([]byte{}, previousLargeIndex[:92]...)
	binary.LittleEndian.PutUint32(other[8:12], 1)
	for i := 12; i < 44; i++ {
		other[i] = 0xa5
	}
	combined, err := MergeIndex(previousLargeIndex, other)
	if err != nil {
		t.Fatal(err)
	}
	remaining, err := withoutPreviousLargeIndex(combined)
	if err != nil || !bytes.Equal(remaining, other) {
		t.Fatal("wrong planes retired", err)
	}
	damaged := append([]byte{}, previousLargeIndex...)
	damaged[60] ^= 1
	if _, err := withoutPreviousLargeIndex(damaged); err == nil {
		t.Fatal("altered prior plane accepted")
	}
}
