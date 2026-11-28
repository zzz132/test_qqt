package authoreditemassets

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authoreditempacks "qqtang/build-assets/resource-cache/item-zips"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemresources"
	"qqtang/internal/game/petassets"
	"qqtang/internal/game/staffbadges"
)

func TestAuthoredFramesKeysAndEquipment(t *testing.T) {
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	idx := files["res/qqt-hd/index.bin"]
	keys := map[string]bool{}
	for p := 12; p < len(idx); p += 80 {
		keys[hex.EncodeToString(idx[p:p+32])] = true
	}
	var packs []Pack
	if err := json.Unmarshal(manifestJSON, &packs); err != nil {
		t.Fatal(err)
	}
	nativeModels := map[string]bool{}
	for _, pack := range packs {
		if !pack.NativeModels {
			continue
		}
		for name := range pack.Files {
			if strings.HasPrefix(name, "object/") && filepath.Ext(name) == ".img" {
				nativeModels[name] = true
			}
		}
	}
	for _, item := range authoreditems.List() {
		entry := itemcatalog.Entry{ID: item.ID, Index: item.ResourceID, RegistryCategory: item.Category, Name: item.Name}
		if equipment.IsEquippable(entry) != (item.Category != "platform") {
			t.Fatalf("wrong equipment classification: %+v", item)
		}
	}
	// Verify keys against the actual native pixel bytes, not just the manifest.
	for name, raw := range files {
		if filepath.Ext(name) != ".img" {
			continue
		}
		if nativeModels[name] && strings.HasPrefix(name, "object/flame/") {
			if err := itemcatalog.ValidateDIMG(raw, true); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			continue
		}
		count := int(binary.LittleEndian.Uint32(raw[16:20]))
		p := 40
		for i := 0; i < count; i++ {
			mode, w, h := binary.LittleEndian.Uint32(raw[p+12:]), binary.LittleEndian.Uint32(raw[p+16:]), binary.LittleEndian.Uint32(raw[p+20:])
			if mode != 8 {
				t.Fatal("expected alpha-preserving BGRA")
			}
			header := append([]byte("QQTHDS01"), make([]byte, 12)...)
			binary.LittleEndian.PutUint32(header[8:], mode)
			binary.LittleEndian.PutUint32(header[12:], w)
			binary.LittleEndian.PutUint32(header[16:], h)
			hash := sha256.Sum256(append(header, raw[p+28:p+28+int(w*h*4)]...))
			if !nativeModels[name] && !keys[hex.EncodeToString(hash[:])] {
				t.Fatalf("native frame lacks HD key: %s frame %d", name, i)
			}
			frame := append([]byte{}, raw[:40]...)
			binary.LittleEndian.PutUint32(frame[16:20], 1)
			binary.LittleEndian.PutUint32(frame[20:24], 1)
			frame = append(frame, raw[p:p+28+int(w*h*4)]...)
			if _, err := itemcatalog.DecodeDIMGFrame(frame); err != nil {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			p += 28 + int(w*h*4)
		}
	}
}

func TestAuthoredInstallPreservesHDRepeatAndRejectsCollision(t *testing.T) {
	root := t.TempDir()
	if _, err := staffbadges.Install(root); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(root, "res/qqt-hd/index.bin")
	before, _ := os.ReadFile(indexPath)
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	want, err := petassets.MergeIndex(before, files["res/qqt-hd/index.bin"])
	if err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n != len(files) {
		t.Fatalf("install: %d %v", n, err)
	}
	if n, err := Install(root); err != nil || n != 0 {
		t.Fatalf("repeat: %d %v", n, err)
	}
	got, _ := os.ReadFile(indexPath)
	if !bytes.Equal(got, want) {
		t.Fatal("existing HD index changed")
	}
	// Simulate base UI staging replacing the index, as the release builder does.
	if err := os.WriteFile(indexPath, before, 0644); err != nil {
		t.Fatal(err)
	}
	if n, err := Install(root); err != nil || n != 1 {
		t.Fatalf("HD restage: %d %v", n, err)
	}
	got, _ = os.ReadFile(indexPath)
	if !bytes.Equal(got, want) {
		t.Fatal("HD restage lost records")
	}
	conflictRoot := t.TempDir()
	dest := filepath.Join(conflictRoot, "object/bomb/bomb1003_stand.img")
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("foreign art"), 0644); err != nil {
		t.Fatal(err)
	}
	if n, err := Install(conflictRoot); err == nil || n != 0 {
		t.Fatalf("collision: %d %v", n, err)
	}
	got, _ = os.ReadFile(dest)
	if string(got) != "foreign art" {
		t.Fatal("overwrote foreign art")
	}
	count := 0
	filepath.WalkDir(conflictRoot, func(_ string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			count++
		}
		return e
	})
	if count != 1 {
		t.Fatal("collision caused a partial installation")
	}
}

func TestAuthoredArchivesWorkWithStandardRestorer(t *testing.T) {
	var packs []Pack
	if err := json.Unmarshal(manifestJSON, &packs); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, pack := range packs {
		raw, err := authoreditempacks.Files.ReadFile(pack.Archive)
		if err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "pack.zip")
		if err = os.WriteFile(archive, raw, 0644); err != nil {
			t.Fatal(err)
		}
		info, err := itemresources.InspectZip(archive)
		if err != nil || len(info.Files) != len(pack.Files)-1 {
			t.Fatalf("manifest: %+v %v", info, err)
		}
		for pass := 0; pass < 2; pass++ {
			result, err := itemresources.InstallZip(archive, root)
			if err != nil || len(result.Conflicts) != 0 {
				t.Fatalf("standard restorer: %+v %v", result, err)
			}
			if pass == 1 && len(result.Installed) != 0 {
				t.Fatal("standard restorer is not idempotent")
			}
		}
		for name, want := range pack.Files {
			if name == "HDIndex.bin" {
				continue
			}
			got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
			if err != nil || digest(got) != want {
				t.Fatalf("restored %s: %v", name, err)
			}
		}
	}
	// Restore does not overwrite the combined HD index with one pack fragment.
	if _, err := os.Stat(filepath.Join(root, "res/qqt-hd/index.bin")); !os.IsNotExist(err) {
		t.Fatalf("unexpected HD index from ordinary restoration: %v", err)
	}
}
