package clientmodulepolicy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The finite count bound still protects ordinary non-media names. HD pixel
// planes are media now, so this fixture deliberately uses plain .bin names
// under res/inspection-bulk: each name reaches the PE/unknown gate and counts
// toward FilesChecked. It is a real directory enumeration, not a bypass test.
const inspectedHdFixtureFiles = 47000

const inspectionFixtureDir = "res/inspection-bulk"

func inspectionFixtureName(i int) string { return fmt.Sprintf("bulk-%06d.bin", i) }

const hdPixelsDir = "res/qqt-hd/pixels"

// A content-address-shaped name: 64 lowercase hex digits plus ".bin".
func hdPixelName(i int) string { return fmt.Sprintf("%064x.bin", i) }

// NTFS refuses more than 1023 links per file. Each group of names therefore
// gets one new ordinary payload file and at most 511 hard links to it, so a
// large-name tree stays well below that limit and every name is still a
// counted directory entry; no fixture file exists outside the inspected total.
const fixtureNamesPerPayload = 512

// guardCapacityFixtureRoot refuses to build hard links anywhere but a fresh
// directory under the OS temp directory, so no installed game directory or
// another worktree can be reached even if a fixture path is mistyped.
func guardCapacityFixtureRoot(t *testing.T, root string) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.ToLower(temp) + string(filepath.Separator)
	if !strings.HasPrefix(strings.ToLower(resolved)+string(filepath.Separator), prefix) {
		t.Fatalf("capacity fixture must live under %s, got %s", temp, resolved)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if rel, relErr := filepath.Rel(wd, resolved); relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("capacity fixture must not live in the working tree: %s", resolved)
	}
	for _, marker := range []string{"Client.exe", filepath.FromSlash("res/qqt-hd/index.bin")} {
		if _, err := os.Stat(filepath.Join(resolved, marker)); err == nil {
			t.Fatalf("capacity fixture root already holds installed client files: %s", resolved)
		}
	}
}

// growHdPixels adds legitimate content-addressed media names under
// res/qqt-hd/pixels as real directory entries. Per group one payload is really
// written and the following names are hard links to it.
func growHdPixels(t *testing.T, root string, from, to int) {
	t.Helper()
	if from < 0 || to <= from {
		t.Fatalf("invalid HD pixel range [%d,%d)", from, to)
	}
	dir := filepath.Join(root, filepath.FromSlash(hdPixelsDir))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("QTHDPIX1 content-addressed 4x plane fixture, not a PE image")
	source := ""
	for i := from; i < to; i++ {
		path := filepath.Join(dir, hdPixelName(i))
		if source == "" || i%fixtureNamesPerPayload == 0 {
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			source = path
			continue
		}
		if err := os.Link(source, path); err != nil {
			t.Fatal(err)
		}
	}
}

// growInspectionFiles adds [from, to) plain non-media .bin names under
// res/inspection-bulk. They are outside the renderer's content-addressed
// directory, so the walker must really open, gate and count each one.
func growInspectionFiles(t *testing.T, root string, from, to int) {
	t.Helper()
	if from < 0 || to <= from {
		t.Fatalf("invalid inspection range [%d,%d)", from, to)
	}
	dir := filepath.Join(root, filepath.FromSlash(inspectionFixtureDir))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	payload := []byte("ordinary unknown .bin fixture, not a PE image")
	source := ""
	for i := from; i < to; i++ {
		path := filepath.Join(dir, inspectionFixtureName(i))
		if source == "" || i%fixtureNamesPerPayload == 0 {
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			source = path
			continue
		}
		if err := os.Link(source, path); err != nil {
			t.Fatal(err)
		}
	}
}

// The complete non-media tree above the old cap must pass, the finite bound must
// accept exactly maxInspectedFiles names and still refuse the next one. All
// three subtests share one growing tree, so every name is created once.
func TestModulePolicyInspectionCapacity(t *testing.T) {
	root, policy := fixturePolicy(t)
	guardCapacityFixtureRoot(t, root)
	accept := func(t *testing.T, want int) *Lease {
		t.Helper()
		var reports []Progress
		ctx := WithProgress(context.Background(), func(p Progress) { reports = append(reports, p) })
		started := time.Now()
		lease, err := policy.check(ctx, root)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("%d inspected names were rejected: %v", want, err)
		}
		if lease.FilesChecked != want {
			lease.Close()
			t.Fatalf("files checked %d, want %d", lease.FilesChecked, want)
		}
		if len(reports) == 0 {
			lease.Close()
			t.Fatal("missing progress reports")
		}
		last := reports[len(reports)-1]
		if last.Discovering || last.Checked != want || last.Total != last.Checked {
			lease.Close()
			t.Fatalf("progress does not account for every inspected name: %+v", last)
		}
		t.Logf("files_checked=%d modules=%d bytes_hashed=%d elapsed=%s",
			lease.FilesChecked, lease.ModulesChecked, lease.BytesHashed, elapsed)
		return lease
	}

	t.Run("complete_tree_above_former_cap", func(t *testing.T) {
		growInspectionFiles(t, root, 0, inspectedHdFixtureFiles)
		lease := accept(t, inspectedHdFixtureFiles+1) // fixture names plus approved.dll
		defer lease.Close()
		if lease.FilesChecked <= 32768 {
			t.Fatalf("fixture no longer exceeds the former 32768 cap: %d", lease.FilesChecked)
		}
		if lease.ModulesChecked != 1 || lease.BytesHashed != 256 {
			t.Fatalf("fixture .bin names were treated as modules: %+v", lease)
		}
		t.Logf("fixture_names=%d former_cap=32768 limit=%d", inspectedHdFixtureFiles, maxInspectedFiles)
	})

	t.Run("exact_limit_accepted", func(t *testing.T) {
		growInspectionFiles(t, root, inspectedHdFixtureFiles, maxInspectedFiles-1)
		accept(t, maxInspectedFiles).Close()
	})

	t.Run("over_limit_rejected", func(t *testing.T) {
		growInspectionFiles(t, root, maxInspectedFiles-1, maxInspectedFiles)
		wantFailure(t, policy, root, "file_count_limit")
	})
}

// The media rule must not weaken the PE/unknown-file gate inside the shipped HD
// directory: a generic .bin is not media, and native extensions are rejected.
// The legitimate content-addressed shape is covered by
// TestModulePolicyHdPixelBlobsSkipInspection; the renderer, not this name
// policy, validates its QTHDPIX1 payload and SHA256.
func TestModulePolicyHdDirectoryStillRejectsCode(t *testing.T) {
	for name, file := range map[string]string{
		"generic_bin_pe":        "bulk.bin",
		"pixel_blob_second_exe": hdPixelName(0) + ".bin.exe",
		"foreign_dll":           "overlay.dll",
		"foreign_pyd":           "overlay.pyd",
	} {
		t.Run(name, func(t *testing.T) {
			root, policy := fixturePolicy(t)
			growHdPixels(t, root, 0, 8) // harmless valid media context
			dir := filepath.Join(root, filepath.FromSlash(hdPixelsDir))
			if err := os.WriteFile(filepath.Join(dir, file), harmlessImage(), 0600); err != nil {
				t.Fatal(err)
			}
			wantFailure(t, policy, root, "unapproved_module")
		})
	}
}
