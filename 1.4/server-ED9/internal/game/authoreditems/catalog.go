// Package authoreditems owns the identities and distribution policy of approved art.
package authoreditems

import (
	_ "embed"
	"encoding/json"
)

//go:embed catalog.json
var catalogJSON []byte

type Item struct {
	ID            uint32 `json:"item_id"`
	Category      string `json:"category"`
	ResourceID    uint32 `json:"resource_id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Frames        uint32 `json:"frames"`
	WalkFrames    uint32 `json:"walk_frames,omitempty"`
	Storefront    bool   `json:"storefront,omitempty"`
	ReferenceText bool   `json:"reference_text,omitempty"`
}

func List() []Item {
	var items []Item
	if err := json.Unmarshal(catalogJSON, &items); err != nil {
		panic(err)
	}
	return items
}

var gmOnlyIDs, referenceTextIDs = func() (map[uint32]struct{}, map[uint32]struct{}) {
	gmOnly := make(map[uint32]struct{})
	referenceText := make(map[uint32]struct{})
	for _, item := range List() {
		if !item.Storefront {
			gmOnly[item.ID] = struct{}{}
		}
		if item.ReferenceText {
			referenceText[item.ID] = struct{}{}
		}
	}
	return gmOnly, referenceText
}()

func GMOnly(id uint32) bool {
	_, found := gmOnlyIDs[id]
	return found
}

// UsesReferenceText identifies items whose historical text is for display.
func UsesReferenceText(id uint32) bool {
	_, found := referenceTextIDs[id]
	return found
}

// IsBlastWave identifies the two independent explosion palette items.
func IsBlastWave(id uint32) bool {
	return BlastWavePalette(id) != 0
}

// BlastWavePalette is zero for the original appearance, otherwise the resource palette number.
func BlastWavePalette(id uint32) byte {
	switch id {
	case 34008:
		return 1
	case 34009:
		return 2
	default:
		return 0
	}
}
