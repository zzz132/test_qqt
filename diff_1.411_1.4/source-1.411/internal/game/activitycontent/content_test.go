package activitycontent

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"strings"
	"sync/atomic"
	"testing"
)

func pixel() []byte {
	b := new(bytes.Buffer)
	b.WriteString("QQF\x1aDIMG")
	for _, v := range []uint32{65537, 24, 1, 1, 0, 0, 1, 1, 0, 0, 0, 8, 1, 1, 8} {
		_ = binary.Write(b, binary.LittleEndian, v)
	}
	b.Write([]byte{30, 100, 200, 255})
	return b.Bytes()
}
func pack(t *testing.T, items []Item, extra map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	c := Catalog{Schema: 1, Items: items}
	data, _ := json.Marshal(c)
	w, _ := z.Create("catalog.json")
	_, _ = w.Write(data)
	for _, x := range items {
		for _, p := range ResourcePaths(x) {
			w, _ := z.Create(p)
			_, _ = w.Write(pixel())
		}
	}
	for p, b := range extra {
		w, _ := z.Create(p)
		_, _ = w.Write(b)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
func fixtureItem(id uint32, category string) Item {
	return Item{ID: id, Category: category, Name: "活动测试", Description: "活动奖励"}
}
func upload(t *testing.T, s *Store, x Item) Release {
	t.Helper()
	r, e := s.Upload(pack(t, []Item{x}, nil), "GM", nil)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func publish(t *testing.T, s *Store, r Release) {
	t.Helper()
	if _, err := s.Publish(r.Manifest.Version); err != nil {
		t.Fatal(err)
	}
}
func TestContentValidationRejectsExecutablePathsAndImages(t *testing.T) {
	x := fixtureItem(33000, "platform")
	for _, name := range []string{"../escape.img", "object/itemCFG.pyc", "object/bg/bg1_stand.img", "config/activity-content/items.tsv", "object/bg/bg33000_stand.img"} {
		if _, err := ReadPackage(pack(t, []Item{x}, map[string][]byte{name: pixel()}), nil); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, x := range []Item{fixtureItem(32005, "platform"), fixtureItem(34000, "bg"), fixtureItem(33001, "pet"), {ID: 33001, Category: "bg", Name: "x", Description: "line\nexec"}} {
		if _, err := ReadPackage(pack(t, []Item{x}, nil), nil); err == nil {
			t.Errorf("accepted %+v", x)
		}
	}
	if err := itemImageValid("object/bg/bg33000_stand.img", []byte("not image")); err == nil {
		t.Fatal("bad image accepted")
	}
	for _, name := range []string{"object/bg/bg33000_stand.img", "res/uiRes/icon/bomb/bomb33999.img", RegistryPath} {
		if !AllowedPath(name) {
			t.Fatalf("valid path rejected %s", name)
		}
	}
}
func TestPublishedContentIsPersistentImmutableAndEquippable(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	first := upload(t, s, fixtureItem(33000, "bg"))
	if _, ok := s.KnownItem(33000); ok {
		t.Fatal("draft exposed")
	}
	publish(t, s, first)
	cat, _ := equipment.NewCatalog(nil)
	cat.SetExtension(s.Equipment)
	if x, ok := cat.Lookup(33000); !ok || x.Slot != equipment.SlotBackground || x.Index != 33000 {
		t.Fatalf("equipment %+v %v", x, ok)
	}
	snapshot := s.Current()
	snapshot.Catalog.Items[0].Name = "modified"
	if x, _ := s.KnownItem(33000); x.Name == "modified" {
		t.Fatal("mutable snapshot")
	}
	altered := fixtureItem(33000, "bomb")
	if _, err = s.Upload(pack(t, []Item{altered}, nil), "GM", nil); err == nil {
		t.Fatal("published ID overwritten")
	}
	second := upload(t, s, fixtureItem(33001, "platform"))
	if len(second.Catalog.Items) != 2 {
		t.Fatal("published item not retained")
	}
	publish(t, s, second)
	if !s.IsMaterial(33001) || s.IsMaterial(33000) {
		t.Fatal("material classification")
	}
	if _, err = s.Publish(first.Manifest.Version); err == nil {
		t.Fatal("release could remove permanent items")
	}
	restarted, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !restarted.IsMaterial(33001) {
		t.Fatal("restart lost current release")
	}
	history, err := s.History()
	if err != nil || len(history) != 2 {
		t.Fatalf("history %d %v", len(history), err)
	}
}
func TestUpdateChecksAllBytesBeforeInstallAndDefersWhileRunning(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	first := upload(t, s, fixtureItem(33000, "bg"))
	publish(t, s, first)
	var corrupt atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := s.Current()
		if r.URL.Path == "/current.json" {
			_ = json.NewEncoder(w).Encode(current.Manifest)
			return
		}
		v, name, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if !ok {
			w.WriteHeader(404)
			return
		}
		data, err := s.ReadFile(v, name)
		if err != nil {
			w.WriteHeader(404)
			return
		}
		if corrupt.Load() && strings.HasSuffix(name, ".img") {
			data = []byte("damaged")
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	running := false
	root := t.TempDir()
	u := Updater{Root: root, URL: server.URL, Running: func() bool { return running }}
	if v, err := u.Update(context.Background()); err != nil || v != first.Manifest.Version {
		t.Fatalf("update %s %v", v, err)
	}
	original, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(RegistryPath)))
	running = true
	if _, err := u.Update(context.Background()); err != nil {
		t.Fatal("same version blocked", err)
	}
	second := upload(t, s, fixtureItem(33001, "bomb"))
	publish(t, s, second)
	if _, err := u.Update(context.Background()); err == nil {
		t.Fatal("updated while running")
	}
	running = false
	corrupt.Store(true)
	if _, err := u.Update(context.Background()); err == nil {
		t.Fatal("corrupt update accepted")
	}
	after, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(RegistryPath)))
	if !bytes.Equal(original, after) {
		t.Fatal("failed download changed installed registry")
	}
	corrupt.Store(false)
	if _, err := u.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, _ = os.ReadFile(filepath.Join(root, filepath.FromSlash(RegistryPath)))
	if bytes.Equal(original, after) {
		t.Fatal("new registry not installed")
	}
	if _, err := os.Stat(filepath.Join(root, journalFile)); !os.IsNotExist(err) {
		t.Fatal("successful update left journal")
	}
}
func TestInterruptedInstallRollsBackBeforeNextDownload(t *testing.T) {
	root := t.TempDir()
	stage, err := os.MkdirTemp(root, ".activity-content-stage-")
	if err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(stage, "old", filepath.FromSlash(RegistryPath))
	target := filepath.Join(root, filepath.FromSlash(RegistryPath))
	_ = os.MkdirAll(filepath.Dir(old), 0700)
	_ = os.MkdirAll(filepath.Dir(target), 0700)
	_ = os.WriteFile(old, []byte("old table"), 0600)
	_ = os.WriteFile(target, []byte("partial table"), 0600)
	newName := "object/bg/bg33001_stand.img"
	newPath := filepath.Join(root, filepath.FromSlash(newName))
	_ = os.MkdirAll(filepath.Dir(newPath), 0700)
	_ = os.WriteFile(newPath, pixel(), 0600)
	j := updateJournal{Stage: filepath.Base(stage), Entries: []journalEntry{{Path: RegistryPath, HadOld: true}, {Path: newName}}}
	data, _ := json.Marshal(j)
	_ = os.WriteFile(filepath.Join(root, journalFile), data, 0600)
	u := Updater{Root: root, Running: func() bool { return true }}
	if err = u.Recover(); err == nil {
		t.Fatal("recovery ran while game active")
	}
	u.Running = nil
	if err = u.Recover(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "old table" {
		t.Fatal("old registry not restored")
	}
	if _, err = os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatal("uncommitted resource retained")
	}
}
func TestClientManifestCannotEscapeWhitelist(t *testing.T) {
	m := NewManifest(map[string][]byte{RegistryPath: {}, "object/itemCFG.pyc": []byte("code")}, []byte("{}"))
	if m.Validate() == nil {
		t.Fatal("code update accepted")
	}
	for _, url := range []string{"file:///tmp/data", "http://user:pass@example.com/a", "http://example.com/a?x=y", "http://example.com/a#x"} {
		if ValidateURL(url) == nil {
			t.Errorf("accepted %s", url)
		}
	}
}

func TestActivityContentRejectsBuiltInCollisionAndDerivedAliasUpload(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	if _, err := s.Upload(pack(t, []Item{fixtureItem(33000, "bg")}, nil), "GM", func(id uint16) bool { return id == 33000 }); err == nil {
		t.Fatal("built-in ID collision accepted")
	}
	if _, err := ReadPackage(pack(t, []Item{fixtureItem(33000, "platform")}, map[string][]byte{"object/item/item33000_stand.img": pixel()}), nil); err == nil {
		t.Fatal("externally supplied scene alias accepted")
	}
	release := upload(t, s, fixtureItem(33000, "platform"))
	publish(t, s, release)
	a, err := s.ReadFile(release.Manifest.Version, "object/item/item33000_stand.img")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.ReadFile(release.Manifest.Version, "object/platform/platform33000_stand.img")
	if !bytes.Equal(a, b) {
		t.Fatal("scene alias differs from platform resource")
	}
}
