// Package petassets installs the reviewed, locally authored Hellfire Dragon.
// Original game/BOSS artwork is not embedded or replaced.
package petassets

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
)

const (
	CardItemID     uint32 = 28079
	PetTypeID      uint32 = 25914
	StarterModelID uint32 = 100 // Original shared 1–3 level pet form.
)

//go:embed previous-digests.json
var previousDigestsJSON []byte

//go:embed previous-growth-adult-digests.json
var previousGrowthAdultDigestsJSON []byte

//go:embed previous-approved-growth-adult-digests.json
var previousApprovedGrowthAdultDigestsJSON []byte

//go:embed previous-large-digests.json
var previousLargeDigestsJSON []byte

//go:embed previous-large-index.bin
var previousLargeIndex []byte

type Manifest struct {
	Files        map[string]string `json:"files"`
	HDUploadKeys int               `json:"hd_upload_keys"`
}

func OwnedModel(id uint32) bool { return id >= 126 && id <= 130 }

func Resource(relative string) ([]byte, error) {
	return originalpets.Resource("hellfire", relative)
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func Validate() (Manifest, error) {
	data, err := Resource("manifest.json")
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, err
	}
	// Six animations, three model portraits, one card and one HD index.
	// Identical portraits share a plane, so the HD count can change between
	// reviewed revisions without allowing missing native resources.
	if manifest.HDUploadKeys < 96 || len(manifest.Files) != 11+manifest.HDUploadKeys {
		return manifest, fmt.Errorf("unexpected custom-pet payload count %d", len(manifest.Files))
	}
	for _, model := range []int{126, 127, 128} {
		for _, action := range []string{"stand", "walk"} {
			if _, ok := manifest.Files[fmt.Sprintf("object/pet/pet%d_%s.img", model, action)]; !ok {
				return manifest, fmt.Errorf("missing custom-pet animation %d %s", model, action)
			}
		}
		if _, ok := manifest.Files[fmt.Sprintf("res/uiRes/icon/pet/pet%d.img", model)]; !ok {
			return manifest, fmt.Errorf("missing custom-pet portrait %d", model)
		}
	}
	if _, ok := manifest.Files["res/uiRes/icon/petcard/petcard28079.img"]; !ok {
		return manifest, fmt.Errorf("missing custom-pet card")
	}
	for relative, expected := range manifest.Files {
		if filepath.IsAbs(relative) || strings.Contains(relative, "..") || strings.ContainsAny(relative, "\\:") {
			return manifest, fmt.Errorf("unsafe custom-pet asset path %q", relative)
		}
		raw, err := Resource(relative)
		if err != nil {
			return manifest, err
		}
		if digest(raw) != expected {
			return manifest, fmt.Errorf("custom-pet checksum mismatch: %s", relative)
		}
		if strings.HasSuffix(relative, ".img") {
			// World animations, like avatar layers, can extend outside their
			// nominal canvas with signed offsets. UI portraits remain strictly
			// contained. Keep the original pet ground anchor at every size.
			if err := itemcatalog.ValidateDIMG(raw, strings.HasPrefix(relative, "object/pet/")); err != nil {
				return manifest, fmt.Errorf("%s: %w", relative, err)
			}
		}
	}
	return manifest, nil
}

