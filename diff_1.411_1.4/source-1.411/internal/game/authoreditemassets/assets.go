// Package authoreditemassets installs the approved authored items.
package authoreditemassets

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	authoreditempacks "qqtang/build-assets/resource-cache/item-zips"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petassets"
)

//go:embed manifest.json
var manifestJSON []byte

type Pack struct {
	ItemID       uint32            `json:"item_id"`
	Archive      string            `json:"archive"`
	SHA256       string            `json:"sha256"`
	Files        map[string]string `json:"files"`
	NativeModels bool              `json:"native_models,omitempty"` // Only the icons require HD planes.
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Resources verifies every embedded archive, native image and HD mapping before
// exposing a combined install plan. FilePath.ini is for the standard restorer;
// its HD index fragments are merged here rather than replacing the base index.
func Resources() (map[string][]byte, error) {
	var packs []Pack
	if err := json.Unmarshal(manifestJSON, &packs); err != nil {
		return nil, err
	}
	items := authoreditems.List()
	if len(packs) != len(items) {
		return nil, fmt.Errorf("authored item pack count")
	}
	result := map[string][]byte{}
	var index []byte
	for i, pack := range packs {
		item := items[i]
		if pack.ItemID != item.ID || pack.Archive != fmt.Sprintf("%s/%s%d.zip", item.Category, item.Category, item.ResourceID) {
			return nil, fmt.Errorf("authored item identity mismatch")
		}
		modelDir := "object/" + item.Category + "/"
		directional := false
		switch item.Category {
		case "cap", "thadorn", "hair", "eye", "mouth", "fpack", "npack", "cladorn":
			directional = true
		}
		if directional {
			stem := fmt.Sprintf("%s%d", item.Category, item.ResourceID)
			for _, name := range []string{
				modelDir + stem + "_stand.img",
				modelDir + stem + "_walk.img",
				"res/uiRes/icon/" + item.Category + "/" + stem + ".img",
			} {
				if pack.Files[name] == "" {
					return nil, fmt.Errorf("missing equipment asset: %s", name)
				}
			}
		}
		data, err := authoreditempacks.Files.ReadFile(pack.Archive)
		if err != nil {
			return nil, err
		}
		if digest(data) != pack.SHA256 {
			return nil, fmt.Errorf("authored archive checksum: %s", pack.Archive)
		}
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		found := map[string]bool{}
		var fragment []byte
		for _, file := range reader.File {
			if file.Name == "payload/FilePath.ini" {
				continue
			}
			name := strings.TrimPrefix(file.Name, "payload/")
			if name == file.Name || strings.Contains(name, "..") || strings.ContainsAny(name, "\\:") || strings.HasPrefix(name, "/") || pack.Files[name] == "" || found[name] {
				return nil, fmt.Errorf("unexpected authored file: %s", file.Name)
			}
			found[name] = true
			r, err := file.Open()
			if err != nil {
				return nil, err
			}
			raw, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				return nil, err
			}
			if digest(raw) != pack.Files[name] {
				return nil, fmt.Errorf("authored file checksum: %s", name)
			}
			if name == "HDIndex.bin" {
				fragment = raw
				continue
			}
			if strings.HasSuffix(name, ".img") {
				// Character layers keep all four directions and native offsets.
				// Scene bubbles use their frame union, while UI icons keep strict canvases.
				directionalModel := directional && strings.HasPrefix(name, modelDir)
				if directionalModel {
					err = itemcatalog.ValidateDIMGDirections(raw, 4)
				} else {
					err = itemcatalog.ValidateDIMG(raw, strings.HasPrefix(name, "object/bomb/") || strings.HasPrefix(name, "object/flame/"))
				}
				if err != nil {
					return nil, fmt.Errorf("%s: %w", name, err)
				}
				want := uint32(1)
				if strings.HasPrefix(name, "object/") {
					want = item.Frames
				}
				if item.Category == "blastwave" {
					want = 1
					if strings.HasPrefix(name, "object/flame/") {
						want = item.Frames
						last := 100 + int(item.ResourceID)*10
						if name == fmt.Sprintf("object/flame/flame%d_stand.img", last) {
							want = 9
						}
					}
				}
				if directionalModel && strings.HasSuffix(name, "_walk.img") {
					want = 24
					if item.WalkFrames != 0 {
						want = item.WalkFrames
					}
				}
				if binary.LittleEndian.Uint32(raw[16:20]) != want {
					return nil, fmt.Errorf("authored frame count: %s", name)
				}
			}
			if prior, ok := result[name]; ok && !bytes.Equal(prior, raw) {
				return nil, fmt.Errorf("authored shared file collision: %s", name)
			}
			result[name] = raw
		}
		if len(found) != len(pack.Files) || len(fragment) == 0 {
			return nil, fmt.Errorf("incomplete authored archive: %s", pack.Archive)
		}
		index, err = petassets.MergeIndex(index, fragment)
		if err != nil {
			return nil, err
		}
	}
	for p := 12; p < len(index); p += 80 {
		row := index[p : p+80]
		d := hex.EncodeToString(row[48:80])
		plane := result["res/qqt-hd/pixels/"+d+".bin"]
		w, h := binary.LittleEndian.Uint32(row[40:44]), binary.LittleEndian.Uint32(row[44:48])
		if len(plane) != 16+int(w*h*4) || string(plane[:8]) != "QTHDPIX1" || binary.LittleEndian.Uint32(plane[8:12]) != w || binary.LittleEndian.Uint32(plane[12:16]) != h || digest(plane) != d {
			return nil, fmt.Errorf("authored HD plane mismatch: %s", d)
		}
	}
	result["res/qqt-hd/index.bin"] = index
	return result, nil
}

