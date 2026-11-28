package authoreditemassets

import (
	"encoding/binary"
	"image"
	"testing"

	"qqtang/internal/game/itemcatalog"
)

func TestSingleNobleBubbleRetainsApprovedRetailFrames(t *testing.T) {
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	scene := files["object/bomb/bomb1006_stand.img"]
	if len(scene) != 42104 || binary.LittleEndian.Uint32(scene[16:]) != 4 || binary.LittleEndian.Uint32(scene[20:]) != 1 ||
		binary.LittleEndian.Uint32(scene[32:]) != 46 || binary.LittleEndian.Uint32(scene[36:]) != 57 {
		t.Fatal("single noble scene must be four 46x57 frames")
	}
	want := []image.Rectangle{image.Rect(2, 14, 42, 54), image.Rect(1, 22, 45, 54), image.Rect(2, 14, 42, 54), image.Rect(5, 12, 41, 54)}
	seen := map[string]bool{}
	for i, pos := 0, 40; i < 4; i, pos = i+1, pos+28+46*57*4 {
		if binary.LittleEndian.Uint32(scene[pos+4:]) != 0 || binary.LittleEndian.Uint32(scene[pos+8:]) != 0 {
			t.Fatal("approved scene origin changed")
		}
		frame := append([]byte{}, scene[:40]...)
		binary.LittleEndian.PutUint32(frame[16:], 1)
		frame = append(frame, scene[pos:pos+28+46*57*4]...)
		img, err := itemcatalog.DecodeDIMGFrame(frame)
		if err != nil {
			t.Fatal(err)
		}
		bounds := image.Rectangle{}
		for y := 0; y < 57; y++ {
			for x := 0; x < 46; x++ {
				if img.NRGBAAt(x, y).A > 0 {
					bounds = bounds.Union(image.Rect(x, y, x+1, y+1))
				}
			}
		}
		if bounds != want[i] {
			t.Fatalf("phase %d bounds=%v, want %v", i, bounds, want[i])
		}
		seen[digest(frame)] = true
	}
	if len(seen) != 4 {
		t.Fatal("single/body/noble/clan phases must remain distinct")
	}
	icon := files["res/uiRes/icon/bomb/bomb1006.img"]
	// The 1.4 client ships the yellow-framed backpack icon from cc007c65.
	if len(icon) < 40 || binary.LittleEndian.Uint32(icon[16:]) != 1 || binary.LittleEndian.Uint32(icon[32:]) != 56 || binary.LittleEndian.Uint32(icon[36:]) != 53 ||
		digest(icon) != "1c7e0a13239917267e5268ecb877d560e4ce8ab9f19a1b17261f5ee1ed71b159" {
		t.Fatal("single noble backpack icon differs from the approved 56x53 frame")
	}
}
