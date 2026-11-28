//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

type Row struct {
	Path    string   `json:"path"`
	SHA     string   `json:"sha256"`
	Bytes   int64    `json:"bytes"`
	Allowed []string `json:"allowed"`
}
type Plan struct {
	Source   string `json:"source_revision"`
	Files    []Row  `json:"files"`
	Obsolete []Row  `json:"obsolete"`
	Client   string `json:"client_sha256"`
	OldIndex string `json:"old_index"`
	NewIndex string `json:"new_index"`
}

var dataPaths = map[string]bool{
	"runtime/client-patched/data/object.idx":                                                                        true,
	"runtime/client-patched/data/object.pkg":                                                                        true,
	"runtime/client-patched/object/item/item28001_stand.img":                                                        true,
	"runtime/client-patched/res/qqt-hd/index.bin":                                                                   true,
	"runtime/client-patched/res/qqt-hd/masters/index.bin":                                                           true,
	"runtime/client-patched/res/qqt-hd/pixels/cb1b0ab85cfaec9d554cde0746c015587e15d5798c2282d0657419a0c5aa2402.bin": true,
	"runtime/client-patched/object/itemCFG.py":                                                                      true,
	"runtime/client-patched/object/itemCFG.pyc":                                                                     true,
	"runtime/client-patched/object/commodityCFG.py":                                                                 true,
	"runtime/client-patched/object/commodityCFG.pyc":                                                                true,
	"runtime/client-patched/config/Commodity.ini":                                                                   true,
}

const obsoletePath = "runtime/client-patched/res/qqt-hd/pixels/b6d325a0f937a3619f1d4688dec628e4445438862a9bd095238abb5f13b0f314.bin"

