// Package activitycontent owns immutable, data-only activity item releases.
package activitycontent

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/functionitem"
	"qqtang/internal/game/itemcatalog"
)

const (
	SchemaVersion            = 1
	MinItemID         uint32 = 33000
	MaxItemID         uint32 = 33999
	MaxUploadBytes    int64  = 64 << 20
	MaxFileBytes      int64  = 8 << 20
	MaxExpandedBytes  int64  = 128 << 20
	MaxPublishedBytes int64  = 4 << 30
	RegistryPath             = "config/activity-content/items.tsv"
)

type Item struct {
	ID          uint32   `json:"id"`
	Category    string   `json:"category"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Actions     []string `json:"actions,omitempty"`
	Pet         *PetSpec `json:"pet,omitempty"`
}
type BundleItem struct {
	ItemID   uint16 `json:"item_id"`
	Quantity uint32 `json:"quantity"`
}
type Bundle struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Items []BundleItem `json:"items"`
}
type Catalog struct {
	Schema  int      `json:"schema"`
	Items   []Item   `json:"items"`
	Bundles []Bundle `json:"bundles,omitempty"`
}
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Schema        int    `json:"schema"`
	Version       string `json:"version"`
	CatalogSHA256 string `json:"catalog_sha256"`
	Files         []File `json:"files"`
}
type Package struct {
	Catalog Catalog
	Files   map[string][]byte
}

var versionPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var bundlePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

func ValidVersion(v string) bool { return versionPattern.MatchString(v) }
func Hash(data []byte) string    { h := sha256.Sum256(data); return hex.EncodeToString(h[:]) }
func nativeText(text string, limit int) ([]byte, error) {
	if strings.TrimSpace(text) == "" || strings.ContainsAny(text, "\r\n\t\x00") {
		return nil, fmt.Errorf("文字为空或含控制符")
	}
	b, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil || len(b) > limit {
		return nil, fmt.Errorf("文字超长或不能由旧客户端显示")
	}
	return b, nil
}
func (c Catalog) Validate(known func(uint16) bool) error {
	if c.Schema != SchemaVersion || len(c.Items) > 1000 || len(c.Bundles) > 200 {
		return fmt.Errorf("不支持的资源包版本或数量")
	}
	ids := map[uint32]bool{}
	for _, x := range c.Items {
		if x.ID < MinItemID || x.ID > MaxItemID || ids[x.ID] {
			return fmt.Errorf("物品ID必须唯一且在33000至33999之间")
		}
		ids[x.ID] = true
		if err := validateItem(x); err != nil {
			return err
		}
		if _, err := nativeText(x.Name, 64); err != nil {
			return fmt.Errorf("物品%d名称：%w", x.ID, err)
		}
		if _, err := nativeText(x.DisplayDescription(), 1024); err != nil {
			return fmt.Errorf("物品%d说明：%w", x.ID, err)
		}
	}
	keys := map[string]bool{}
	for _, b := range c.Bundles {
		if !bundlePattern.MatchString(b.ID) || keys[b.ID] || len(b.Items) == 0 || len(b.Items) > 30 {
			return fmt.Errorf("礼包编号或内容无效")
		}
		keys[b.ID] = true
		if _, err := nativeText(b.Name, 64); err != nil {
			return err
		}
		rewards := map[uint16]bool{}
		for _, r := range b.Items {
			if err := functionitem.ValidateStockReward(r.ItemID); err != nil {
				return err
			}
			if r.ItemID == 0 || r.Quantity == 0 || r.Quantity > 9999 || rewards[r.ItemID] {
				return fmt.Errorf("礼包奖励数量或ID无效")
			}
			rewards[r.ItemID] = true
			if !ids[uint32(r.ItemID)] && known != nil && !known(r.ItemID) {
				return fmt.Errorf("礼包奖励%d不存在", r.ItemID)
			}
		}
	}
	return nil
}
func ResourcePaths(x Item) []string {
	return resourcePaths(x)
}

// AllowedPath accepts only the reserved namespace and the generated text table.
// Executables, bytecode, script, configuration and existing item overrides fail.
func AllowedPath(name string) bool {
	if name == RegistryPath || name == DefinitionsPath || name == PetRegistryPath {
		return true
	}
	if path.Clean(name) != name || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
		return false
	}
	return allowedSpritePath(name)
}
func Registry(c Catalog) ([]byte, error) {
	var out strings.Builder
	items := append([]Item(nil), c.Items...)
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, x := range items {
		name, err := nativeText(x.Name, 64)
		if err != nil {
			return nil, err
		}
		desc, err := nativeText(x.DisplayDescription(), 1024)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&out, "%d\t%s\t%d\t%x\t%x\n", x.ID, x.Category, x.ID, name, desc)
	}
	return []byte(out.String()), nil
}
func ReadPackage(data []byte, known func(uint16) bool) (Package, error) {
	if len(data) == 0 || int64(len(data)) > MaxUploadBytes {
		return Package{}, fmt.Errorf("资源包过大或为空")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Package{}, fmt.Errorf("不是有效ZIP：%w", err)
	}
	if len(z.File) > 20001 {
		return Package{}, fmt.Errorf("资源文件过多")
	}
	files := map[string][]byte{}
	var expanded int64
	for _, f := range z.File {
		name := f.Name
		if f.FileInfo().IsDir() || f.Mode()&os.ModeType != 0 || path.Clean(name) != name || strings.ContainsAny(name, "\\:\x00") || strings.HasPrefix(name, "/") {
			return Package{}, fmt.Errorf("不允许的资源路径：%s", name)
		}
		if _, duplicate := files[name]; duplicate {
			return Package{}, fmt.Errorf("重复资源：%s", name)
		}
		if name != "catalog.json" && !AllowedPath(name) {
			return Package{}, fmt.Errorf("不支持的资源：%s", name)
		}
		if name == RegistryPath || name == DefinitionsPath || name == PetRegistryPath {
			return Package{}, fmt.Errorf("物品表由服务端生成，不能上传")
		}
		if f.UncompressedSize64 > uint64(MaxFileBytes) {
			return Package{}, fmt.Errorf("单个文件过大")
		}
		expanded += int64(f.UncompressedSize64)
		if expanded > MaxExpandedBytes {
			return Package{}, fmt.Errorf("解压后资源过大")
		}
		reader, e := f.Open()
		if e != nil {
			return Package{}, e
		}
		b, e := io.ReadAll(io.LimitReader(reader, MaxFileBytes+1))
		reader.Close()
		if e != nil || int64(len(b)) > MaxFileBytes {
			return Package{}, fmt.Errorf("资源解压失败")
		}
		files[name] = b
	}
	var c Catalog
	dec := json.NewDecoder(bytes.NewReader(files["catalog.json"]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Package{}, fmt.Errorf("catalog.json无效：%w", err)
	}
	if dec.Decode(new(any)) != io.EOF {
		return Package{}, fmt.Errorf("catalog.json含多份数据")
	}
	if err := c.Validate(known); err != nil {
		return Package{}, err
	}
	delete(files, "catalog.json")
	wanted := map[string]bool{}
	for _, x := range c.Items {
		for _, name := range ResourcePaths(x) {
			wanted[name] = true
			b, ok := files[name]
			if !ok && movingCategory(x.Category) && strings.HasSuffix(name, "_m.img") {
				b, ok = files[strings.TrimSuffix(name, "_m.img")+".img"]
				if ok {
					files[name] = b
					expanded += int64(len(b))
				}
				if expanded > MaxExpandedBytes {
					return Package{}, fmt.Errorf("生成动作变体后资源超过128MB，请分批上传")
				}
			}
			if !ok {
				return Package{}, fmt.Errorf("缺少资源：%s", name)
			}
			if err := itemcatalog.ValidateDIMG(b, strings.HasPrefix(name, "object/")); err != nil {
				return Package{}, fmt.Errorf("图片%s无效：%w", name, err)
			}
		}
	}
	for _, x := range c.Items {
		if err := validatePetSprites(x, files); err != nil {
			return Package{}, err
		}
	}
	for name := range files {
		if !wanted[name] {
			return Package{}, fmt.Errorf("资源没有对应的物品：%s", name)
		}
	}
	// The generic native battlefield constructor resolves category 4 (item),
	// while the inventory uses platform. Generate this alias ourselves; uploads
	// cannot supply unrelated scene bytes.
	for _, x := range c.Items {
		if x.Category == "platform" {
			files[fmt.Sprintf("object/item/item%d_stand.img", x.ID)] = files[ResourcePaths(x)[0]]
		}
	}
	return Package{Catalog: c, Files: files}, nil
}
func NewManifest(files map[string][]byte, catalog []byte) Manifest {
	m := Manifest{Schema: SchemaVersion, CatalogSHA256: Hash(catalog), Files: make([]File, 0, len(files))}
	for name, b := range files {
		m.Files = append(m.Files, File{Path: name, Size: int64(len(b)), SHA256: Hash(b)})
	}
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	data, _ := json.Marshal(m)
	m.Version = Hash(data)
	return m
}
func (m Manifest) Validate() error {
	if m.Schema != SchemaVersion || !ValidVersion(m.Version) || !ValidVersion(m.CatalogSHA256) || len(m.Files) > 50001 {
		return fmt.Errorf("无效内容版本")
	}
	seen := map[string]bool{}
	var total int64
	for _, f := range m.Files {
		if !AllowedPath(f.Path) || seen[f.Path] || f.Size < 0 || f.Size > MaxFileBytes || !versionPattern.MatchString(f.SHA256) {
			return fmt.Errorf("无效内容清单：%s", f.Path)
		}
		seen[f.Path] = true
		total += f.Size
	}
	if !seen[RegistryPath] || total > MaxPublishedBytes {
		return fmt.Errorf("内容表缺失或资源过大")
	}
	copy := m
	copy.Version = ""
	data, _ := json.Marshal(copy)
	if Hash(data) != m.Version {
		return fmt.Errorf("内容版本校验失败")
	}
	return nil
}

func itemImageValid(name string, b []byte) error {
	return itemcatalog.ValidateDIMG(b, strings.HasPrefix(name, "object/"))
}
func ValidateRegistry(data []byte) error {
	if len(data) > 3<<20 {
		return fmt.Errorf("活动物品表过大")
	}
	ids := map[uint64]bool{}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 5 {
			return fmt.Errorf("活动物品表字段无效")
		}
		id, err := strconv.ParseUint(fields[0], 10, 32)
		if err != nil || id < uint64(MinItemID) || id > uint64(MaxItemID) || ids[id] || fields[2] != fields[0] {
			return fmt.Errorf("活动物品表ID无效")
		}
		ids[id] = true
		if !SupportedCategory(fields[1]) {
			return fmt.Errorf("活动物品表类型无效")
		}
		for i, limit := range []int{64, 1024} {
			b, err := hex.DecodeString(fields[i+3])
			if err != nil || len(b) == 0 || len(b) > limit || bytes.ContainsAny(b, "\r\n\t\x00") {
				return fmt.Errorf("活动物品表文字无效")
			}
			if _, err = simplifiedchinese.GBK.NewDecoder().Bytes(b); err != nil {
				return err
			}
		}
	}
	return nil
}
