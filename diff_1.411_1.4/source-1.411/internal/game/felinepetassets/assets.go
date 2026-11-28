// Package felinepetassets stages authored six-frame pet animations.
// Versioned original-pets ZIPs keep builds independent of the artist's PC.
package felinepetassets

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
	originalpets "qqtang/build-assets/resource-cache/original-pets"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petassets"
)

//go:embed previous-long-digests.json
var previousDigests []byte

//go:embed previous-long-index.bin
var previousIndex []byte

//go:embed previous-six-digests.json
var previousSixDigests []byte

//go:embed previous-six-index.bin
var previousSixIndex []byte

func retireLongIndex(index []byte) ([]byte, error) {
	if _, err := petassets.MergeIndex(nil, index); err != nil {
		return nil, err
	}
	if len(index) == 0 {
		return nil, nil
	}
	known := map[string][][]byte{}
	for _, prior := range [][]byte{previousIndex, previousSixIndex} {
		for i := 12; i < len(prior); i += 80 {
			key := string(prior[i : i+32])
			known[key] = append(known[key], prior[i:i+80])
		}
	}
	out := append([]byte(nil), index[:12]...)
	for i := 12; i < len(index); i += 80 {
		row := index[i : i+80]
		if old, ok := known[string(row[:32])]; ok {
			matches := false
			for _, candidate := range old {
				matches = matches || bytes.Equal(candidate, row)
			}
			if !matches {
				return nil, fmt.Errorf("changed previous feline HD record")
			}
		} else {
			out = append(out, row...)
		}
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32((len(out)-12)/80))
	return out, nil
}

type Pet struct {
	Name   string `json:"name"`
	Card   uint32 `json:"card"`
	Type   uint32 `json:"type"`
	Growth uint32 `json:"growth"`
	Adult  uint32 `json:"adult"`
}
type Manifest struct {
	Pets           []Pet             `json:"pets"`
	Files          map[string]string `json:"files"`
	resourceGroups map[string]string
}