// Install adds new owned model IDs and merges HD uploads into the current
// index. Unknown model/config collisions are reported before writing anything.
func Install(clientRoot string) (int, error) {
	manifest, err := Validate()
	if err != nil {
		return 0, err
	}
	var previousDigests map[string]string
	if err := json.Unmarshal(previousDigestsJSON, &previousDigests); err != nil {
		return 0, err
	}
	var previousGrowthAdultDigests map[string]string
	if err := json.Unmarshal(previousGrowthAdultDigestsJSON, &previousGrowthAdultDigests); err != nil {
		return 0, err
	}
	var previousApprovedGrowthAdultDigests map[string]string
	if err := json.Unmarshal(previousApprovedGrowthAdultDigestsJSON, &previousApprovedGrowthAdultDigests); err != nil {
		return 0, err
	}
	var previousLargeDigests map[string]string
	if err := json.Unmarshal(previousLargeDigestsJSON, &previousLargeDigests); err != nil {
		return 0, err
	}
	configPath := filepath.Join(clientRoot, "config", "PetCfg.ini")
	config, err := os.ReadFile(configPath)
	if err != nil {
		return 0, err
	}
	text, err := simplifiedchinese.GBK.NewDecoder().String(string(config))
	if err != nil {
		return 0, err
	}
	text, err = prepareDragonConfig(text)
	if err != nil {
		return 0, err
	}
	encoded, err := simplifiedchinese.GBK.NewEncoder().String(text)
	if err != nil {
		return 0, err
	}
	config = []byte(encoded)
	indexPath := filepath.Join(clientRoot, "res", "qqt-hd", "index.bin")
	existingIndex, err := os.ReadFile(indexPath)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	ownedIndex, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		return 0, err
	}
	filteredIndex, err := withoutPreviousLargeIndex(existingIndex)
	if err != nil {
		return 0, err
	}
	merged, err := MergeIndex(filteredIndex, ownedIndex)
	if err != nil {
		return 0, err
	}
	staged := make(map[string][]byte, len(manifest.Files)+1)
	staged["config/PetCfg.ini"] = config
	staged["res/qqt-hd/index.bin"] = merged
	for relative, expected := range manifest.Files {
		if relative == "res/qqt-hd/index.bin" {
			continue
		}
		raw, err := Resource(relative)
		if err != nil {
			return 0, err
		}
		prior, err := os.ReadFile(filepath.Join(clientRoot, filepath.FromSlash(relative)))
		if err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		if err == nil && digest(prior) != expected {
			oldDigest := digest(prior)
			if previousDigests[relative] != oldDigest && previousGrowthAdultDigests[relative] != oldDigest && previousApprovedGrowthAdultDigests[relative] != oldDigest && previousLargeDigests[relative] != oldDigest {
				return 0, fmt.Errorf("custom-pet asset path is already assigned: %s", relative)
			}
			// Upgrade only reviewed authored revisions. Keep their native
			// images for rollback before installing the new size or artwork.
			backupRelative := "res/qqt-pet-backups/" + oldDigest + ".img"
			backup, readErr := os.ReadFile(filepath.Join(clientRoot, filepath.FromSlash(backupRelative)))
			if readErr != nil && !os.IsNotExist(readErr) {
				return 0, readErr
			}
			if readErr == nil && !bytes.Equal(backup, prior) {
				return 0, fmt.Errorf("custom-pet rollback path is already assigned: %s", backupRelative)
			}
			staged[backupRelative] = prior
		}
		staged[relative] = raw
	}
	paths := make([]string, 0, len(staged))
	for relative := range staged {
		paths = append(paths, relative)
	}
	sort.Slice(paths, func(i, j int) bool {
		leftBackup := strings.HasPrefix(paths[i], "res/qqt-pet-backups/")
		rightBackup := strings.HasPrefix(paths[j], "res/qqt-pet-backups/")
		if leftBackup != rightBackup {
			return leftBackup
		}
		return paths[i] < paths[j]
	})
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

