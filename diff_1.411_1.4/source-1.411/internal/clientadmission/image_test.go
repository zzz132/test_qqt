package clientadmission

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
)

func fixtureImage(x64 bool, length int) []byte {
	b := make([]byte, length)
	put16 := func(at int, v uint16) { binary.LittleEndian.PutUint16(b[at:], v) }
	put32 := func(at int, v uint32) { binary.LittleEndian.PutUint32(b[at:], v) }
	put16(0, 0x5a4d)
	put32(60, 0x80)
	put32(0x80, 0x4550)
	put16(0x84, 0x14c)
	put16(0x86, 1)
	put16(0x94, 224)
	put16(0x98, 0x10b)
	put32(0x98+28, 0x400000)
	put32(0x98+60, 0x200)
	put32(0x98+92, 16)
	sectionAt := 0x178
	if x64 {
		put16(0x84, 0x8664)
		put16(0x94, 240)
		put16(0x98, 0x20b)
		binary.LittleEndian.PutUint64(b[0x98+24:], 0x140000000)
		put32(0x98+108, 16)
		sectionAt = 0x188
	}
	copy(b[sectionAt:], ".text")
	put32(sectionAt+12, 0x1000)
	put32(sectionAt+16, uint32(length-0x200))
	put32(sectionAt+20, 0x200)
	put32(sectionAt+36, 0x60000020)
	return b
}

func fixtureDirectory(b []byte, index int, address, size uint32) {
	at := 0x98 + 96 + index*8
	if u16(b, 0x98) == 0x20b {
		at += 16
	}
	binary.LittleEndian.PutUint32(b[at:], address)
	binary.LittleEndian.PutUint32(b[at+4:], size)
}

func fixtureCoreImport(x64, delay bool) []byte {
	b := fixtureImage(x64, 0x1000)
	index, nameOffset, size := 1, 12, uint32(40)
	if delay {
		index, nameOffset, size = 13, 4, 64
		binary.LittleEndian.PutUint32(b[0x400:], 1)
	}
	fixtureDirectory(b, index, 0x1200, size)
	binary.LittleEndian.PutUint32(b[0x400+nameOffset:], 0x1280)
	copy(b[0x480:], "krnln.fnr\x00")
	return b
}

func fixtureCoreExports() []byte {
	b := fixtureImage(false, 0x1000)
	fixtureDirectory(b, 0, 0x1200, 0x100)
	binary.LittleEndian.PutUint32(b[0x400+24:], 2)
	binary.LittleEndian.PutUint32(b[0x400+32:], 0x1240)
	binary.LittleEndian.PutUint32(b[0x440:], 0x1260)
	binary.LittleEndian.PutUint32(b[0x444:], 0x1280)
	copy(b[0x460:], "GetNewInf\x00")
	copy(b[0x480:], "GetNewSock\x00")
	return b
}

func fixtureStaticRuntime(offset, length int) []byte {
	b := fixtureImage(false, length)
	copy(b[offset:], staticEntry)
	b[offset+0x25] = 0x68
	binary.LittleEndian.PutUint32(b[offset+0x26:], 0x401200)
	binary.LittleEndian.PutUint32(b[0x400:], 3)
	binary.LittleEndian.PutUint32(b[0x420:], 1)
	binary.LittleEndian.PutUint32(b[0x424:], 0x401240)
	binary.LittleEndian.PutUint32(b[0x440:], 0x401280)
	binary.LittleEndian.PutUint32(b[0x480:], 0x1312d65)
	return b
}

