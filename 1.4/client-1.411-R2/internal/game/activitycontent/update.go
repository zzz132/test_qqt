package activitycontent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const installedFile = ".activity-content-installed.json"
const journalFile = ".activity-content-journal.json"

var stageName = regexp.MustCompile(`^\.activity-content-stage-[0-9]+$`)

type journalEntry struct {
	Path   string `json:"path"`
	HadOld bool   `json:"had_old"`
}
type updateJournal struct {
	Stage   string         `json:"stage"`
	Entries []journalEntry `json:"entries"`
}
type Updater struct {
	Root    string
	URL     string
	HTTP    *http.Client
	Running func() bool
}

func ValidateURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("活动资源地址必须是完整的HTTP或HTTPS地址")
	}
	return nil
}
func (u Updater) running() bool { return u.Running != nil && u.Running() }
func (u Updater) get(ctx context.Context, address string, limit int64) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, err
	}
	client := u.HTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	// Do not allow a content server redirect to arbitrary local/internal targets.
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := copy.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 && response.StatusCode != 204 {
		return nil, response.StatusCode, fmt.Errorf("资源服务返回HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, response.StatusCode, fmt.Errorf("资源读取失败或文件过大")
	}
	return data, response.StatusCode, nil
}

// safePath rejects symlinks/junctions at every existing component. All install
// destinations are below the selected client root and are data-only paths.
func safePath(root, name string) (string, error) {
	if name != installedFile && name != "config/PetCfg.ini" && !AllowedPath(name) {
		return "", fmt.Errorf("不允许更新：%s", name)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	cursor := abs
	if st, err := os.Lstat(cursor); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("客户端目录不存在或不是普通目录")
	}
	for _, part := range strings.Split(name, "/") {
		cursor = filepath.Join(cursor, part)
		st, err := os.Lstat(cursor)
		if err == nil && st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("活动资源路径包含链接")
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return cursor, nil
}
func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = fmt.Errorf("本地资源过大")
	}
	return data, err
}
func (u Updater) Recover() error {
	path := filepath.Join(u.Root, journalFile)
	data, err := readBounded(path, 16<<20)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if u.running() {
		return fmt.Errorf("请关闭本客户端目录下所有游戏，再恢复活动资源更新")
	}
	var j updateJournal
	if err = json.Unmarshal(data, &j); err != nil || !stageName.MatchString(j.Stage) || len(j.Entries) > 50003 {
		return fmt.Errorf("活动更新恢复记录损坏")
	}
	stage := filepath.Join(u.Root, j.Stage)
	st, err := os.Lstat(stage)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("活动更新备份目录损坏")
	}
	seen := map[string]bool{}
	// Validate the entire rollback plan before changing any installed file.
	for _, entry := range j.Entries {
		if seen[entry.Path] {
			return fmt.Errorf("活动恢复记录包含重复路径")
		}
		seen[entry.Path] = true
		if _, err := safePath(u.Root, entry.Path); err != nil {
			return err
		}
		if entry.HadOld {
			old, err := safePath(filepath.Join(stage, "old"), entry.Path)
			if err != nil {
				return err
			}
			if _, err := readBounded(old, localFileLimit(entry.Path)); err != nil {
				return err
			}
		}
	}
	for i := len(j.Entries) - 1; i >= 0; i-- {
		entry := j.Entries[i]
		target, _ := safePath(u.Root, entry.Path)
		if entry.HadOld {
			backup, _ := safePath(filepath.Join(stage, "old"), entry.Path)
			b, err := readBounded(backup, localFileLimit(entry.Path))
			if err != nil {
				return err
			}
			if err = atomicWrite(target, b); err != nil {
				return err
			}
		} else if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	return os.RemoveAll(stage)
}
func (u Updater) Update(ctx context.Context) (string, error) {
	if err := u.Recover(); err != nil {
		return "", err
	}
	if u.URL == "" {
		return "", nil
	}
	if err := ValidateURL(u.URL); err != nil {
		return "", err
	}
	base := strings.TrimRight(u.URL, "/")
	data, status, err := u.get(ctx, base+"/current.json", 16<<20)
	if err != nil {
		return "", err
	}
	if status == 204 {
		return "", nil
	}
	var manifest Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&manifest); err != nil {
		return "", err
	}
	if dec.Decode(new(any)) != io.EOF {
		return "", fmt.Errorf("资源清单包含额外数据")
	}
	if err = manifest.Validate(); err != nil {
		return "", err
	}
	matches := true
	for _, f := range manifest.Files {
		target, err := safePath(u.Root, f.Path)
		if err != nil {
			return "", err
		}
		b, err := readBounded(target, MaxFileBytes)
		if err != nil || int64(len(b)) != f.Size || Hash(b) != f.SHA256 {
			matches = false
			break
		}
	}
	if matches {
		marker, e := readBounded(filepath.Join(u.Root, installedFile), 16<<20)
		var installed Manifest
		if e != nil || json.Unmarshal(marker, &installed) != nil || installed.Version != manifest.Version {
			matches = false
		}
	}
	if matches {
		if f := manifestFile(manifest, DefinitionsPath); f != nil {
			b, e := readBounded(filepath.Join(u.Root, DefinitionsPath), MaxFileBytes)
			if e != nil {
				return "", e
			}
			c, e := DecodeDefinitions(b)
			if e != nil {
				return "", e
			}
			base, e := readBounded(filepath.Join(u.Root, "config/PetCfg.ini"), MaxFileBytes)
			if e != nil {
				return "", e
			}
			next, e := NativePetConfig(base, c)
			if e != nil {
				return "", e
			}
			matches = bytes.Equal(base, next)
		}
		if matches {
			return manifest.Version, nil
		}
	}
	if u.running() {
		return "", fmt.Errorf("有新的活动资源，请先关闭本目录下的所有游戏再启动")
	}
	stage, err := os.MkdirTemp(u.Root, ".activity-content-stage-")
	if err != nil {
		return "", err
	}
	journalCommitted := false
	defer func() {
		if !journalCommitted {
			_ = os.RemoveAll(stage)
		}
	}()
	if err = os.MkdirAll(filepath.Join(stage, "old"), 0700); err != nil {
		return "", err
	}
	j := updateJournal{Stage: filepath.Base(stage)}
	// Download and verify every file before touching the live client.
	for _, f := range manifest.Files {
		targetLocal, err := safePath(u.Root, f.Path)
		if err != nil {
			return "", err
		}
		b, err := readBounded(targetLocal, MaxFileBytes)
		unchanged := err == nil && int64(len(b)) == f.Size && Hash(b) == f.SHA256
		if err != nil || int64(len(b)) != f.Size || Hash(b) != f.SHA256 {
			b, _, err = u.get(ctx, base+"/"+manifest.Version+"/"+f.Path, f.Size)
		}
		if err != nil {
			return "", err
		}
		if int64(len(b)) != f.Size || Hash(b) != f.SHA256 {
			return "", fmt.Errorf("资源校验失败：%s", f.Path)
		}
		if f.Path == RegistryPath {
			if err = ValidateRegistry(b); err != nil {
				return "", err
			}
		} else if f.Path == PetRegistryPath {
			if err = ValidatePetRegistry(b); err != nil {
				return "", err
			}
		} else if f.Path == DefinitionsPath {
			if Hash(b) != manifest.CatalogSHA256 {
				return "", fmt.Errorf("物品配置摘要不一致")
			}
			if _, err = DecodeDefinitions(b); err != nil {
				return "", err
			}
		} else if err = itemImageValid(f.Path, b); err != nil {
			return "", err
		}
		target := filepath.Join(stage, "new", filepath.FromSlash(f.Path))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return "", err
		}
		if err = writeSynced(target, b); err != nil {
			return "", err
		}
		if !unchanged {
			j.Entries = append(j.Entries, journalEntry{Path: f.Path})
		}
	}
	if manifestFile(manifest, DefinitionsPath) != nil {
		b, e := readBounded(filepath.Join(stage, "new", DefinitionsPath), MaxFileBytes)
		if e != nil {
			return "", e
		}
		c, e := DecodeDefinitions(b)
		if e != nil {
			return "", e
		}
		petData, e := readBounded(filepath.Join(stage, "new", PetRegistryPath), MaxFileBytes)
		if e != nil || !bytes.Equal(petData, PetRegistry(c)) {
			return "", fmt.Errorf("宠物表与配置不一致")
		}
		expected, e := Registry(c)
		if e != nil {
			return "", e
		}
		actual, e := readBounded(filepath.Join(stage, "new", RegistryPath), MaxFileBytes)
		if e != nil || !bytes.Equal(expected, actual) {
			return "", fmt.Errorf("客户端物品表与发布配置不一致")
		}
		configPath, e := safePath(u.Root, "config/PetCfg.ini")
		if e != nil {
			return "", e
		}
		original, e := readBounded(configPath, MaxFileBytes)
		if e != nil {
			return "", e
		}
		next, e := NativePetConfig(original, c)
		if e != nil {
			return "", e
		}
		if e = writeSynced(filepath.Join(stage, "new", "config/PetCfg.ini"), next); e != nil {
			return "", e
		}
		j.Entries = append(j.Entries, journalEntry{Path: "config/PetCfg.ini"})
	}
	// Apply the registry after all art, and write the installed marker last.
	for i, e := range j.Entries {
		if e.Path == RegistryPath {
			j.Entries = append(append(j.Entries[:i:i], j.Entries[i+1:]...), e)
			break
		}
	}
	marker, _ := json.Marshal(manifest)
	if err = writeSynced(filepath.Join(stage, "new", installedFile), marker); err != nil {
		return "", err
	}
	j.Entries = append(j.Entries, journalEntry{Path: installedFile})
	for i := range j.Entries {
		target, err := safePath(u.Root, j.Entries[i].Path)
		if err != nil {
			return "", err
		}
		b, err := readBounded(target, localFileLimit(j.Entries[i].Path))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		j.Entries[i].HadOld = true
		backup := filepath.Join(stage, "old", filepath.FromSlash(j.Entries[i].Path))
		if err = os.MkdirAll(filepath.Dir(backup), 0700); err != nil {
			return "", err
		}
		if err = writeSynced(backup, b); err != nil {
			return "", err
		}
	}
	if u.running() {
		return "", fmt.Errorf("游戏已启动，活动资源稍后更新")
	}
	raw, _ := json.Marshal(j)
	if err = atomicWrite(filepath.Join(u.Root, journalFile), raw); err != nil {
		return "", err
	}
	journalCommitted = true
	for _, e := range j.Entries {
		target, err := safePath(u.Root, e.Path)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(target), 0755)
		}
		var b []byte
		if err == nil {
			b, err = readBounded(filepath.Join(stage, "new", filepath.FromSlash(e.Path)), localFileLimit(e.Path))
		}
		if err == nil {
			err = atomicWrite(target, b)
		}
		if err != nil {
			recovery := u.Recover()
			return "", errors.Join(err, recovery)
		}
	}
	if err = os.Remove(filepath.Join(u.Root, journalFile)); err != nil {
		return "", err
	}
	journalCommitted = false
	return manifest.Version, nil
}

func manifestFile(m Manifest, path string) *File {
	for _, f := range m.Files {
		if f.Path == path {
			return &f
		}
	}
	return nil
}

func localFileLimit(path string) int64 {
	if path == installedFile {
		return 16 << 20
	}
	return MaxFileBytes
}
