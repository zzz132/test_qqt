package activitycontent

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"strings"
	"testing"
)

func fourDirectionPixel() []byte {
	b := append([]byte(nil), pixel()[:40]...)
	binary.LittleEndian.PutUint32(b[16:], 4)
	binary.LittleEndian.PutUint32(b[20:], 4)
	for i := 0; i < 4; i++ {
		b = append(b, pixel()[40:]...)
	}
	return b
}
func extendedPack(t *testing.T, c Catalog) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	b, _ := json.Marshal(c)
	w, _ := z.Create("catalog.json")
	w.Write(b)
	for _, x := range c.Items {
		for _, p := range ResourcePaths(x) {
			w, _ = z.Create(p)
			b := pixel()
			if strings.HasPrefix(p, "object/pet/") || movingCategory(x.Category) && strings.HasPrefix(p, "object/") {
				b = fourDirectionPixel()
			}
			w.Write(b)
		}
	}
	if e := z.Close(); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func testPet() Item {
	return Item{ID: 33050, Category: "petcard", Name: "动态测试宠物", Description: "配置宠物", Pet: &PetSpec{Skills: []uint16{1, 3, 8}, SellPrice: 800, IdleMS: 125, WalkMS: 100}}
}
func TestExtendedContentAllEquipmentCategoriesAndPet(t *testing.T) {
	c := Catalog{Schema: 1}
	for n, category := range Categories {
		x := fixtureItem(33000+uint32(n), category)
		if category == "petcard" {
			x = testPet()
		}
		if movingCategory(category) {
			x.Actions = []string{"walk"}
		}
		if category == "cloth" {
			x.Actions = []string{"walk", "slow", "wait", "cry", "die", "faint", "lose", "sit", "trigger", "win"}
		}
		c.Items = append(c.Items, x)
	}
	s, _ := NewStore(t.TempDir())
	r, e := s.Upload(extendedPack(t, c), "test", nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := s.PetCard(33050); ok {
		t.Fatal("draft pet became usable")
	}
	publish(t, s, r)
	ec, _ := equipment.NewCatalog(nil)
	ec.SetExtension(s.Equipment)
	for _, x := range c.Items {
		if x.Category == "platform" || x.Category == "petcard" {
			continue
		}
		v, ok := ec.Lookup(uint16(x.ID))
		if !ok || v.Category != x.Category || v.Index != x.ID {
			t.Fatalf("equipment %s: %+v", x.Category, v)
		}
	}
	card, ok := s.PetCard(33050)
	if !ok || card.PetTypeID != 33050 || len(card.InnateSkills) != 3 || !strings.Contains(card.Description, "积分之光5%") {
		t.Fatal(card)
	}
	if _, ok := s.Equipment(33050); ok {
		t.Fatal("pet card is not an equipment slot")
	}
	if s.IsMaterial(33050) {
		t.Fatal("pet is not a drop material")
	}
	for _, name := range []string{DefinitionsPath, PetRegistryPath, RegistryPath} {
		b, e := s.ReadFile(r.Manifest.Version, name)
		if e != nil || len(b) == 0 {
			t.Fatalf("generated %s: %v", name, e)
		}
	}
}
func TestExtendedContentUpdateHistoryRepairAndNativePetConfig(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	first, e := s.Upload(extendedPack(t, Catalog{Schema: 1, Items: []Item{testPet()}}), "test", nil)
	if e != nil {
		t.Fatal(e)
	}
	publish(t, s, first)
	var downloads int
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := s.Current()
		if r.URL.Path == "/current.json" {
			json.NewEncoder(w).Encode(rel.Manifest)
			return
		}
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
		if len(parts) != 2 {
			w.WriteHeader(404)
			return
		}
		b, e := s.ReadFile(parts[0], parts[1])
		if e != nil {
			w.WriteHeader(404)
			return
		}
		downloads++
		w.Write(b)
	}))
	defer h.Close()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "config"), 0700)
	original := []byte("[public]\r\nversion=1\r\n[Pet25001]\r\nLevel1=100\r\nLevel4=101\r\nLevel7=102\r\n")
	os.WriteFile(filepath.Join(root, "config/PetCfg.ini"), original, 0600)
	u := Updater{Root: root, URL: h.URL}
	if v, e := u.Update(t.Context()); e != nil || v != first.Manifest.Version {
		t.Fatal(v, e)
	}
	if downloads == 0 {
		t.Fatal("no download")
	}
	native, _ := os.ReadFile(filepath.Join(root, "config/PetCfg.ini"))
	if !bytes.Contains(native, []byte("[Pet33050]")) || !bytes.Contains(native, []byte("Level1 = 40150")) || !bytes.HasPrefix(native, original) {
		t.Fatal("native pet mapping or original config lost")
	}
	downloads = 0
	if _, e = u.Update(t.Context()); e != nil || downloads != 0 {
		t.Fatalf("repeated download %d %v", downloads, e)
	}
	second := upload(t, s, fixtureItem(33060, "bg"))
	publish(t, s, second)
	downloads = 0
	if _, e = u.Update(t.Context()); e != nil {
		t.Fatal(e)
	}
	if downloads >= len(second.Manifest.Files) {
		t.Fatal("unchanged historical assets downloaded again")
	}
	for _, f := range first.Manifest.Files {
		if f.Path == RegistryPath || f.Path == DefinitionsPath || f.Path == PetRegistryPath {
			continue
		}
		b, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if e != nil || Hash(b) != f.SHA256 {
			t.Fatalf("historical %s lost", f.Path)
		}
	}
	if _, e = s.Publish(first.Manifest.Version); e == nil {
		t.Fatal("rollback dropped later items")
	}
	old, _ := s.ReadFile(second.Manifest.Version, DefinitionsPath)
	c, _ := DecodeDefinitions(old)
	changed, e := NativePetConfig(native, c)
	if e != nil || !bytes.Equal(changed, native) {
		t.Fatal("pet config merge not idempotent", e)
	}
	// A damaged local sprite is restored without redownloading all history.
	bad := first.Manifest.Files[len(first.Manifest.Files)-1].Path
	os.WriteFile(filepath.Join(root, bad), []byte("bad"), 0600)
	downloads = 0
	if _, e = u.Update(t.Context()); e != nil || downloads != 1 {
		t.Fatalf("repair %d %v %s", downloads, e, bad)
	}
}
func TestExtendedContentRejectsBadTalentsIncompleteActionsAndPaths(t *testing.T) {
	p := testPet()
	p.Pet.Skills = []uint16{255}
	if e := (Catalog{Schema: 1, Items: []Item{p}}).Validate(nil); e == nil {
		t.Fatal("unknown talent accepted")
	}
	p = testPet()
	p.Pet.Skills = []uint16{1, 1}
	if e := (Catalog{Schema: 1, Items: []Item{p}}).Validate(nil); e == nil {
		t.Fatal("duplicate talent accepted")
	}
	for _, category := range []string{"cloth", "hair", "cap"} {
		if e := (Catalog{Schema: 1, Items: []Item{fixtureItem(33001, category)}}).Validate(nil); e == nil {
			t.Fatal("missing actions", category)
		}
	}
	for _, path := range []string{"config/PetCfg.ini", "object/pet/pet100_stand.img", "object/pet/pet43000_stand.img", "object/cloth/cloth22_stand.img", "object/itemCFG.pyc", "object/pet/../pet40000_stand.img"} {
		if AllowedPath(path) {
			t.Fatal("unsafe path", path)
		}
	}
	p = testPet()
	f := map[string][]byte{}
	for _, name := range ResourcePaths(p) {
		f[name] = pixel()
	}
	if e := validatePetSprites(p, f); e == nil {
		t.Fatal("single direction pet accepted")
	}
}
func TestExtendedContentDraftEditPreservesVersions(t *testing.T) {
	s, _ := NewStore(t.TempDir())
	r, e := s.Upload(extendedPack(t, Catalog{Schema: 1, Items: []Item{testPet()}}), "test", nil)
	if e != nil {
		t.Fatal(e)
	}
	c := r.Catalog
	c.Items[0].Name = "编辑宠物"
	next, e := s.EditDraft(r.Manifest.Version, c, "GM", nil)
	if e != nil {
		t.Fatal(e)
	}
	if next.Manifest.Version == r.Manifest.Version {
		t.Fatal("draft overwritten")
	}
	old, e := s.Release(r.Manifest.Version)
	if e != nil || old.Catalog.Items[0].Name == c.Items[0].Name {
		t.Fatal("old record changed")
	}
	publish(t, s, next)
	c.Items[0].Name = "非法覆盖"
	if _, e = s.EditDraft(next.Manifest.Version, c, "GM", nil); e == nil {
		t.Fatal("published identity changed")
	}
	history, e := s.History()
	if e != nil || len(history) != 2 {
		t.Fatal(fmt.Sprint(history), e)
	}
}

func TestExtendedContentExternalPNGPack(t *testing.T) {
	path := os.Getenv("QQT_CONTENT_TEST_PACK")
	if path == "" {
		t.Skip("run with generated PNG pack")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	s, e := NewStore(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	r, e := s.Upload(raw, "cross-language-png", nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(r.Catalog.Items) != 25 {
		t.Fatal(len(r.Catalog.Items))
	}
	publish(t, s, r)
	if _, e = NewStore(s.root); e != nil {
		t.Fatal(e)
	}
	for _, x := range r.Catalog.Items {
		if movingCategory(x.Category) {
			base, _ := s.ReadFile(r.Manifest.Version, fmt.Sprintf("object/%s/%s%d_stand.img", x.Category, x.Category, x.ID))
			variant, _ := s.ReadFile(r.Manifest.Version, fmt.Sprintf("object/%s/%s%d_stand_m.img", x.Category, x.Category, x.ID))
			if !bytes.Equal(base, variant) {
				t.Fatal("native variant missing", x.ID)
			}
		}
	}
}