func TestRuntimeAdmissionPERecognizesMetadataWithoutNames(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		image      []byte
	}{
		{"ordinary_x86", "", fixtureImage(false, 0x1000)},
		{"ordinary_x64", "", fixtureImage(true, 0x1000)},
		{"import_x86", "epl_core_import", fixtureCoreImport(false, false)},
		{"import_x64", "epl_core_import", fixtureCoreImport(true, false)},
		{"delay_x86", "epl_core_import", fixtureCoreImport(false, true)},
		{"delay_x64", "epl_core_import", fixtureCoreImport(true, true)},
		{"renamed_core", "epl_core_exports", fixtureCoreExports()},
		{"static_metadata", "epl_static_structure", fixtureStaticRuntime(0x220, 0x1000)},
		{"static_chunk_boundary", "epl_static_structure", fixtureStaticRuntime(0x200+65536-64-8, 0x18000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RecognizeImage(bytes.NewReader(tc.image), int64(len(tc.image)))
			if err != nil || got != tc.want {
				t.Fatalf("reason=%q want=%q err=%v", got, tc.want, err)
			}
		})
	}
}

func TestRuntimeAdmissionPENearMatchesDoNotProveLanguage(t *testing.T) {
	for _, change := range []string{"string_only", "one_export", "static_marker_only", "bad_head", "bad_library_version", "invalid_library_count", "marker_in_data"} {
		t.Run(change, func(t *testing.T) {
			b := fixtureStaticRuntime(0x220, 0x1000)
			switch change {
			case "string_only":
				b = fixtureImage(false, 0x1000)
				copy(b[0x300:], "krnln.fnr GetNewInf GetNewSock .e")
			case "one_export":
				b = fixtureCoreExports()
				b[0x480] = 'X'
			case "static_marker_only":
				b[0x220+0x25] = 0
			case "bad_head":
				binary.LittleEndian.PutUint32(b[0x220+0x26:], 0xfffffffc)
			case "bad_library_version":
				b[0x480] = 0
			case "invalid_library_count":
				binary.LittleEndian.PutUint32(b[0x420:], 513)
			case "marker_in_data":
				binary.LittleEndian.PutUint32(b[0x178+36:], 0x40000040)
			}
			reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b)))
			if err != nil || reason != "" {
				t.Fatalf("near match classified: %q %v", reason, err)
			}
		})
	}
}

func TestRuntimeAdmissionPELongDecoratedExportIsOrdinary(t *testing.T) {
	b := fixtureCoreExports()
	copy(b[0x460:], bytes.Repeat([]byte{'?'}, 300))
	got, err := RecognizeImage(bytes.NewReader(b), int64(len(b)))
	if err != nil || got != "" {
		t.Fatalf("unrelated long export rejected: %q %v", got, err)
	}
}

func TestRuntimeAdmissionPERejectsMalformedBounds(t *testing.T) {
	for _, change := range []string{"short_dos", "bad_nt", "too_many_sections", "bad_optional", "file_section_overflow", "export_limit", "import_overflow", "missing_import_terminator"} {
		t.Run(change, func(t *testing.T) {
			b := fixtureCoreImport(false, false)
			switch change {
			case "short_dos":
				b = b[:10]
			case "bad_nt":
				binary.LittleEndian.PutUint32(b[60:], 0xfffffff0)
			case "too_many_sections":
				binary.LittleEndian.PutUint16(b[0x86:], 65535)
			case "bad_optional":
				binary.LittleEndian.PutUint16(b[0x94:], 1)
			case "file_section_overflow":
				binary.LittleEndian.PutUint32(b[0x178+20:], 0xfffffff0)
			case "export_limit":
				b = fixtureCoreExports()
				binary.LittleEndian.PutUint32(b[0x400+24:], 0xffffffff)
			case "import_overflow":
				fixtureDirectory(b, 1, 0xfffffff0, 40)
			case "missing_import_terminator":
				copy(b[0x480:], "other.dll\x00")
				fixtureDirectory(b, 1, 0x1200, 20)
				copy(b[0x414:0x428], b[0x400:0x414])
			}
			if _, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err == nil {
				t.Fatal("malformed image appeared complete")
			}
		})
	}
}

