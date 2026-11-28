package clientpatch

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func newbieColorFixture(staffTitlePatched bool) []byte {
	b := make([]byte, 0x55000)
	copy(b, "MZ")
	binary.LittleEndian.PutUint32(b[0x3c:], 0x80)
	copy(b[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(b[0x84:], 0x14c)
	binary.LittleEndian.PutUint16(b[0x86:], 2)
	binary.LittleEndian.PutUint16(b[0x94:], 224)
	op := 0x98
	binary.LittleEndian.PutUint16(b[op:], 0x10b)
	binary.LittleEndian.PutUint32(b[op+28:], 0x10000000)
	binary.LittleEndian.PutUint32(b[op+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+36:], 0x200)
	binary.LittleEndian.PutUint32(b[op+56:], 0x55000)
	binary.LittleEndian.PutUint32(b[op+60:], 0x1000)
	binary.LittleEndian.PutUint32(b[op+92:], 16)
	hdr := op + 224
	for i, s := range []struct {
		name             string
		rva, size, flags uint32
	}{{".text", 0x1000, 0x53000, 0x60000020}, {".reloc", 0x54000, 0x1000, 0x42000040}} {
		h := b[hdr+i*40 : hdr+(i+1)*40]
		copy(h, []byte(s.name))
		binary.LittleEndian.PutUint32(h[8:], s.size)
		binary.LittleEndian.PutUint32(h[12:], s.rva)
		binary.LittleEndian.PutUint32(h[16:], s.size)
		binary.LittleEndian.PutUint32(h[20:], s.rva)
		binary.LittleEndian.PutUint32(h[36:], s.flags)
	}
	if staffTitlePatched {
		patch := bytes.Repeat([]byte{0x90}, len(newbieColorOriginalSelector))
		patch[0] = 0xE9
		binary.LittleEndian.PutUint32(patch[1:5], staffStreamerColorDispRVA-newbieColorSelectorRVA-5)
		copy(b[newbieColorSelectorRVA:], patch)
	} else {
		copy(b[newbieColorSelectorRVA:], newbieColorOriginalSelector)
	}
	return b
}

func TestNewbieColorPatchOriginalAndStaffPreimage(t *testing.T) {
	for _, staffTitlePatched := range []bool{false, true} {
		before := newbieColorFixture(staffTitlePatched)
		path := filepath.Join(t.TempDir(), "QQTSection.dll")
		if err := os.WriteFile(path, before, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckStaticNewbieColors(path); err == nil {
			t.Fatalf("staff=%t: unpatched file accepted", staffTitlePatched)
		}
		first, err := PatchStaticNewbieColors(path)
		if err != nil || first.AlreadyPatched {
			t.Fatalf("staff=%t: patch = %+v %v", staffTitlePatched, first, err)
		}
		if first.SectionRVA == 0 || first.SelectorRVA != newbieColorSelectorRVA {
			t.Fatalf("staff=%t: result = %+v", staffTitlePatched, first)
		}
		after, _ := os.ReadFile(path)
		if binary.LittleEndian.Uint32(after[newbieColorSelectorRVA+1:]) != first.SectionRVA+newbieColorCodeOffset-newbieColorSelectorRVA-5 {
			t.Fatalf("staff=%t: selector does not jump to section", staffTitlePatched)
		}
		if !bytes.Contains(after, []byte{0xB8, 0x6B, 0xFF, 0x32, 0x00}) ||
			!bytes.Contains(after, []byte{0xB8, 0xFF, 0x9B, 0x3B, 0x00}) ||
			!bytes.Contains(after, []byte{0xB8, 0xFF, 0x5C, 0xB4, 0x00}) {
			t.Fatalf("staff=%t: green/blue/purple returns missing", staffTitlePatched)
		}
		second, err := PatchStaticNewbieColors(path)
		if err != nil || !second.AlreadyPatched {
			t.Fatalf("staff=%t: repeat patch = %+v %v", staffTitlePatched, second, err)
		}
		if _, err := CheckStaticNewbieColors(path); err != nil {
			t.Fatalf("staff=%t: check after patch: %v", staffTitlePatched, err)
		}
	}
}

func TestNewbieColorRejectsUnknownPreimage(t *testing.T) {
	data := newbieColorFixture(false)
	for i := newbieColorSelectorRVA; i < newbieColorSelectorRVA+uint32(len(newbieColorOriginalSelector)); i++ {
		data[i] = 0xCC
	}
	path := filepath.Join(t.TempDir(), "QQTSection.dll")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchStaticNewbieColors(path); err == nil {
		t.Fatal("unknown selector pre-image accepted")
	}
}

func TestNewbieColorPreservesStaffStreamerPrecedence(t *testing.T) {
	payload := newbieColorPayload(0x80000, true)
	streamer := bytes.Index(payload, []byte{0xF7, 0xC0, 0x00, 0x00, 0x08, 0x00})
	purple := bytes.Index(payload, []byte{0xF7, 0xC0, 0x00, 0x00, 0x80, 0x00})
	if streamer < 0 || purple < 0 || streamer > purple {
		t.Fatalf("streamer test must precede newbie colour tests: streamer=%d purple=%d", streamer, purple)
	}
	if !bytes.Contains(payload, []byte{0xE9}) {
		t.Fatal("staff-title fallback jump missing")
	}
}
