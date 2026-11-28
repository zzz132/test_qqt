package authoreditemassets

import (
	"encoding/binary"
	"testing"
)

// The retail namecard renderer switches action by UI location. Registering
// only stand would make the short and expanded displays disappear.
func TestBetaCosmeticsRetailResourceContract(t *testing.T) {
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path                  string
		width, height, frames uint32
	}{
		{"object/bg/bg1002_stand.img", 104, 104, 6},
		{"object/bomb/bomb1004_stand.img", 46, 57, 4},
		{"object/namecard/namecard1001_stand.img", 307, 22, 6},
		{"object/namecard/namecard1001_walk.img", 115, 18, 6},
		{"object/namecard/namecard1001_trigger.img", 133, 43, 6},
	}
	for _, tc := range cases {
		raw := files[tc.path]
		if len(raw) < 40 {
			t.Fatalf("missing %s", tc.path)
		}
		get := func(offset int) uint32 { return binary.LittleEndian.Uint32(raw[offset:]) }
		if get(16) != tc.frames || get(20) != 1 || get(32) != tc.width || get(36) != tc.height {
			t.Fatalf("wrong native contract: %s", tc.path)
		}
	}
}