func hash(p string) (string, error) {
	f, e := os.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func safe(root, rel string) (string, error) {
	if strings.ContainsAny(rel, ":\\") || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("unsafe path %q", rel)
	}
	p := filepath.Join(root, filepath.FromSlash(rel))
	r, e := filepath.Rel(root, p)
	if e != nil || r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) || filepath.IsAbs(r) {
		return "", fmt.Errorf("unsafe path %q", rel)
	}
	for q := p; q != root; q = filepath.Dir(q) {
		s, e := os.Lstat(q)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if s.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("linked target rejected %s", q)
		}
	}
	return p, nil
}
func has(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// Enumerate only; never terminate any process. Query its actual executable path.
func idle(root string) error {
	k := syscall.NewLazyDLL("kernel32.dll")
	snap, _, e := k.NewProc("CreateToolhelp32Snapshot").Call(2, 0)
	if snap == ^uintptr(0) {
		return e
	}
	defer syscall.CloseHandle(syscall.Handle(snap))
	type entry struct {
		Size, Usage, PID        uint32
		Heap                    uintptr
		Module, Threads, Parent uint32
		Priority                int32
		Flags                   uint32
		Exe                     [260]uint16
	}
	var v entry
	v.Size = uint32(unsafe.Sizeof(v))
	first := k.NewProc("Process32FirstW")
	next := k.NewProc("Process32NextW")
	ok, _, firstErr := first.Call(snap, uintptr(unsafe.Pointer(&v)))
	if ok == 0 {
		return fmt.Errorf("cannot enumerate processes: %v", firstErr)
	}
	prefix := strings.ToLower(filepath.Clean(root)) + string(os.PathSeparator)
	for ok != 0 {
		if v.PID != uint32(os.Getpid()) {
			h, _, _ := k.NewProc("OpenProcess").Call(0x1000, 0, uintptr(v.PID))
			if h != 0 {
				var b [32768]uint16
				n := uint32(len(b))
				r, _, _ := k.NewProc("QueryFullProcessImageNameW").Call(h, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)))
				syscall.CloseHandle(syscall.Handle(h))
				if r != 0 && strings.HasPrefix(strings.ToLower(syscall.UTF16ToString(b[:n])), prefix) {
					return fmt.Errorf("请先退出目标游戏和启动器 (PID %d)", v.PID)
				}
			}
		}
		ok, _, _ = next.Call(snap, uintptr(unsafe.Pointer(&v)))
	}
	return nil
}
func readJSON(p string) (map[string]interface{}, error) {
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
	var m map[string]interface{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	e = d.Decode(&m)
	if e == nil && m == nil {
		e = errors.New("empty JSON object")
	}
	return m, e
}
func indexMerge(m map[string]interface{}, old, new string) {
	update := func(m map[string]interface{}) {
		for _, k := range []string{"index_sha256", "master_index_sha256", "approved_15x_index_sha256"} {
			if m[k] == old {
				m[k] = new
			}
		}
	}
	update(m)
	if p, ok := m["display_art_profile"].(map[string]interface{}); ok {
		update(p)
	}
	if gold, ok := m["native_gold_bubble_hd"].(map[string]interface{}); ok {
		if indexes, ok := gold["indexes"].(map[string]interface{}); ok {
			for _, v := range indexes {
				if row, ok := v.(map[string]interface{}); ok {
					if row["sha256"] == old {
						row["sha256"] = new
					}
				}
			}
		}
	}
}
func run(root, payload string, apply bool) error {
	root, e := filepath.EvalSymlinks(root)
	if e != nil {
		return e
	}
	payload, e = filepath.EvalSymlinks(payload)
	if e != nil {
		return e
	}
	if strings.HasPrefix(strings.ToLower(payload)+"\\", strings.ToLower(root)+"\\") {
		return errors.New("payload must be outside target")
	}
	b, e := os.ReadFile(filepath.Join(payload, "plan.json"))
	if e != nil {
		return e
	}
	var plan Plan
	if e = json.Unmarshal(b, &plan); e != nil {
		return e
	}
	if len(plan.Files) != 11 {
		return errors.New("expected exactly eleven data files")
	}
	seenPaths := map[string]bool{}
	for _, r := range plan.Files {
		if !dataPaths[r.Path] || seenPaths[r.Path] {
			return errors.New("unexpected or duplicate data path")
		}
		seenPaths[r.Path] = true
	}
	if len(plan.Obsolete) != 1 || plan.Obsolete[0].Path != obsoletePath || plan.Obsolete[0].SHA != "b6d325a0f937a3619f1d4688dec628e4445438862a9bd095238abb5f13b0f314" {
		return errors.New("unexpected obsolete plane")
	}
	p, e := safe(root, "runtime/client-patched/Client.exe")
	if e != nil {
		return e
	}
	h, e := hash(p)
	if e != nil || h != plan.Client {
		return errors.New("未知客户端版本，未修改任何文件")
	}
	if e = idle(root); e != nil {
		return e
	}
	updates := map[string][]byte{}
	deletes := map[string]bool{}
	for _, r := range plan.Files {
		p, e := safe(root, r.Path)
		if e != nil {
			return e
		}
		h, e := hash(p)
		if os.IsNotExist(e) {
			h = "missing"
		} else if e != nil {
			return e
		}
		if !has(r.Allowed, h) {
			return fmt.Errorf("未知文件版本，拒绝覆盖: %s (%s)", r.Path, h)
		}
		src, e := safe(filepath.Join(payload, "files"), r.Path)
		if e != nil {
			return e
		}
		data, e := os.ReadFile(src)
		if e != nil {
			return e
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != r.SHA || int64(len(data)) != r.Bytes {
			return fmt.Errorf("payload integrity: %s", r.Path)
		}
		if h != r.SHA {
			updates[r.Path] = data
		}
	}
	for _, r := range plan.Obsolete {
		p, e := safe(root, r.Path)
		if e != nil {
			return e
		}
		h, e := hash(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if h != r.SHA {
			return fmt.Errorf("unknown obsolete plane %s", r.Path)
		}
		deletes[r.Path] = true
	}
	metadata := []string{"release-manifest.json", "runtime/patches/dot-hd-assets.json", "runtime/patches/client-clear-scale.json"}
	for _, rel := range metadata {
		p, e := safe(root, rel)
		if e != nil {
			return e
		}
		m, e := readJSON(p)
		if e != nil {
			return fmt.Errorf("metadata %s: %w", rel, e)
		}
		indexMerge(m, plan.OldIndex, plan.NewIndex)
		if rel == "release-manifest.json" {
			rows, ok := m["files"].([]interface{})
			if !ok {
				return errors.New("release manifest files is not an array")
			}
			result := []interface{}{}
			seen := map[string]bool{}
			for _, row := range rows {
				item, ok := row.(map[string]interface{})
				if !ok {
					return errors.New("invalid manifest row")
				}
				name, ok := item["path"].(string)
				if !ok {
					return errors.New("invalid manifest path")
				}
				if seen[name] {
					return errors.New("duplicate manifest row")
				}
				seen[name] = true
				if deletes[name] || obsolete(plan.Obsolete, name) {
					continue
				}
				for _, r := range plan.Files {
					if name == r.Path {
						item["size"] = r.Bytes
						item["sha256"] = r.SHA
					}
				}
				result = append(result, item)
			}
			for _, r := range plan.Files {
				if !seen[r.Path] {
					result = append(result, map[string]interface{}{"path": r.Path, "size": r.Bytes, "sha256": r.SHA})
				}
			}
			m["files"] = result
			fs, ok := m["feature_sources"].(map[string]interface{})
			if !ok {
				return errors.New("feature_sources missing/invalid")
			}
			fs["golden_armor_ticket_storefront"] = plan.Source
			fs["original_blue_yellow_egg"] = plan.Source
			m["data_increment"] = map[string]interface{}{"source_revision": plan.Source, "scope": "tickets-1000-sugar-and-original-egg-only", "file_count": 11, "preserves_binary_source_revision": true}
		}
		data, e := json.MarshalIndent(m, "", "  ")
		if e != nil {
			return e
		}
		data = append(data, '\n')
		old, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		if string(old) != string(data) {
			updates[rel] = data
		}
	}
	if !apply {
		fmt.Printf("PASS preflight: 11 data files; %d replacements; %d obsolete removals\n", len(updates), len(deletes))
		return nil
	}
	// Prewrite every replacement; rollback each completed rename if commit fails.
	type change struct {
		rel, path, temp, backup string
		had, committed          bool
	}
	list := []*change{}
	rollback := func() {
		for i := len(list) - 1; i >= 0; i-- {
			c := list[i]
			if c.committed {
				os.Remove(c.path)
				if c.had {
					os.Rename(c.backup, c.path)
				}
			}
			if c.temp != "" {
				os.Remove(c.temp)
			}
		}
	}
	for rel, data := range updates {
		p, _ := safe(root, rel)
		if e = os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			rollback()
			return e
		}
		f, e := os.CreateTemp(filepath.Dir(p), ".qqt-data-new-")
		if e != nil {
			rollback()
			return e
		}
		_, e = f.Write(data)
		if e == nil {
			e = f.Sync()
		}
		f.Close()
		if e != nil {
			os.Remove(f.Name())
			rollback()
			return e
		}
		list = append(list, &change{rel: rel, path: p, temp: f.Name()})
	}
	for rel := range deletes {
		p, _ := safe(root, rel)
		list = append(list, &change{rel: rel, path: p})
	}
	// Recheck process state immediately before the first mutation.
	if e = idle(root); e != nil {
		rollback()
		return e
	}
	for _, c := range list {
		_, e = os.Stat(c.path)
		c.had = e == nil
		if e != nil && !os.IsNotExist(e) {
			rollback()
			return e
		}
		if c.had {
			f, e := os.CreateTemp(filepath.Dir(c.path), ".qqt-data-backup-")
			if e != nil {
				rollback()
				return e
			}
			c.backup = f.Name()
			f.Close()
			os.Remove(c.backup)
			if e = os.Rename(c.path, c.backup); e != nil {
				rollback()
				return e
			}
		}
		c.committed = true
		if c.temp != "" {
			if e = os.Rename(c.temp, c.path); e != nil {
				rollback()
				return e
			}
		}
	}
	for _, c := range list {
		if c.had {
			os.Remove(c.backup)
		}
	}
	fmt.Printf("PASS applied: %d data/metadata replacements; %d obsolete removals\n", len(updates), len(deletes))
	return nil
}
func obsolete(rows []Row, p string) bool {
	for _, r := range rows {
		if r.Path == p {
			return true
		}
	}
	return false
}
func main() {
	root := flag.String("root", "", "installation root")
	payload := flag.String("payload", "", "reviewed payload")
	apply := flag.Bool("apply", false, "apply after preflight")
	logPath := flag.String("log", "", "installer diagnostic log")
	flag.Parse()
	if *logPath != "" {
		f, e := os.Create(*logPath)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(2)
		}
		defer f.Close()
		os.Stdout = f
		os.Stderr = f
	}
	if *root == "" || *payload == "" {
		fmt.Fprintln(os.Stderr, "root/payload required")
		os.Exit(2)
	}
	if e := run(*root, *payload, *apply); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
