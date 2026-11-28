// Package camelpetassets installs the reviewed QQTang-style desert camel.
// The original shared model100 and every other pet resource are retained.
package camelpetassets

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

const (
	CardItemID uint32 = 28080
	PetTypeID  uint32 = 25915
)

//go:embed previous-digests.json
var previousDigestsJSON []byte

//go:embed previous-index.bin
var previousIndex []byte

//go:embed previous-stable-digests.json
var previousStableDigestsJSON []byte

//go:embed previous-stable-index.bin
var previousStableIndex []byte

//go:embed previous-enlarged-digests.json
var previousEnlargedDigestsJSON []byte

//go:embed previous-enlarged-index.bin
var previousEnlargedIndex []byte

type Manifest struct {
	Files        map[string]string `json:"files"`
	HDUploadKeys int               `json:"hd_upload_keys"`
	CardItemID   uint32            `json:"card_item_id"`
	PetTypeID    uint32            `json:"pet_type_id"`
	ModelIDs     []uint32          `json:"model_ids"`
}

func Resource(relative string) ([]byte, error) {
	return originalpets.Resource("camel", relative)
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func Validate() (Manifest, error) {
	raw, err := Resource("manifest.json")
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.CardItemID != CardItemID || m.PetTypeID != PetTypeID ||
		len(m.ModelIDs) != 3 || m.ModelIDs[0] != 100 || m.ModelIDs[1] != 129 || m.ModelIDs[2] != 130 ||
		m.HDUploadKeys < 24 || m.HDUploadKeys > 98 || len(m.Files) != 8+m.HDUploadKeys {
		return m, fmt.Errorf("invalid desert camel payload manifest")
	}
	required := []string{"res/uiRes/icon/petcard/petcard28080.img", "res/qqt-hd/index.bin"}
	for _, model := range []uint32{129, 130} {
		for _, action := range []string{"stand", "walk"} {
			required = append(required, fmt.Sprintf("object/pet/pet%d_%s.img", model, action))
		}
		required = append(required, fmt.Sprintf("res/uiRes/icon/pet/pet%d.img", model))
	}
	for _, path := range required {
		if _, ok := m.Files[path]; !ok {
			return m, fmt.Errorf("missing camel resource %s", path)
		}
	}
	for path, expected := range m.Files {
		if filepath.IsAbs(path) || strings.Contains(path, "..") || strings.ContainsAny(path, "\\:") {
			return m, fmt.Errorf("unsafe camel resource path %q", path)
		}
		raw, err := Resource(path)
		if err != nil {
			return m, err
		}
		if digest(raw) != expected {
			return m, fmt.Errorf("camel resource checksum mismatch: %s", path)
		}
		if strings.HasSuffix(path, ".img") {
			// World animation frames use signed offsets beyond the nominal
			// canvas; inventory portraits must remain inside their UI canvas.
			if err := itemcatalog.ValidateDIMG(raw, strings.HasPrefix(path, "object/pet/")); err != nil {
				return m, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	index, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		return m, err
	}
	if _, err := petassets.MergeIndex(nil, index); err != nil {
		return m, err
	}
	return m, nil
}

// Install preflights the new species, owned paths and HD index before writing.
// Identical repeat installations do nothing; unknown collisions are rejected.
func Install(clientRoot string) (int, error) {
	m, err := Validate()
	if err != nil {
		return 0, err
	}
	configPath := filepath.Join(clientRoot, "config", "PetCfg.ini")
	original, err := os.ReadFile(configPath)
	if err != nil {
		return 0, err
	}
	text, err := simplifiedchinese.GBK.NewDecoder().String(string(original))
	if err != nil {
		return 0, err
	}
	headers := regexp.MustCompile(`(?im)^[ \t]*\[([^\]\r\n]+)\][ \t]*\r?$`).FindAllStringSubmatchIndex(text, -1)
	// Like the catalog parser, allow indentation but keep each value on its key's line.
	borrowedModel := regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=[ \t]*(129|130)[ \t]*\r?$`)
	section, count := "", 0
	for index, header := range headers {
		end := len(text)
		if index+1 < len(headers) {
			end = headers[index+1][0]
		}
		name := strings.ToLower(strings.TrimSpace(text[header[2]:header[3]]))
		body := text[header[1]:end]
		if name == "pet25915" {
			section, count = body, count+1
		} else if strings.HasPrefix(name, "pet") && borrowedModel.MatchString(body) {
			return 0, fmt.Errorf("camel model 129/130 is already used by %s", name)
		}
	}
	if count > 1 {
		return 0, fmt.Errorf("duplicate Pet25915 sections")
	}
	if count == 0 {
		text = strings.TrimRight(text, "\r\n") + "\r\n\r\n;沙漠乔驼\r\n[Pet25915]\r\nLevel1=100\r\nLevel4=129\r\nLevel7=130\r\n"
	} else {
		if len(regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=`).FindAllStringIndex(section, -1)) != 3 {
			return 0, fmt.Errorf("Pet25915 already uses different growth models")
		}
		for _, stage := range []struct{ level, model int }{{1, 100}, {4, 129}, {7, 130}} {
			p := regexp.MustCompile(fmt.Sprintf(`(?im)^[ \t]*level%d[ \t]*=[ \t]*%d[ \t]*\r?$`, stage.level, stage.model))
			if !p.MatchString(section) {
				return 0, fmt.Errorf("Pet25915 already uses different growth models")
			}
		}
	}
	encoded, err := simplifiedchinese.GBK.NewEncoder().String(text)
	if err != nil {
		return 0, err
	}
	staged := map[string][]byte{"config/PetCfg.ini": []byte(encoded)}
	owned, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		return 0, err
	}
	existing, err := os.ReadFile(filepath.Join(clientRoot, "res", "qqt-hd", "index.bin"))
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	// Known previous camel art is replaceable; unknown collisions remain errors.
	var previousDigests map[string]string
	if err := json.Unmarshal(previousDigestsJSON, &previousDigests); err != nil {
		return 0, err
	}
	var previousStableDigests map[string]string
	if err := json.Unmarshal(previousStableDigestsJSON, &previousStableDigests); err != nil {
		return 0, err
	}
	var previousEnlargedDigests map[string]string
	if err := json.Unmarshal(previousEnlargedDigestsJSON, &previousEnlargedDigests); err != nil {
		return 0, err
	}
	filtered, err := withoutPreviousCamelIndex(existing)
	if err != nil {
		return 0, err
	}
	merged, err := petassets.MergeIndex(filtered, owned)
	if err != nil {
		return 0, err
	}
	staged["res/qqt-hd/index.bin"] = merged
	for path, expected := range m.Files {
		if path == "res/qqt-hd/index.bin" {
			continue
		}
		raw, err := Resource(path)
		if err != nil {
			return 0, err
		}
		prior, err := os.ReadFile(filepath.Join(clientRoot, filepath.FromSlash(path)))
		if err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		if err == nil && digest(prior) != expected && previousDigests[path] != digest(prior) && previousStableDigests[path] != digest(prior) && previousEnlargedDigests[path] != digest(prior) {
			return 0, fmt.Errorf("camel asset path is already assigned: %s", path)
		}
		staged[path] = raw
	}
	paths := make([]string, 0, len(staged))
	for path := range staged {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	changed := 0
	for _, relative := range paths {
		path := filepath.Join(clientRoot, filepath.FromSlash(relative))
		if prior, err := os.ReadFile(path); err == nil && bytes.Equal(prior, staged[relative]) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return changed, err
		}
		if err := os.WriteFile(path, staged[relative], 0644); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// Retire only exact records from the shipped previous camel payload. This
// keeps the installed HD index an exact union rather than retaining dead keys
// that the release verifier correctly rejects. Do not remove another pet/UI.
func withoutPreviousCamelIndex(existing []byte) ([]byte, error) {
	if len(existing) == 0 {
		return nil, nil
	}
	if _, err := petassets.MergeIndex(nil, existing); err != nil {
		return nil, err
	}
	prior := make(map[string][]byte)
	for _, knownIndex := range [][]byte{previousIndex, previousStableIndex, previousEnlargedIndex} {
		for off := 12; off < len(knownIndex); off += 80 {
			key, record := string(knownIndex[off:off+32]), knownIndex[off:off+80]
			if seen, ok := prior[key]; ok && !bytes.Equal(seen, record) {
				return nil, fmt.Errorf("conflicting historical camel index")
			}
			prior[key] = record
		}
	}
	out := append([]byte{}, existing[:12]...)
	for off := 12; off < len(existing); off += 80 {
		record := existing[off : off+80]
		old, known := prior[string(record[:32])]
		if known {
			if !bytes.Equal(record, old) {
				return nil, fmt.Errorf("previous camel HD record changed")
			}
			continue
		}
		out = append(out, record...)
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32((len(out)-12)/80))
	return out, nil
}
