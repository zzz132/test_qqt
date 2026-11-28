package authoreditemassets

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestTigerBubblesUseRetailPlacementCanvas(t *testing.T) {
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1500, 1501} {
		raw := files[fmt.Sprintf("object/bomb/bomb%d_stand.img", id)]
		if len(raw) < 40 {
			t.Fatalf("missing tiger bubble %d", id)
		}
		u := func(p int) uint32 { return binary.LittleEndian.Uint32(raw[p : p+4]) }
		if u(16) != 4 || u(24) != 0 || u(28) != 0 || u(32) != 46 || u(36) != 57 {
			t.Fatalf("bubble %d must use the retail four-frame 46x57 origin", id)
		}
		p := 40
		var bodyHeights [4]int
		for f := 0; f < 4; f++ {
			if u(p+4) != 0 || u(p+8) != 0 || u(p+12) != 8 || u(p+16) != 46 || u(p+20) != 57 || u(p+24) != 184 {
				t.Fatalf("bubble %d frame %d layout", id, f)
			}
			minX, minY, maxX, bottom := 46, 57, -1, -1
			for y := 0; y < 57; y++ {
				for x := 0; x < 46; x++ {
					// The retail shadow has alpha 183. Measure the opaque body
					// separately so its footprint cannot hide a misplaced body.
					if raw[p+28+(y*46+x)*4+3] >= 220 {
						if y < minY {
							minY = y
						}
						if x < minX {
							minX = x
						}
						if x > maxX {
							maxX = x
						}
						if y > bottom {
							bottom = y
						}
					}
				}
			}
			// Include the right edge of the last solid pixel, as in image bounds.
			center2 := minX + maxX + 1
			bodyHeights[f] = bottom - minY + 1
			// Shadow compositing can lift the alpha of one soft body-edge
			// pixel. Retain the reviewed retail baseline tolerance.
			if center2 < 43 || center2 > 49 || bottom < 47 || bottom > 50 || maxX-minX+1 < 38 || bodyHeights[f] < 31 {
				t.Fatalf("bubble %d frame %d solid center=%g bottom=%d", id, f, float64(center2)/2, bottom+1)
			}
			// Matching canvases alone did not prevent the HD artwork from
			// looking smaller. Compare its actual solid edges at 2x scale.
			header := append([]byte("QQTHDS01"), make([]byte, 12)...)
			binary.LittleEndian.PutUint32(header[8:], 8)
			binary.LittleEndian.PutUint32(header[12:], 46)
			binary.LittleEndian.PutUint32(header[16:], 57)
			key := sha256.Sum256(append(header, raw[p+28:p+28+46*57*4]...))
			index := files["res/qqt-hd/index.bin"]
			var hd []byte
			for q := 12; q < len(index); q += 80 {
				if bytes.Equal(index[q:q+32], key[:]) {
					hd = files["res/qqt-hd/pixels/"+hex.EncodeToString(index[q+48:q+80])+".bin"]
					break
				}
			}
			if len(hd) != 16+92*114*4 {
				t.Fatalf("bubble %d frame %d HD canvas", id, f)
			}
			hx, hy, hr, hb := 92, 114, -1, -1
			for y := 0; y < 114; y++ {
				for x := 0; x < 92; x++ {
					if hd[16+(y*92+x)*4+3] < 220 {
						continue
					}
					if x < hx {
						hx = x
					}
					if y < hy {
						hy = y
					}
					if x > hr {
						hr = x
					}
					if y > hb {
						hb = y
					}
				}
			}
			for edge, pair := range [][2]int{{hx, minX * 2}, {hy, minY * 2}, {hr + 1, (maxX + 1) * 2}, {hb + 1, (bottom + 1) * 2}} {
				if delta := pair[0] - pair[1]; delta < -3 || delta > 3 {
					t.Fatalf("bubble %d frame %d native/HD edge %d drift: %v", id, f, edge, pair)
				}
			}
			// Reference footprint includes the reconstructed hidden interior.
			// Both render paths must cover it, including the old gap areas.
			shadowFile, err := os.Open(filepath.Join("..", "..", "..", "assets", "cosmetic-layout", "tiger-retail-shadow", fmt.Sprintf("frame_%03d.png", f)))
			if err != nil {
				t.Fatal(err)
			}
			shadow, err := png.Decode(shadowFile)
			shadowFile.Close()
			if err != nil {
				t.Fatal(err)
			}
			for y := 0; y < 57; y++ {
				for x := 0; x < 46; x++ {
					_, _, _, alpha := shadow.At(x, y).RGBA()
					if alpha == 0 {
						continue
					}
					if raw[p+28+(y*46+x)*4+3] < byte(alpha>>8) {
						t.Fatalf("bubble %d frame %d native shadow hole at %d,%d", id, f, x, y)
					}
					for dy := 0; dy < 2; dy++ {
						for dx := 0; dx < 2; dx++ {
							if hd[16+((y*2+dy)*92+x*2+dx)*4+3] < byte(alpha>>8) {
								t.Fatalf("bubble %d frame %d HD shadow hole at %d,%d", id, f, x, y)
							}
						}
					}
				}
			}
			p += 28 + 46*57*4
		}
		if bodyHeights[1] <= bodyHeights[0] || bodyHeights[3] >= bodyHeights[0] {
			t.Fatalf("bubble %d does not follow normal/tall/normal/flat retail phases: %v", id, bodyHeights)
		}
		if p != len(raw) {
			t.Fatalf("bubble %d trailing bytes", id)
		}
	}
}

func TestTigerBubbleLayoutMigrationRejectsUnknownArt(t *testing.T) {
	files, err := Resources()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1500, 1501} {
		fixture, err := os.Open(filepath.Join("testdata", "tiger-bubble-previous", fmt.Sprintf("bomb%d_stand.img.gz", id)))
		if err != nil {
			t.Fatal(err)
		}
		reader, err := gzip.NewReader(fixture)
		if err != nil {
			t.Fatal(err)
		}
		previous, err := io.ReadAll(reader)
		reader.Close()
		fixture.Close()
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("object/bomb/bomb%d_stand.img", id)
		if !isTigerBubbleLayoutUpgrade(name, previous, files[name]) {
			t.Fatalf("known previous model cannot upgrade: %s", name)
		}
		unknown := append([]byte(nil), previous...)
		unknown[len(unknown)-1] ^= 1
		if isTigerBubbleLayoutUpgrade(name, unknown, files[name]) || isTigerBubbleLayoutUpgrade("res/uiRes/icon/bomb/bomb1500.img", previous, files[name]) {
			t.Fatal("migration accepted unknown art or an unrelated path")
		}
		unknown = append([]byte(nil), files[name]...)
		unknown[len(unknown)-1] ^= 1
		if isTigerBubbleLayoutUpgrade(name, previous, unknown) {
			t.Fatal("migration accepted an unapproved destination")
		}
	}
}
