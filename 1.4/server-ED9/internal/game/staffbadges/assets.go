// Package staffbadges installs owned SVG-derived chat identity badges.
package staffbadges

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petassets"
	"sort"
	"strings"
)

//go:embed resources
var payload embed.FS

type Manifest struct {
	Files map[string]string `json:"files"`
	Roles []string          `json:"roles"`
}

func Resource(path string) ([]byte, error) { return payload.ReadFile("resources/" + path) }
func Validate() (Manifest, error) {
	var m Manifest
	data, err := Resource("manifest.json")
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	roles := []string{"admin", "patrol", "streamer", "referee", "captain"}
	if len(m.Files) != 2*len(roles)+1 || len(m.Roles) != len(roles) {
		return m, fmt.Errorf("staff badge inventory mismatch")
	}
	for i, role := range roles {
		if m.Roles[i] != role || m.Files["object/ui/level/staff/"+role+".img"] == "" {
			return m, fmt.Errorf("missing staff badge %s", role)
		}
	}
	for path, want := range m.Files {
		if filepath.IsAbs(path) || strings.Contains(path, "..") || strings.ContainsAny(path, "\\:") {
			return m, fmt.Errorf("unsafe staff badge path")
		}
		raw, e := Resource(path)
		if e != nil {
			return m, e
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			return m, fmt.Errorf("staff badge checksum %s", path)
		}
		if strings.HasSuffix(path, ".img") {
			if e = itemcatalog.ValidateDIMG(raw, false); e != nil {
				return m, e
			}
			if binary.LittleEndian.Uint32(raw[32:36]) != 18 || binary.LittleEndian.Uint32(raw[36:40]) != 18 {
				return m, fmt.Errorf("staff badge geometry")
			}
		}
	}
	index, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		return m, err
	}
	if _, err = petassets.MergeIndex(nil, index); err != nil {
		return m, err
	}
	if len(index) != 12+len(roles)*80 {
		return m, fmt.Errorf("staff badge HD inventory mismatch")
	}
	for p := 12; p < len(index); p += 80 {
		row := index[p : p+80]
		if binary.LittleEndian.Uint32(row[32:36]) != 18 || binary.LittleEndian.Uint32(row[36:40]) != 18 || binary.LittleEndian.Uint32(row[40:44]) != 36 || binary.LittleEndian.Uint32(row[44:48]) != 36 {
			return m, fmt.Errorf("staff badge HD dimensions")
		}
		plane, e := Resource("res/qqt-hd/pixels/" + hex.EncodeToString(row[48:]) + ".bin")
		if e != nil {
			return m, e
		}
		if len(plane) != 16+36*36*4 || string(plane[:8]) != "QTHDPIX1" {
			return m, fmt.Errorf("invalid staff HD plane")
		}
	}
	return m, nil
}

func Install(root string) (int, error) {
	m, err := Validate()
	if err != nil {
		return 0, err
	}
	staged := map[string][]byte{}
	for path := range m.Files {
		raw, e := Resource(path)
		if e != nil {
			return 0, e
		}
		prior, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if e != nil && !os.IsNotExist(e) {
			return 0, e
		}
		if path == "res/qqt-hd/index.bin" {
			raw, e = petassets.MergeIndex(prior, raw)
			if e != nil {
				return 0, e
			}
		} else if e == nil && !bytes.Equal(prior, raw) {
			return 0, fmt.Errorf("staff badge collision: %s", path)
		}
		staged[path] = raw
	}
	paths := make([]string, 0, len(staged))
	for path := range staged {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	changed := 0
	for _, path := range paths {
		dest := filepath.Join(root, filepath.FromSlash(path))
		raw := staged[path]
		if prior, e := os.ReadFile(dest); e == nil && bytes.Equal(prior, raw) {
			continue
		}
		if e := os.MkdirAll(filepath.Dir(dest), 0755); e != nil {
			return changed, e
		}
		if e := os.WriteFile(dest, raw, 0644); e != nil {
			return changed, e
		}
		changed++
	}
	return changed, nil
}