// Install rejects unknown collisions before writing, and is idempotent. Existing
// UI/pet HD records survive both initial staging and a later base-index refresh.
func Install(root string) (int, error) {
	files, err := Resources()
	if err != nil {
		return 0, err
	}
	paths := make([]string, 0, len(files))
	for name, raw := range files {
		prior, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if e != nil && !os.IsNotExist(e) {
			return 0, e
		}
		if name == "res/qqt-hd/index.bin" {
			raw, err = petassets.MergeIndex(prior, raw)
			if err != nil {
				return 0, err
			}
			raw = withoutPreviousStarfleeceHD(raw)
		} else if e == nil && !bytes.Equal(prior, raw) &&
			!isTigerBubbleLayoutUpgrade(name, prior, raw) && !isYunjinIconUpgrade(name, prior) &&
			!isStarfleeceStarUpgrade(name, prior) {
			return 0, fmt.Errorf("authored item collision: %s", name)
		}
		files[name] = raw
		paths = append(paths, name)
	}
	sort.Strings(paths)
	changed := 0
	for _, name := range paths {
		dest := filepath.Join(root, filepath.FromSlash(name))
		raw := files[name]
		if prior, e := os.ReadFile(dest); e == nil && bytes.Equal(prior, raw) {
			continue
		}
		if err = os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return changed, err
		}
		if err = os.WriteFile(dest, raw, 0644); err != nil {
			return changed, err
		}
		changed++
	}
	removed, err := removePreviousStarfleecePlanes(root, files["res/qqt-hd/index.bin"])
	return changed + removed, err
}

// Migrate only known tiger scene revisions to the approved filled-shadow
// model. Unknown art and unrelated resources still conflict.
func isTigerBubbleLayoutUpgrade(name string, prior, next []byte) bool {
	type migration struct {
		previous [2]string
		next     string
	}
	allowed := map[string]migration{
		"object/bomb/bomb1500_stand.img": {
			[2]string{"4a2c48ebfc88addcd8430a8496d64a63cf3d76415fd80736fff4e2996694b22e", "d041b9cbd9bb7db0967f3e35ef1568f9fe6f8e2c127b7313ba091dcffcc2b0b9"},
			"a38867953e0afe56dd5955541d0455c78c78d5fab8e6e81ac8ade672112e6bcd",
		},
		"object/bomb/bomb1501_stand.img": {
			[2]string{"20984dd13e719af2394e84b1f393289ca2a76640254d7c2ecd0aa21a66a77587", "82acd46715cb496cecec0688afd9fe4f3449ebc39e1b28df1d6c949944fe78ce"},
			"2a8e7a4ca87b7a6f57f45410b839d95e57ba3a6f8ad64d66ef2ce66af6b54da1",
		},
	}
	rule, ok := allowed[name]
	if !ok || digest(next) != rule.next {
		return false
	}
	previous := digest(prior)
	return previous == rule.previous[0] || previous == rule.previous[1]
}

// The replacement is already checked by Resources against the current manifest.
// Accept only the six icons shipped in the initial Yunjin release as predecessors.
func isYunjinIconUpgrade(name string, prior []byte) bool {
	previous := map[string]string{
		"res/uiRes/icon/bg/bg1600.img":             "80092fe8bbfc810de4940ba09b694d6a88ef085c81844b951600222cc572083a",
		"res/uiRes/icon/bg/bg1601.img":             "7841738ae050496ee1672e5ee632648681e8179d509bc60974340a577a936425",
		"res/uiRes/icon/bomb/bomb1600.img":         "5bdd63095a4c9c6fdbc5c462603a2754488dd7834635144b41bd230a004de67a",
		"res/uiRes/icon/bomb/bomb1601.img":         "66226b14f9c0963028291a22c04e3ddaa1d1d553a4fe98761f771a41f661defb",
		"res/uiRes/icon/namecard/namecard1600.img": "ca05ebf64454a849db9ad2000b48ae7ef58a9f25fa3b607921c37108976736df",
		"res/uiRes/icon/namecard/namecard1601.img": "fe805b977ecf958851deef6f0fcc5dd52b443e39b1622cb5f11ee3ae673a104f",
	}
	sha, ok := previous[name]
	return ok && digest(prior) == sha
}