// Validate every type/model claim before staging any resource. A later
// duplicate section or borrowed model can otherwise change the effective
// native mapping while the first section still looks like our known version.
func prepareDragonConfig(text string) (string, error) {
	headers := regexp.MustCompile(`(?im)^[ \t]*\[([^\]\r\n]+)\][ \t]*\r?$`).FindAllStringSubmatchIndex(text, -1)
	start, end, count := 0, 0, 0
	borrowedModel := regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=[ \t]*(126|127|128)[ \t]*\r?$`)
	for index, header := range headers {
		sectionEnd := len(text)
		if index+1 < len(headers) {
			sectionEnd = headers[index+1][0]
		}
		name := strings.ToLower(text[header[2]:header[3]])
		body := text[header[1]:sectionEnd]
		if name == "pet25914" {
			start, end, count = header[1], sectionEnd, count+1
		} else if strings.HasPrefix(name, "pet") && borrowedModel.MatchString(body) {
			return "", fmt.Errorf("dragon model 126/127/128 is already used by %s", name)
		}
	}
	if count > 1 {
		return "", fmt.Errorf("duplicate Pet25914 sections")
	}
	if count == 0 {
		return strings.TrimRight(text, "\r\n") + "\r\n\r\n;地狱火龙\r\n[Pet25914]\r\nLevel1=100\r\nLevel4=127\r\nLevel7=128\r\n", nil
	}
	section := text[start:end]
	if len(regexp.MustCompile(`(?im)^[ \t]*level\d+[ \t]*=`).FindAllStringIndex(section, -1)) != 3 {
		return "", fmt.Errorf("Pet25914 has duplicate or unexpected growth levels")
	}
	for _, level := range []struct {
		level  int
		models string
	}{{1, "(?:100|126)"}, {4, "127"}, {7, "128"}} {
		pattern := regexp.MustCompile(fmt.Sprintf(`(?im)^[ \t]*level%d[ \t]*=[ \t]*%s[ \t]*\r?$`, level.level, level.models))
		if !pattern.MatchString(section) {
			return "", fmt.Errorf("Pet25914 already uses different growth models")
		}
	}
	// Preserve all unrelated bytes, including indentation and CRLF, when
	// upgrading the known original Level1=126 candidate to shared model100.
	starter := regexp.MustCompile(`(?im)^([ \t]*level1[ \t]*=[ \t]*)(?:100|126)([ \t]*\r?)$`)
	updated := starter.ReplaceAllString(section, "${1}100${2}")
	return text[:start] + updated + text[end:], nil
}

// MergeIndex retains every existing UI plane. The same source plane cannot
// silently acquire a different HD interpretation when installing the pet.
func MergeIndex(existing, added []byte) ([]byte, error) {
	records := map[string][]byte{}
	for _, data := range [][]byte{existing, added} {
		if len(data) == 0 {
			continue
		}
		if len(data) < 12 || string(data[:8]) != "QQTHDIM1" {
			return nil, fmt.Errorf("invalid existing HD index header")
		}
		count := int(binary.LittleEndian.Uint32(data[8:12]))
		if count > 20000 || len(data) != 12+count*80 {
			return nil, fmt.Errorf("invalid HD index record count")
		}
		seen := map[string]bool{}
		for offset := 12; offset < len(data); offset += 80 {
			record := data[offset : offset+80]
			key := string(record[:32])
			if seen[key] {
				return nil, fmt.Errorf("duplicate HD index source key")
			}
			seen[key] = true
			lw, lh, w, h := binary.LittleEndian.Uint32(record[32:36]), binary.LittleEndian.Uint32(record[36:40]), binary.LittleEndian.Uint32(record[40:44]), binary.LittleEndian.Uint32(record[44:48])
			if lw == 0 || lh == 0 || w != lw*2 || h != lh*2 || w > 8192 || h > 8192 {
				return nil, fmt.Errorf("invalid HD index dimensions")
			}
			if prior, exists := records[key]; exists && !bytes.Equal(prior, record) {
				return nil, fmt.Errorf("conflicting existing HD plane")
			}
			records[key] = record
		}
	}
	if len(records) > 20000 {
		return nil, fmt.Errorf("combined HD index exceeds native capacity")
	}
	keys := make([]string, 0, len(records))
	for key := range records {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := append([]byte("QQTHDIM1"), make([]byte, 4)...)
	binary.LittleEndian.PutUint32(result[8:12], uint32(len(keys)))
	for _, key := range keys {
		result = append(result, records[key]...)
	}
	return result, nil
}

// Remove exact superseded fire-dragon records before merging the current
// source planes. Unchanged young/icon records are reintroduced identically.
func withoutPreviousLargeIndex(existing []byte) ([]byte, error) {
	if len(existing) == 0 {
		return nil, nil
	}
	if _, err := MergeIndex(nil, existing); err != nil {
		return nil, err
	}
	known := map[string][]byte{}
	for p := 12; p < len(previousLargeIndex); p += 80 {
		known[string(previousLargeIndex[p:p+32])] = previousLargeIndex[p : p+80]
	}
	out := append([]byte{}, existing[:12]...)
	for p := 12; p < len(existing); p += 80 {
		rec := existing[p : p+80]
		if prior, ok := known[string(rec[:32])]; ok {
			if !bytes.Equal(prior, rec) {
				return nil, fmt.Errorf("previous fire dragon HD record changed")
			}
			continue
		}
		out = append(out, rec...)
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32((len(out)-12)/80))
	return out, nil
}