func OwnedModel(id uint32) bool { return id >= 131 && id <= 140 }
func OwnedCard(id uint32) bool  { return (id >= 28081 && id <= 28084) || id == 28086 }
func digest(b []byte) string    { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func manifest() (Manifest, error) {
	var m Manifest
	b, err := originalpets.Resource("felines", "manifest.json")
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	if len(m.Pets) != 4 || len(m.Files) < 28 {
		return m, fmt.Errorf("invalid feline manifest")
	}
	for i, p := range m.Pets {
		if p.Card != uint32(28081+i) || p.Type != uint32(25916+i) || p.Growth != uint32(131+2*i) || p.Adult != p.Growth+1 {
			return m, fmt.Errorf("invalid feline identity %+v", p)
		}
	}
	var star Manifest
	b, err = originalpets.Resource("starfleece", "manifest.json")
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(b, &star); err != nil {
		return m, err
	}
	if len(star.Pets) != 1 || star.Pets[0] != (Pet{Name: "缀夜星", Card: 28086, Type: 25920, Growth: 139, Adult: 140}) || len(star.Files) < 8 {
		return m, fmt.Errorf("invalid Starfleece manifest")
	}
	m.Pets = append(m.Pets, star.Pets[0])
	m.resourceGroups = make(map[string]string, len(star.Files))
	for name, hash := range star.Files {
		if prior, exists := m.Files[name]; exists && prior != hash {
			return m, fmt.Errorf("conflicting authored pet resource: %s", name)
		}
		m.Files[name] = hash
		m.resourceGroups[name] = "starfleece"
	}
	return m, nil
}

func eachFile(m Manifest, visit func(string, []byte) error) error {
	keys := make([]string, 0, len(m.Files))
	for name := range m.Files {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		group := m.resourceGroups[name]
		if group == "" {
			group = "felines"
		}
		b, err := originalpets.Resource(group, name)
		if err != nil {
			return err
		}
		if digest(b) != m.Files[name] {
			return fmt.Errorf("feline checksum: %s", name)
		}
		if err = visit(name, b); err != nil {
			return err
		}
	}
	return nil
}

func Validate() (Manifest, error) {
	m, err := manifest()
	if err != nil {
		return m, err
	}
	err = eachFile(m, func(path string, b []byte) error {
		if strings.HasSuffix(path, ".img") {
			return itemcatalog.ValidateDIMG(b, strings.HasPrefix(path, "object/"))
		}
		if strings.HasPrefix(path, "feline-index-") {
			_, err := petassets.MergeIndex(nil, b)
			return err
		}
		return nil
	})
	return m, err
}

func config(text string, pets []Pet) (string, error) {
	headers := regexp.MustCompile(`(?im)^[ \t]*\[([^\]\r\n]+)\][ \t]*\r?$`).FindAllStringSubmatchIndex(text, -1)
	owned := map[string]Pet{}
	models := make([]string, 0, 2*len(pets))
	for _, p := range pets {
		owned[fmt.Sprintf("pet%d", p.Type)] = p
		models = append(models, fmt.Sprint(p.Growth), fmt.Sprint(p.Adult))
	}
	seen := map[string]bool{}
	borrowed := regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=[ \t]*0*(?:` + strings.Join(models, "|") + `)[ \t]*\r?$`)
	for i, h := range headers {
		end := len(text)
		if i+1 < len(headers) {
			end = headers[i+1][0]
		}
		name, body := strings.ToLower(strings.TrimSpace(text[h[2]:h[3]])), text[h[1]:end]
		p, ok := owned[name]
		if !ok {
			if strings.HasPrefix(name, "pet") && borrowed.MatchString(body) {
				return "", fmt.Errorf("feline model already used by %s", name)
			}
			continue
		}
		if seen[name] {
			return "", fmt.Errorf("duplicate %s", name)
		}
		seen[name] = true
		if len(regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=`).FindAllString(body, -1)) != 3 {
			return "", fmt.Errorf("invalid growth levels for %s", name)
		}
		for _, pair := range [][2]uint32{{1, 100}, {4, p.Growth}, {7, p.Adult}} {
			if !regexp.MustCompile(fmt.Sprintf(`(?im)^[ \t]*level%d[ \t]*=[ \t]*%d[ \t]*\r?$`, pair[0], pair[1])).MatchString(body) {
				return "", fmt.Errorf("different growth models for %s", name)
			}
		}
	}
	for _, p := range pets {
		if !seen[fmt.Sprintf("pet%d", p.Type)] {
			text = strings.TrimRight(text, "\r\n") + fmt.Sprintf("\r\n\r\n;%s\r\n[Pet%d]\r\nLevel1=100\r\nLevel4=%d\r\nLevel7=%d\r\n", p.Name, p.Type, p.Growth, p.Adult)
		}
	}
	// Refresh the known old species label in clients with this pet installed.
	oldLabel := regexp.MustCompile(`(?im)^([ \t]*[;#][ \t]*)星绒巫灵([ \t]*\r?\n[ \t]*\[Pet25920\][ \t]*\r?$)`)
	if seen["pet25920"] {
		text = oldLabel.ReplaceAllString(text, "${1}"+owned["pet25920"].Name+"${2}")
	}
	return text, nil
}

// Install preflights every collision before writes and never replaces original pets.
func Install(root string) (int, error) {
	m, err := manifest()
	if err != nil {
		return 0, err
	}
	return install(root, m, true)
}

// InstallStarfleece stages only the new pet into an assembled test client.
func InstallStarfleece(root string) (int, error) {
	m, err := manifest()
	if err != nil {
		return 0, err
	}
	files := make(map[string]string, len(m.resourceGroups))
	for name := range m.resourceGroups {
		files[name] = m.Files[name]
	}
	m.Files = files
	m.Pets = m.Pets[len(m.Pets)-1:]
	return install(root, m, false)
}