func TestLegacyImportSizeExcludesNullDescriptor(t *testing.T) {
	for _, delay := range []bool{false, true} {
		b := fixtureCoreImport(false, delay)
		index, stride := 1, 20
		if delay {
			index, stride = 13, 32
		}
		fixtureDirectory(b, index, 0x1200, uint32(stride))
		copy(b[0x480:], "other.dll\x00")
		if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "" {
			t.Fatalf("legacy null descriptor: reason=%q err=%v", reason, err)
		}
		copy(b[0x400+stride:0x400+2*stride], b[0x400:0x400+stride])
		if _, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatal("nonzero descriptor beyond size must not pass")
		}
		copy(b[0x480:], "krnln.fnr\x00")
		if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "epl_core_import" {
			t.Fatalf("runtime import missed: reason=%q err=%v", reason, err)
		}
		b = b[:0x400+stride]
		binary.LittleEndian.PutUint32(b[0x178+16:], uint32(len(b)-0x200))
		if _, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatal("truncated descriptor must not pass")
		}
	}
}

func TestRuntimeAdmissionPETruncationAndMutationRemainBounded(t *testing.T) {
	b := fixtureStaticRuntime(0x220, 0x1000)
	for n := 0; n <= len(b); n += 13 {
		_, _ = RecognizeImage(bytes.NewReader(b[:n]), int64(n))
	}
	random := rand.New(rand.NewSource(20261018))
	for i := 0; i < 1024; i++ {
		candidate := bytes.Clone(b)
		for j := 0; j < 8; j++ {
			candidate[random.Intn(len(candidate))] = byte(random.Intn(256))
		}
		_, _ = RecognizeImage(bytes.NewReader(candidate), int64(len(candidate)))
	}
}

// A loader zero-fills the declared virtual tail; it does not read the next
// physical file bytes as if they belonged to that section.
func fixtureVirtualImportTail(x64, delay bool) []byte {
	b := fixtureImage(x64, 0x600)
	sectionAt := 0x178
	if x64 {
		sectionAt = 0x188
	}
	binary.LittleEndian.PutUint32(b[0x98+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[0x98+36:], 0x200)
	binary.LittleEndian.PutUint32(b[0x98+56:], 0x2000)
	binary.LittleEndian.PutUint32(b[sectionAt+8:], 0x600)
	index, stride, nameOffset := 1, 20, 12
	if delay {
		index, stride, nameOffset = 13, 32, 4
	}
	start := 0x600 - stride
	if delay {
		binary.LittleEndian.PutUint32(b[start:], 1)
	}
	binary.LittleEndian.PutUint32(b[start+nameOffset:], 0x1200)
	copy(b[0x400:], "ordinary.dll\x00")
	fixtureDirectory(b, index, 0x1400-uint32(stride), uint32(2*stride))
	return b
}

func fixtureCrossSectionImport(x64 bool) []byte {
	b := fixtureImage(x64, 0x2800)
	at := 0x178
	if x64 {
		at = 0x188
	}
	binary.LittleEndian.PutUint16(b[0x86:], 2)
	binary.LittleEndian.PutUint32(b[0x98+32:], 0x1000)
	binary.LittleEndian.PutUint32(b[0x98+36:], 0x200)
	binary.LittleEndian.PutUint32(b[0x98+56:], 0x3000)
	binary.LittleEndian.PutUint32(b[at+8:], 0x1000)
	binary.LittleEndian.PutUint32(b[at+16:], 0x1000)
	copy(b[at+40:], ".rdata")
	binary.LittleEndian.PutUint32(b[at+40+8:], 0x1000)
	binary.LittleEndian.PutUint32(b[at+40+12:], 0x2000)
	binary.LittleEndian.PutUint32(b[at+40+16:], 0x1000)
	binary.LittleEndian.PutUint32(b[at+40+20:], 0x1800)
	binary.LittleEndian.PutUint32(b[at+40+36:], 0x40000040)
	descriptor := make([]byte, 20)
	binary.LittleEndian.PutUint32(descriptor, 0x20c0)
	binary.LittleEndian.PutUint32(descriptor[12:], 0x20b0)
	binary.LittleEndian.PutUint32(descriptor[16:], 0x20d0)
	copy(b[0x11f0:], descriptor[:16])
	copy(b[0x1800:], descriptor[16:])
	copy(b[0x18b0:], "ordinary.dll\x00")
	// Physical padding must not be substituted for the second section's bytes.
	copy(b[0x1200:0x1214], bytes.Repeat([]byte{0xa5}, 20))
	fixtureDirectory(b, 1, 0x1ff0, 40)
	return b
}

func TestRuntimeAdmissionPEVirtualTailAndAdjacentSections(t *testing.T) {
	for _, x64 := range []bool{false, true} {
		for _, delay := range []bool{false, true} {
			name := "x86_import"
			if x64 {
				name = "x64_import"
			}
			if delay {
				name += "_delay"
			}
			t.Run(name, func(t *testing.T) {
				b := fixtureVirtualImportTail(x64, delay)
				if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "" {
					t.Fatalf("valid virtual null descriptor: reason=%q err=%v", reason, err)
				}
				p, err := parseImage(bytes.NewReader(b), int64(len(b)))
				if err != nil {
					t.Fatal(err)
				}
				got, err := p.rva(0x13fd, 8)
				want := append(bytes.Clone(b[len(b)-3:]), make([]byte, 5)...)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("raw/zero boundary: got=%x want=%x err=%v", got, want, err)
				}
				copy(b[0x400:], "krnln.fnr\x00")
				if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "epl_core_import" {
					t.Fatalf("runtime must remain denied: reason=%q err=%v", reason, err)
				}
			})
		}
		name := "adjacent_x86"
		if x64 {
			name = "adjacent_x64"
		}
		t.Run(name, func(t *testing.T) {
			b := fixtureCrossSectionImport(x64)
			if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "" {
				t.Fatalf("valid adjacent sections: reason=%q err=%v", reason, err)
			}
			copy(b[0x18b0:], "krnln.fne\x00")
			if reason, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || reason != "epl_core_import" {
				t.Fatalf("cross-section runtime must remain denied: reason=%q err=%v", reason, err)
			}
		})
	}
}

