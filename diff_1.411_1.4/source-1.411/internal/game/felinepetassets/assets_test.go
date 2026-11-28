package felinepetassets

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/petcardassets"
)

func TestPreviousLongIndexRetiredWithoutAcceptingTampering(t *testing.T) {
	clean, err := retireLongIndex(previousIndex)
	if err != nil || len(clean) != 12 || binary.LittleEndian.Uint32(clean[8:12]) != 0 {
		t.Fatalf("retire: %d %v", len(clean), err)
	}
	bad := bytes.Clone(previousIndex)
	bad[12+48] ^= 1
	if _, err = retireLongIndex(bad); err == nil {
		t.Fatal("modified previous record accepted")
	}
}

func TestSixFrameInstallAndRepeatPreserveOtherFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "config"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "config", "PetCfg.ini"), []byte("[Pet25001]\nLevel1=100\nLevel4=1\nLevel7=2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("unrelated"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(root); err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n != 0 {
		t.Fatalf("repeat=%d %v", n, err)
	}
	if err := petcardassets.Install(root, false); err != nil {
		t.Fatal(err)
	}
	if n, err := InstallStarfleece(root); err != nil || n != 0 {
		t.Fatalf("Starfleece-only install over approved final card portraits=%d %v", n, err)
	}
	for model := 131; model <= 140; model++ {
		stand, _ := os.ReadFile(filepath.Join(root, "object", "pet", fmt.Sprintf("pet%d_stand.img", model)))
		walk, _ := os.ReadFile(filepath.Join(root, "object", "pet", fmt.Sprintf("pet%d_walk.img", model)))
		if bytes.Equal(stand, walk) {
			t.Fatalf("model%d stand/walk identical", model)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, "keep.txt")); err != nil || string(b) != "unrelated" {
		t.Fatal("unrelated file changed")
	}
}

func TestFelinePayloadRetainsSixFrameAnimationsAndIcons(t *testing.T) {
	m, err := Validate()
	if err != nil {
		t.Fatal(err)
	}
	world, icons := 0, 0
	err = eachFile(m, func(path string, b []byte) error {
		if !strings.HasSuffix(path, ".img") {
			return nil
		}
		frames, dirs := binary.LittleEndian.Uint32(b[16:20]), binary.LittleEndian.Uint32(b[20:24])
		if strings.HasPrefix(path, "object/") {
			world++
			want := uint32(24)
			if frames != want || dirs != 4 {
				t.Errorf("%s frames=%d dirs=%d", path, frames, dirs)
			}
		} else {
			icons++
			if strings.HasSuffix(path, "petcard28086.img") {
				if frames != 1 || dirs != 1 || binary.LittleEndian.Uint32(b[32:36]) != 56 || binary.LittleEndian.Uint32(b[36:40]) != 56 {
					t.Errorf("invalid framed Starfleece card icon %s", path)
				}
				return nil
			}
			if frames != 1 || dirs != 1 || binary.LittleEndian.Uint32(b[32:36]) != 50 || binary.LittleEndian.Uint32(b[36:40]) != 50 {
				t.Errorf("invalid inventory icon %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if world != 20 || icons != 15 {
		t.Fatalf("world=%d icons=%d", world, icons)
	}
}

func TestFelineConfigPreservesExistingAndRejectsCollisions(t *testing.T) {
	m, err := manifest()
	if err != nil {
		t.Fatal(err)
	}
	base := ";existing\r\n[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n"
	text, err := config(base, m.Pets)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, base) {
		t.Fatal("changed existing species")
	}
	again, err := config(text, m.Pets)
	if err != nil || again != text {
		t.Fatal("config not idempotent", err)
	}
	previousName := strings.Replace(text, ";缀夜星\r\n[Pet25920]", ";星绒巫灵\r\n[Pet25920]", 1)
	upgraded, err := config(previousName, m.Pets)
	if previousName == text || err != nil || upgraded != text {
		t.Fatal("config did not update the previous species name in place", err)
	}
	for _, bad := range []string{base + "[Pet25001]\nLevel4=131\n", text + "[Pet25916]\nLevel1=100\nLevel4=131\nLevel7=132\n", strings.Replace(text, "Level7=138", "Level7=130", 1)} {
		if _, err := config(bad, m.Pets); err == nil {
			t.Fatal("accepted model collision")
		}
	}
}

func TestFelineInstallRejectsUnknownResourceBeforeWriting(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "config", "PetCfg.ini")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(";baseline\n[Pet25001]\nLevel1=100\nLevel4=1\nLevel7=2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	asset := filepath.Join(root, "object", "pet", "pet131_stand.img")
	if err := os.MkdirAll(filepath.Dir(asset), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(asset, []byte("unknown existing asset"), 0644); err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err == nil || n != 0 {
		t.Fatalf("collision install=%d,%v", n, err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "25916") {
		t.Fatal("partial config write")
	}
}

func TestPreviousSixIndexRetiredWithoutAcceptingTampering(t *testing.T) {
	clean, err := retireLongIndex(previousSixIndex)
	if err != nil || len(clean) != 12 {
		t.Fatalf("retire six: %d %v", len(clean), err)
	}
	bad := bytes.Clone(previousSixIndex)
	bad[60] ^= 1
	if _, err = retireLongIndex(bad); err == nil {
		t.Fatal("modified six-frame record accepted")
	}
}

func TestGhostGrowthHasDistinctArt(t *testing.T) {
	a, err := CardResource(28081)
	if err != nil || len(a) == 0 {
		t.Fatal(err)
	}
	m, err := manifest()
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"stand", "walk"} {
		if m.Files["object/pet/pet131_"+action+".img"] == m.Files["object/pet/pet132_"+action+".img"] {
			t.Fatal("ghost growth still uses adult placeholder")
		}
	}
}
