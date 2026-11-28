package clientmodulepolicy

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModulePolicyPureMediaClassification(t *testing.T) {
	const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	skip := []string{
		"a.img", "A.IMG", "a.png", "a.PNG", "a.jpg", "a.JPEG", "a.bmp", "a.dds",
		"a.gif", "a.tga", "a.pcx", "a.ico", "a.webp",
		"a.ogg", "a.OGG", "a.wav", "a.mp3", "a.wma", "a.mid", "a.midi", "a.flac", "a.aac", "a.m4a",
		"object/platform/platform33000_stand.img",
		"res/uiRes/icon/platform/platform33000.img",
		"res/qqt-hd/pixels/" + hex64 + ".bin",
		"res/qqt-hd/pixels/" + strings.Repeat("0", 64) + ".bin",
	}
	for _, name := range skip {
		if !isPureMedia(name) {
			t.Errorf("pure media was not recognized: %s", name)
		}
	}
	inspect := []string{
		"a", "a.dll", "A.DLL", "a.pyd", "a.exe", "a.py", "a.pyc", "a.pyo", "a.pkg", "a.idx",
		"a.dll.png", "a.exe.jpg", "a.png.exe", "a.pkg.img", "a.v1.png",
		"a.png ", "a.png.", "a..png", ".hidden.png",
		"res/qqt-hd/pixels/generic.bin",
		"res/qqt-hd/pixels/index.bin",
		"res/qqt-hd/pixels/" + hex64 + ".bin.exe",
		"res/qqt-hd/pixels/" + hex64 + ".bin.png",
		"res/qqt-hd/pixels/" + hex64 + ".exe",
		"res/qqt-hd/pixels/" + strings.Repeat("a", 63) + ".bin",
		"res/qqt-hd/pixels/" + strings.Repeat("a", 65) + ".bin",
		"res/qqt-hd/pixels/" + strings.ToUpper(hex64) + ".bin",
		"res/qqt-hd/pixels/nested/" + hex64 + ".bin",
		"res/qqt-hd/pixels/../" + hex64 + ".bin",
		"res/qqt-hd/" + hex64 + ".bin",
		"res/qqt-hd/pixels/" + hex64 + ".bin ",
	}
	for _, name := range inspect {
		if isPureMedia(name) {
			t.Errorf("code-like or ambiguous name was skipped as media: %s", name)
		}
	}
}