func TestRuntimeAdmissionPEVirtualMappingRemainsBounded(t *testing.T) {
	for _, change := range []string{"virtual_overflow", "outside_image", "missing_image_size", "virtual_overlap", "raw_overlap", "virtual_headers", "section_gap", "raw_truncated", "unmapped_name", "empty_virtual_name"} {
		t.Run(change, func(t *testing.T) {
			b := fixtureVirtualImportTail(false, false)
			switch change {
			case "virtual_overflow":
				binary.LittleEndian.PutUint32(b[0x178+8:], 0xfffffff0)
			case "outside_image":
				binary.LittleEndian.PutUint32(b[0x178+8:], 0x2000)
			case "missing_image_size":
				binary.LittleEndian.PutUint32(b[0x98+56:], 0)
			case "virtual_overlap":
				b = fixtureCrossSectionImport(false)
				binary.LittleEndian.PutUint32(b[0x178+8:], 0x1800)
			case "raw_overlap":
				b = fixtureCrossSectionImport(false)
				binary.LittleEndian.PutUint32(b[0x178+16:], 0x1200)
			case "virtual_headers":
				binary.LittleEndian.PutUint32(b[0x178+12:], 0x100)
			case "section_gap":
				b = fixtureCrossSectionImport(false)
				binary.LittleEndian.PutUint32(b[0x178+40+12:], 0x2001)
			case "raw_truncated":
				b = b[:len(b)-1]
			case "unmapped_name":
				binary.LittleEndian.PutUint32(b[0x600-20+12:], 0x1900)
			case "empty_virtual_name":
				binary.LittleEndian.PutUint32(b[0x600-20+12:], 0x1500)
			}
			if _, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err == nil {
				t.Fatal("malformed or unreadable mapping became complete")
			}
		})
	}
	b := fixtureVirtualImportTail(false, false)
	p, err := parseImage(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range [][2]uint32{{0x1400, 65537}, {0xfffffff0, 32}, {0x15ff, 2}, {0x1600, 1}} {
		if _, err := p.rva(request[0], request[1]); err == nil {
			t.Fatalf("out-of-bounds request accepted: %#x/%d", request[0], request[1])
		}
	}
}

type failingPEReader struct {
	io.ReaderAt
	offset int64
	err    error
}

func (r failingPEReader) ReadAt(b []byte, offset int64) (int, error) {
	if offset <= r.offset && r.offset < offset+int64(len(b)) {
		return 0, r.err
	}
	return r.ReaderAt.ReadAt(b, offset)
}

func TestRuntimeAdmissionPERawPaddingAndReadFailures(t *testing.T) {
	b := fixtureCoreImport(false, false)
	binary.LittleEndian.PutUint32(b[0x178+8:], 0x100)
	binary.LittleEndian.PutUint32(b[0x98+56:], 0x2000)
	if got, err := RecognizeImage(bytes.NewReader(b), int64(len(b))); err != nil || got != "epl_core_import" {
		t.Fatalf("raw data beyond smaller VirtualSize must still be inspected: %q %v", got, err)
	}
	b = fixtureVirtualImportTail(false, false)
	cause := errors.New("synthetic denied physical read")
	p, err := parseImage(failingPEReader{bytes.NewReader(b), 0x5fd, cause}, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.rva(0x13fd, 8)
	var detail *ImageInspectionError
	if got != nil || !errors.Is(err, cause) || !errors.As(err, &detail) || !detail.HasRVA || detail.RVA != 0x13fd || detail.Size != 8 {
		t.Fatalf("failed physical bytes must not turn into zeros: got=%x err=%v detail=%+v", got, err, detail)
	}
}

func TestRuntimeAdmissionPEFailureContextPreservesCause(t *testing.T) {
	cause := errors.New("synthetic inspection read denied")
	for _, tc := range []struct {
		name, stage string
		image       []byte
		failAt      int64
		wantRVA     uint32
		wantSize    uint32
		hasRVA      bool
	}{
		{"header", "pe_header", fixtureImage(false, 0x1000), 0, 0, 0, false},
		{"imports", "imports", fixtureCoreImport(false, false), 0x400, 0x1200, 20, true},
		{"exports", "exports", fixtureCoreExports(), 0x400, 0x1200, 40, true},
		{"static", "static", fixtureImage(false, 0x1000), 0x200, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RecognizeImage(failingPEReader{bytes.NewReader(tc.image), tc.failAt, cause}, int64(len(tc.image)))
			var detail *ImageInspectionError
			if !errors.As(fmt.Errorf("outer diagnostic: %w", err), &detail) || detail.Stage != tc.stage || detail.HasRVA != tc.hasRVA || detail.RVA != tc.wantRVA || detail.Size != tc.wantSize {
				t.Fatalf("wrong parser context: %+v err=%v", detail, err)
			}
			// Invalid DOS/header bytes keep their original semantic error; other
			// detector read failures preserve the exact underlying access cause.
			if tc.stage != "pe_header" && (!errors.Is(err, cause) || err.Error() != cause.Error()) {
				t.Fatalf("cause/classification changed: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		stage string
		index int
		size  uint32
		read  uint32
	}{{"imports", 1, 40, 20}, {"exports", 0, 40, 40}} {
		b := fixtureImage(false, 0x1000)
		fixtureDirectory(b, tc.index, 0x3000, tc.size)
		_, err := RecognizeImage(bytes.NewReader(b), int64(len(b)))
		var detail *ImageInspectionError
		if !errors.As(err, &detail) || detail.Stage != tc.stage || !detail.HasRVA || detail.RVA != 0x3000 || detail.Size != tc.read || err.Error() != "image RVA unavailable" {
			t.Fatalf("unmapped address must remain an error with numeric context: %+v %v", detail, err)
		}
	}
}
