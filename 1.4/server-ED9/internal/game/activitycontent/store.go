package activitycontent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"reflect"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type Release struct {
	Manifest  Manifest  `json:"manifest"`
	Catalog   Catalog   `json:"catalog"`
	Actor     string    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
}
type Store struct {
	root    string
	mu      sync.Mutex
	current atomic.Pointer[Release]
}

func NewStore(root string) (*Store, error) {
	if root == "" {
		return nil, fmt.Errorf("内容目录未配置")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &Store{root: abs}
	if err = os.MkdirAll(filepath.Join(abs, "versions"), 0700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(abs, "current.json"))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var pointer struct {
		Version string `json:"version"`
	}
	if err = json.Unmarshal(data, &pointer); err != nil {
		return nil, err
	}
	release, err := s.load(pointer.Version)
	if err != nil {
		return nil, fmt.Errorf("读取已发布资源：%w", err)
	}
	s.current.Store(&release)
	return s, nil
}
func cloneRelease(r *Release) *Release {
	if r == nil {
		return nil
	}
	b, _ := json.Marshal(r)
	var c Release
	_ = json.Unmarshal(b, &c)
	return &c
}
func (s *Store) Current() *Release {
	if s == nil {
		return nil
	}
	return cloneRelease(s.current.Load())
}
func (s *Store) KnownItem(id uint32) (itemcatalog.Entry, bool) {
	if s == nil {
		return itemcatalog.Entry{}, false
	}
	r := s.current.Load()
	if r != nil {
		for _, x := range r.Catalog.Items {
			if x.ID == id {
				return itemcatalog.Entry{ID: id, Index: id, RegistryCategory: x.Category, Name: x.Name, Description: x.DisplayDescription(), Kind: x.Category, Categories: []string{x.Category}, ClientSceneFactorySupported: x.Category == "platform", Confidence: "published-activity-content", SourceFiles: []string{"activity-content/" + r.Manifest.Version}}, true
			}
		}
	}
	return itemcatalog.Entry{}, false
}
func (s *Store) Items() []itemcatalog.Entry {
	r := s.Current()
	if r == nil {
		return nil
	}
	out := make([]itemcatalog.Entry, 0, len(r.Catalog.Items))
	for _, x := range r.Catalog.Items {
		v, _ := s.KnownItem(x.ID)
		out = append(out, v)
	}
	return out
}
func (s *Store) IsMaterial(id uint16) bool {
	x, ok := s.KnownItem(uint32(id))
	return ok && x.RegistryCategory == "platform"
}
func (s *Store) Equipment(id uint16) (equipment.Item, bool) {
	x, ok := s.KnownItem(uint32(id))
	if !ok {
		return equipment.Item{}, false
	}
	c, err := equipment.NewCatalog([]itemcatalog.Entry{x})
	if err != nil {
		return equipment.Item{}, false
	}
	return c.Lookup(id)
}
func (s *Store) Bundle(id string) (Bundle, bool) {
	r := s.Current()
	if r != nil {
		for _, b := range r.Catalog.Bundles {
			if b.ID == id {
				return b, true
			}
		}
	}
	return Bundle{}, false
}
func (s *Store) Upload(raw []byte, actor string, known func(uint16) bool) (Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pkg, err := ReadPackage(raw, func(id uint16) bool { _, ok := s.KnownItem(uint32(id)); return ok || known != nil && known(id) })
	if err != nil {
		return Release{}, err
	}
	for _, x := range pkg.Catalog.Items {
		_, published := s.KnownItem(x.ID)
		if !published && known != nil && known(uint16(x.ID)) {
			return Release{}, fmt.Errorf("活动物品%d与内置物品冲突", x.ID)
		}
	}
	inherited := map[string]File{}
	inheritedVersion := ""
	if current := s.current.Load(); current != nil {
		inheritedVersion = current.Manifest.Version
		existing := map[uint32]Item{}
		for _, x := range current.Catalog.Items {
			existing[x.ID] = x
		}
		for _, x := range pkg.Catalog.Items {
			if old, ok := existing[x.ID]; ok && !reflect.DeepEqual(old, x) {
				return Release{}, fmt.Errorf("已发布物品%d不可覆盖，请使用新ID", x.ID)
			}
		}
		for _, x := range current.Catalog.Items {
			found := false
			for _, n := range pkg.Catalog.Items {
				found = found || n.ID == x.ID
			}
			if !found {
				pkg.Catalog.Items = append(pkg.Catalog.Items, x)
			}
		}
		bundles := map[string]Bundle{}
		for _, b := range pkg.Catalog.Bundles {
			bundles[b.ID] = b
		}
		for _, b := range current.Catalog.Bundles {
			if old, ok := bundles[b.ID]; ok {
				if !reflect.DeepEqual(old, b) {
					return Release{}, fmt.Errorf("已发布礼包%s不可覆盖", b.ID)
				}
			} else {
				pkg.Catalog.Bundles = append(pkg.Catalog.Bundles, b)
			}
		}
		for _, f := range current.Manifest.Files {
			if f.Path == RegistryPath || f.Path == DefinitionsPath || f.Path == PetRegistryPath {
				continue
			}
			if newData, ok := pkg.Files[f.Path]; ok && Hash(newData) != f.SHA256 {
				return Release{}, fmt.Errorf("已发布外观资源不可覆盖：%s", f.Path)
			}
			if _, present := pkg.Files[f.Path]; !present {
				inherited[f.Path] = f
			}
		}
	}
	sort.Slice(pkg.Catalog.Items, func(i, j int) bool { return pkg.Catalog.Items[i].ID < pkg.Catalog.Items[j].ID })
	sort.Slice(pkg.Catalog.Bundles, func(i, j int) bool { return pkg.Catalog.Bundles[i].ID < pkg.Catalog.Bundles[j].ID })
	if err := pkg.Catalog.Validate(nil); err != nil {
		return Release{}, err
	}
	tsv, err := Registry(pkg.Catalog)
	if err != nil {
		return Release{}, err
	}
	pkg.Files[RegistryPath] = tsv
	catalog, _ := json.Marshal(pkg.Catalog)
	if extended(pkg.Catalog) {
		pkg.Files[DefinitionsPath] = catalog
		pkg.Files[PetRegistryPath] = PetRegistry(pkg.Catalog)
	}
	m := NewManifest(pkg.Files, catalog)
	for _, f := range inherited {
		m.Files = append(m.Files, f)
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	m.Version = ""
	manifestBytes, _ := json.Marshal(m)
	m.Version = Hash(manifestBytes)
	if err = m.Validate(); err != nil {
		return Release{}, err
	}
	r := Release{Manifest: m, Catalog: pkg.Catalog, Actor: actor, CreatedAt: time.Now().UTC()}
	destination := filepath.Join(s.root, "versions", m.Version)
	if _, err := os.Stat(destination); err == nil {
		return s.load(m.Version)
	} else if !os.IsNotExist(err) {
		return Release{}, err
	}
	dir, err := os.MkdirTemp(filepath.Join(s.root, "versions"), ".upload-")
	if err != nil {
		return Release{}, err
	}
	defer os.RemoveAll(dir)
	for _, file := range m.Files {
		name := file.Path
		b, present := pkg.Files[name]
		if !present {
			var e error
			b, e = s.ReadFile(inheritedVersion, name)
			if e != nil || Hash(b) != file.SHA256 {
				return Release{}, fmt.Errorf("历史资源损坏：%s", name)
			}
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return Release{}, err
		}
		if err = writeSynced(p, b); err != nil {
			return Release{}, err
		}
	}
	data, _ := json.Marshal(r)
	if err = writeSynced(filepath.Join(dir, "release.json"), data); err != nil {
		return Release{}, err
	}
	if err = os.Rename(dir, destination); err != nil {
		return Release{}, err
	}
	return r, nil
}
func (s *Store) Publish(version string) (Release, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.load(version)
	if err != nil {
		return Release{}, err
	}
	if current := s.current.Load(); current != nil {
		items := map[uint32]Item{}
		for _, x := range r.Catalog.Items {
			items[x.ID] = x
		}
		for _, old := range current.Catalog.Items {
			if next, ok := items[old.ID]; !ok || !reflect.DeepEqual(next, old) {
				return Release{}, fmt.Errorf("草稿缺少已发布物品，请重新上传合并")
			}
		}
		files := map[string]string{}
		for _, f := range r.Manifest.Files {
			files[f.Path] = f.SHA256
		}
		for _, f := range current.Manifest.Files {
			if f.Path != RegistryPath && f.Path != DefinitionsPath && f.Path != PetRegistryPath && files[f.Path] != f.SHA256 {
				return Release{}, fmt.Errorf("草稿会覆盖已发布外观")
			}
		}
		bundles := map[string]Bundle{}
		for _, b := range r.Catalog.Bundles {
			bundles[b.ID] = b
		}
		for _, old := range current.Catalog.Bundles {
			if !reflect.DeepEqual(bundles[old.ID], old) {
				return Release{}, fmt.Errorf("草稿缺少已发布礼包")
			}
		}
	}
	data, _ := json.Marshal(struct {
		Version string `json:"version"`
	}{version})
	if err = atomicWrite(filepath.Join(s.root, "current.json"), data); err != nil {
		return Release{}, err
	}
	s.current.Store(&r)
	return *cloneRelease(&r), nil
}
func (s *Store) History() ([]Release, error) {
	entries, err := os.ReadDir(filepath.Join(s.root, "versions"))
	if err != nil {
		return nil, err
	}
	out := []Release{}
	for _, entry := range entries {
		if !entry.IsDir() || !ValidVersion(entry.Name()) {
			continue
		}
		r, err := s.loadMetadata(entry.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}
func (s *Store) loadMetadata(version string) (Release, error) {
	if !ValidVersion(version) {
		return Release{}, fmt.Errorf("无效资源版本")
	}
	data, err := os.ReadFile(filepath.Join(s.root, "versions", version, "release.json"))
	if err != nil {
		return Release{}, err
	}
	var r Release
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.Manifest.Version != version {
		return r, fmt.Errorf("资源目录版本不符")
	}
	if err = r.Manifest.Validate(); err != nil {
		return r, err
	}
	if err = r.Catalog.Validate(nil); err != nil {
		return r, err
	}
	catalog, _ := json.Marshal(r.Catalog)
	if Hash(catalog) != r.Manifest.CatalogSHA256 {
		return r, fmt.Errorf("资源物品表校验失败")
	}
	return r, nil
}
func (s *Store) load(version string) (Release, error) {
	r, err := s.loadMetadata(version)
	if err != nil {
		return r, err
	}
	expected, err := Registry(r.Catalog)
	if err != nil {
		return r, err
	}
	wanted := map[string]bool{RegistryPath: true}
	if extended(r.Catalog) {
		wanted[DefinitionsPath] = true
		wanted[PetRegistryPath] = true
	}
	for _, x := range r.Catalog.Items {
		if x.Category == "platform" {
			wanted[fmt.Sprintf("object/item/item%d_stand.img", x.ID)] = true
		}
		for _, p := range ResourcePaths(x) {
			wanted[p] = true
		}
	}
	for _, f := range r.Manifest.Files {
		if !wanted[f.Path] {
			return r, fmt.Errorf("清单与物品不一致")
		}
		delete(wanted, f.Path)
		b, err := s.ReadFile(version, f.Path)
		if err != nil {
			return r, err
		}
		if int64(len(b)) != f.Size || Hash(b) != f.SHA256 {
			return r, fmt.Errorf("内容损坏：%s", f.Path)
		}
		if f.Path == DefinitionsPath && Hash(b) != r.Manifest.CatalogSHA256 {
			return r, fmt.Errorf("下载配置与发布目录不一致")
		}
		if f.Path == PetRegistryPath && string(b) != string(PetRegistry(r.Catalog)) {
			return r, fmt.Errorf("宠物表与发布配置不一致")
		}
		if f.Path == RegistryPath && string(b) != string(expected) {
			return r, fmt.Errorf("客户端表与服务器物品不一致")
		}
	}
	if len(wanted) > 0 {
		return r, fmt.Errorf("资源清单不完整")
	}
	return r, nil
}
func (s *Store) ReadFile(version, name string) ([]byte, error) {
	if !ValidVersion(version) || !AllowedPath(name) {
		return nil, fmt.Errorf("无效内容路径")
	}
	return os.ReadFile(filepath.Join(s.root, "versions", version, filepath.FromSlash(name)))
}
func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	return err
}
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".content-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	f.Close()
	defer os.Remove(tmp)
	if err = writeSynced(tmp, data); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
