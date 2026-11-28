// Package petcardassets installs the reviewed front portraits without sampling
// the first direction of a pet's world animation. Build inputs are reproducible
// with scripts/preview-pet-front-icons.py --resource-output.
package petcardassets

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"sync"

	"qqtang/internal/game/itemcatalog"
)

//go:embed resources.zip
var archive []byte

//go:embed catalog.json
var catalog []byte

var once sync.Once
var icons map[uint32][]byte
var loadErr error

const firstCardID, lastCardID = 28001, 28085
const cardCount = lastCardID - firstCardID + 1

func load() {
	var manifest struct {
		SchemaVersion int    `json:"schema_version"`
		ArchiveSHA256 string `json:"archive_sha256"`
		Rows          []struct {
			ID     uint32 `json:"card_item_id"`
			SHA256 string `json:"resource_sha256"`
		} `json:"rows"`
	}
	if loadErr = json.Unmarshal(catalog, &manifest); loadErr != nil {
		return
	}
	sum := sha256.Sum256(archive)
	if manifest.SchemaVersion != 1 || len(manifest.Rows) != cardCount || hex.EncodeToString(sum[:]) != manifest.ArchiveSHA256 {
		loadErr = fmt.Errorf("invalid approved pet card catalog or archive checksum")
		return
	}
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		loadErr = err
		return
	}
	if len(z.File) != cardCount {
		loadErr = fmt.Errorf("expected %d approved card resources", cardCount)
		return
	}
	icons = make(map[uint32][]byte, cardCount)
	for _, row := range manifest.Rows {
		if row.ID < firstCardID || row.ID > lastCardID || icons[row.ID] != nil {
			loadErr = fmt.Errorf("invalid/duplicate pet card %d", row.ID)
			return
		}
		f, err := z.Open(fmt.Sprintf("petcard%d.img", row.ID))
		if err != nil {
			loadErr = err
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, 64<<10))
		f.Close()
		if err != nil {
			loadErr = err
			return
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != row.SHA256 {
			loadErr = fmt.Errorf("pet card %d checksum mismatch", row.ID)
			return
		}
		if err := validate(data); err != nil {
			loadErr = fmt.Errorf("pet card %d: %w", row.ID, err)
			return
		}
		icons[row.ID] = data
	}
}

func validate(data []byte) error {
	im, err := itemcatalog.DecodeDIMG(data)
	if err != nil {
		return err
	}
	if im.Bounds().Dx() != 56 || im.Bounds().Dy() != 56 {
		return fmt.Errorf("expected 56x56 transparent icon canvas")
	}
	visible := false
	for y := 0; y < 56; y++ {
		for x := 0; x < 56; x++ {
			if color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA).A == 0 {
				continue
			}
			visible = true
			if x < 6 || x >= 50 || y < 8 || y >= 50 {
				return fmt.Errorf("visible pixel %d,%d exceeds inner frame", x, y)
			}
		}
	}
	if !visible {
		return fmt.Errorf("empty pet card")
	}
	return nil
}

// Resource returns a copy so callers cannot mutate the verified cache.
func Resource(id uint32) ([]byte, error) {
	once.Do(load)
	if loadErr != nil {
		return nil, loadErr
	}
	data, ok := icons[id]
	if !ok {
		return nil, fmt.Errorf("unknown approved pet card %d", id)
	}
	return bytes.Clone(data), nil
}

// Install writes ID-based images and original 1..46 resource aliases. Aliases
// keep historical inventory and commodity definitions on the same reviewed art.
func Install(root string, check bool) error {
	if root == "" {
		return fmt.Errorf("client-root is required")
	}
	if stat, err := os.Stat(root); err != nil || !stat.IsDir() {
		return fmt.Errorf("client-root is not an existing directory: %s", root)
	}
	once.Do(load)
	if loadErr != nil {
		return loadErr
	}
	for id := uint32(firstCardID); id <= lastCardID; id++ {
		aliases := []uint32{id}
		if id <= 28046 {
			aliases = append(aliases, id-28000)
		}
		for _, resource := range aliases {
			path := filepath.Join(root, "res", "uiRes", "icon", "petcard", fmt.Sprintf("petcard%d.img", resource))
			data := icons[id]
			if check {
				current, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if !bytes.Equal(current, data) {
					return fmt.Errorf("pet card %d differs from approved front art", resource)
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				return err
			}
			if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
				continue
			}
			if err := os.WriteFile(path, data, 0644); err != nil {
				return err
			}
		}
	}
	return nil
}