func TestModulePolicyLargeMediaTreeSkipsContentInspection(t *testing.T) {
	root, policy := fixturePolicy(t)
	const dirs, perDir = 200, 100
	exts := []string{".img", ".png", ".jpg", ".bmp", ".dds", ".ogg", ".wav", ".mp3"}
	var source string
	created := 0
	for d := 0; d < dirs; d++ {
		dir := filepath.Join(root, "res", fmt.Sprintf("pack-%03d", d))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < perDir; i++ {
			path := filepath.Join(dir, fmt.Sprintf("asset-%03d%s", i, exts[(d+i)%len(exts)]))
			if source == "" {
				if err := os.WriteFile(path, []byte("pure media fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				source = path
			} else if err := os.Link(source, path); err != nil {
				if err := os.WriteFile(path, []byte("pure media fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			created++
		}
	}
	var inspected, mediaInspected atomic.Int32
	var reports []Progress
	ctx := WithProgress(t.Context(), func(p Progress) { reports = append(reports, p) })
	started := time.Now()
	lease, err := policy.checkWithInspector(ctx, root, func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		inspected.Add(1)
		if isPureMedia(job.relative) {
			mediaInspected.Add(1)
		}
		return policy.inspectFile(ctx, job)
	})
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if got := inspected.Load(); got != 1 {
		t.Fatalf("pure media reached content inspection: %d jobs", got)
	}
	if mediaInspected.Load() != 0 {
		t.Fatalf("a media-named file was inspected: %d", mediaInspected.Load())
	}
	if lease.FilesChecked != 1 || lease.ModulesChecked != 1 || lease.BytesHashed != 256 {
		t.Fatalf("progress totals still include skipped media or directories: %+v", lease)
	}
	if len(reports) == 0 {
		t.Fatal("missing progress reports")
	}
	last := reports[len(reports)-1]
	if last.Discovering || last.Checked != 1 || last.Total != 1 {
		t.Fatalf("final progress does not describe inspected objects: %+v", last)
	}
	t.Logf("fixture_media=%d content_inspected=%d files_checked=%d modules=%d elapsed=%s", created, inspected.Load(), lease.FilesChecked, lease.ModulesChecked, elapsed)
}

// The shipped HD tree holds tens of thousands of content-addressed RGBA planes.
// They must not reach the inspector, while neighbouring unknown names still do.
// This is a real directory walk; the skipped count is the number of media files
// actually created, and the final progress must describe only inspected names.
func TestModulePolicyHdPixelBlobsSkipInspection(t *testing.T) {
	const recordedBlob = "aebba6bea6f4ebcdc7e491aab4cbf0c85a2afad2b1b7a39cb3e2142b636b5f95.bin"
	root, policy := fixturePolicy(t)
	pixels := filepath.Join(root, filepath.FromSlash(hdPixelsDir))
	if err := os.MkdirAll(pixels, 0700); err != nil {
		t.Fatal(err)
	}
	media := []string{recordedBlob}
	for i := 1; i < 8; i++ {
		media = append(media, hdPixelName(i))
	}
	for i, name := range media {
		payload := append([]byte("QTHDPIX1"), byte(i))
		if err := os.WriteFile(filepath.Join(pixels, name), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	nonMedia := map[string]string{
		"res/qqt-hd/index.bin": "merged index fixture",
		filepath.ToSlash(filepath.Join(hdPixelsDir, "index.bin")):                     "not content addressed",
		filepath.ToSlash(filepath.Join(hdPixelsDir, "generic.bin")):                   "generic bin fixture",
		filepath.ToSlash(filepath.Join(hdPixelsDir, hdPixelName(0)+".bin.png")):       "second extension fixture",
		filepath.ToSlash(filepath.Join(hdPixelsDir, strings.Repeat("a", 63)+".bin")):  "short hex fixture",
		filepath.ToSlash(filepath.Join(hdPixelsDir, strings.ToUpper(hdPixelName(0)))): "uppercase hex fixture",
		filepath.ToSlash(filepath.Join(hdPixelsDir, "nested", hdPixelName(0))):        "nested fixture",
	}
	for name, content := range nonMedia {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var inspectedMedia, inspected atomic.Int32
	var reports []Progress
	ctx := WithProgress(t.Context(), func(p Progress) { reports = append(reports, p) })
	lease, err := policy.checkWithInspector(ctx, root, func(ctx context.Context, job inspectionJob) (*os.File, int64, error) {
		inspected.Add(1)
		if isPureMedia(job.relative) {
			inspectedMedia.Add(1)
		}
		return policy.inspectFile(ctx, job)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if got := inspectedMedia.Load(); got != 0 {
		t.Fatalf("content-addressed HD media reached content inspection: %d jobs", got)
	}
	want := len(nonMedia) + 1 // non-media neighbours plus approved.dll
	if got := inspected.Load(); got != int32(want) {
		t.Fatalf("inspected jobs %d, want %d", got, want)
	}
	if lease.FilesChecked != want || lease.ModulesChecked != 1 || lease.BytesHashed != 256 {
		t.Fatalf("media was counted or modules changed: %+v", lease)
	}
	if len(reports) == 0 {
		t.Fatal("missing progress reports")
	}
	last := reports[len(reports)-1]
	if last.Discovering || last.Checked != want || last.Total != want {
		t.Fatalf("final progress does not describe inspected names: %+v", last)
	}
	t.Logf("fixture_media=%d skipped=%d inspected_entries=%d files_checked=%d modules=%d", len(media), len(media), inspected.Load(), lease.FilesChecked, lease.ModulesChecked)
}

func TestModulePolicyRejectsUnknownModuleInsideMediaTree(t *testing.T) {
	root, policy := fixturePolicy(t)
	dir := filepath.Join(root, "res", "uiRes", "icons")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 32; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("panel-%02d.img", i)), []byte("pure media fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "foreign.dll"), harmlessImage(), 0600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, policy, root, "unapproved_module")
}

func TestModulePolicyCatalogModuleWithMediaNameIsStillVerified(t *testing.T) {
	root, policy := fixturePolicy(t)
	e := policy.entries["approved.dll"]
	delete(policy.entries, "approved.dll")
	e.Path = "media/approved.img"
	policy.entries[strings.ToLower(e.Path)] = e
	if err := os.MkdirAll(filepath.Join(root, "media"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "approved.dll"), filepath.Join(root, filepath.FromSlash(e.Path))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "media", "unrelated.png"), []byte("pure media fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	lease, err := policy.check(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if lease.FilesChecked != 1 || lease.ModulesChecked != 1 || lease.BytesHashed != e.Size {
		lease.Close()
		t.Fatalf("catalog module with media extension was not verified: %+v", lease)
	}
	lease.Close()
	changed := harmlessImage()
	changed[240] = 1
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(e.Path)), changed, 0600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, policy, root, "module_changed")
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(e.Path))); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, policy, root, "module_missing")
}