func install(root string, m Manifest, upgradeFelines bool) (int, error) {
	path := filepath.Join(root, "config", "PetCfg.ini")
	original, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text, err := simplifiedchinese.GBK.NewDecoder().String(string(original))
	if err != nil {
		return 0, err
	}
	text, err = config(text, m.Pets)
	if err != nil {
		return 0, err
	}
	encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil {
		return 0, err
	}
	indexPath := filepath.Join(root, "res", "qqt-hd", "index.bin")
	index, err := os.ReadFile(indexPath)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	previous := map[string]map[string]bool{}
	if upgradeFelines {
		index, err = retireLongIndex(index)
		if err != nil {
			return 0, err
		}
		for _, prior := range [][]byte{previousDigests, previousSixDigests} {
			var values map[string]string
			if err = json.Unmarshal(prior, &values); err != nil {
				return 0, err
			}
			for name, hash := range values {
				if previous[name] == nil {
					previous[name] = map[string]bool{}
				}
				previous[name][hash] = true
			}
		}
	}
	err = eachFile(m, func(rel string, b []byte) error {
		if strings.HasPrefix(rel, "feline-index-") {
			var e error
			index, e = petassets.MergeIndex(index, b)
			return e
		}
		if strings.HasSuffix(rel, ".img") {
			if e := itemcatalog.ValidateDIMG(b, strings.HasPrefix(rel, "object/")); e != nil {
				return e
			}
		}
		old, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil && !bytes.Equal(old, b) && !previous[rel][digest(old)] {
			return fmt.Errorf("feline resource already assigned: %s", rel)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	changed := 0
	write := func(rel string, b []byte) error {
		p := filepath.Join(root, filepath.FromSlash(rel))
		old, e := os.ReadFile(p)
		if e == nil && bytes.Equal(old, b) {
			return nil
		}
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e := os.MkdirAll(filepath.Dir(p), 0755); e != nil {
			return e
		}
		if e := os.WriteFile(p, b, 0644); e != nil {
			return e
		}
		changed++
		return nil
	}
	err = eachFile(m, func(rel string, b []byte) error {
		if strings.HasPrefix(rel, "feline-index-") {
			return nil
		}
		return write(rel, b)
	})
	if err != nil {
		return changed, err
	}
	if err = write("res/qqt-hd/index.bin", index); err != nil {
		return changed, err
	}
	// Remove only obsolete, byte-identical planes from approved previous
	// animation releases, and only when the merged index no longer uses them.
	referenced := map[string]bool{}
	for i := 12; i < len(index); i += 80 {
		referenced[hex.EncodeToString(index[i+48:i+80])] = true
	}
	for rel, expected := range previous {
		if !strings.HasPrefix(rel, "res/qqt-hd/pixels/") || !strings.HasSuffix(rel, ".bin") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(rel, "res/qqt-hd/pixels/"), ".bin")
		if len(name) != 64 || strings.ContainsAny(name, "/\\") || referenced[name] {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		info, e := os.Lstat(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return changed, e
		}
		if !info.Mode().IsRegular() {
			return changed, fmt.Errorf("non-regular obsolete feline plane %s", rel)
		}
		old, e := os.ReadFile(p)
		if e != nil {
			return changed, e
		}
		if expected[digest(old)] {
			if e = os.Remove(p); e != nil {
				return changed, e
			}
			changed++
		}
	}
	err = write("config/PetCfg.ini", encoded)
	return changed, err
}

func CardResource(id uint32) ([]byte, error) {
	if !OwnedCard(id) {
		return nil, fmt.Errorf("not a feline card: %d", id)
	}
	group := "felines"
	if id == 28086 {
		group = "starfleece"
	}
	return originalpets.Resource(group, fmt.Sprintf("res/uiRes/icon/petcard/petcard%d.img", id))
}
