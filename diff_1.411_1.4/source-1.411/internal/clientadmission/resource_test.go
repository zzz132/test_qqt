package clientadmission

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"testing"
)

func fixtureResourceImages(t *testing.T) map[string][]byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.NRGBA{R: 19, G: 81, B: 140, A: 255})
	result := make(map[string][]byte)
	for name, encode := range map[string]func(io.Writer) error{
		"png":  func(w io.Writer) error { return png.Encode(w, img) },
		"jpeg": func(w io.Writer) error { return jpeg.Encode(w, img, nil) },
		"gif":  func(w io.Writer) error { return gif.Encode(w, img, nil) },
	} {
		var data bytes.Buffer
		if err := encode(&data); err != nil {
			t.Fatal(err)
		}
		result[name] = data.Bytes()
	}
	return result
}

// An inert sfnt metadata fixture. Nothing loads or renders the glyph tables.
func fixtureResourceFont(cff bool) []byte {
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head, 0x10000)
	binary.BigEndian.PutUint32(head[12:], 0x5f0f3cf5)
	binary.BigEndian.PutUint16(head[18:], 1024)
	maxp := make([]byte, 32)
	binary.BigEndian.PutUint32(maxp, 0x10000)
	binary.BigEndian.PutUint16(maxp[4:], 2)
	hhea := make([]byte, 36)
	binary.BigEndian.PutUint32(hhea, 0x10000)
	binary.BigEndian.PutUint16(hhea[34:], 1)
	cmap := make([]byte, 24)
	binary.BigEndian.PutUint16(cmap[2:], 1)
	binary.BigEndian.PutUint16(cmap[4:], 3)
	binary.BigEndian.PutUint16(cmap[6:], 1)
	binary.BigEndian.PutUint32(cmap[8:], 12)
	binary.BigEndian.PutUint16(cmap[12:], 6)
	binary.BigEndian.PutUint16(cmap[14:], 12)
	binary.BigEndian.PutUint16(cmap[20:], 1)
	binary.BigEndian.PutUint16(cmap[22:], 1)
	name := make([]byte, 20)
	binary.BigEndian.PutUint16(name[2:], 1)
	binary.BigEndian.PutUint16(name[4:], 18)
	binary.BigEndian.PutUint16(name[6:], 3)
	binary.BigEndian.PutUint16(name[8:], 1)
	binary.BigEndian.PutUint16(name[12:], 1)
	binary.BigEndian.PutUint16(name[14:], 2)
	name[19] = 'R'
	tables := []struct {
		tag  string
		data []byte
	}{{"head", head}, {"maxp", maxp}, {"hhea", hhea}, {"hmtx", make([]byte, 6)}, {"cmap", cmap}, {"name", name}}
	if cff {
		binary.BigEndian.PutUint32(maxp, 0x5000)
		tables[1].data = maxp[:6]
		tables = append(tables, struct {
			tag  string
			data []byte
		}{"CFF ", []byte{1, 0, 4, 1, 0, 0, 0, 0, 0}})
	} else {
		tables = append(tables, struct {
			tag  string
			data []byte
		}{"loca", make([]byte, 6)}, struct {
			tag  string
			data []byte
		}{"glyf", []byte{0}})
	}
	data := make([]byte, 12+16*len(tables))
	binary.BigEndian.PutUint32(data, 0x10000)
	if cff {
		copy(data, "OTTO")
	}
	binary.BigEndian.PutUint16(data[4:], uint16(len(tables)))
	for i, table := range tables {
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		entry := data[12+i*16:]
		copy(entry, table.tag)
		binary.BigEndian.PutUint32(entry[8:], uint32(len(data)))
		binary.BigEndian.PutUint32(entry[12:], uint32(len(table.data)))
		data = append(data, table.data...)
	}
	return data
}

func TestNonExecutableResourceContentAndSuffix(t *testing.T) {
	data := fixtureResourceImages(t)
	for _, tc := range []struct {
		name string
		data []byte
	}{{"Chinese dir/资源 空格.PNG", data["png"]}, {"p.jpg", data["jpeg"]}, {"p.JPEG", data["jpeg"]}, {"p.gif", data["gif"]}, {"font.ttf", fixtureResourceFont(false)}, {"font.otf", fixtureResourceFont(true)}} {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := nonExecutableResource(bytes.NewReader(tc.data), int64(len(tc.data)), tc.name)
			if err != nil || !ok {
				t.Fatalf("known bounded resource rejected: %v %v", ok, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"p.jpg", data["png"]}, {"p.png", data["gif"]}, {"font.otf", fixtureResourceFont(false)}, {"font.ttf", fixtureResourceFont(true)}, {"resource.dll", data["png"]}, {"p.bmp", []byte("BM")}, {"p.webp", []byte("RIFF0000WEBP")}, {"p.svg", []byte("<svg/>")}, {"p.png.exe", data["png"]}} {
		if ok, _ := nonExecutableResource(bytes.NewReader(tc.data), int64(len(tc.data)), tc.name); ok {
			t.Fatalf("mismatched/unsupported resource allowed: %s", tc.name)
		}
	}
	for _, suffix := range []string{".png", ".jpg", ".jpeg", ".gif", ".ttf", ".otf", ".dll"} {
		for _, magic := range [][]byte{[]byte("MZ"), {'P', 'E', 0, 0}} {
			body := make([]byte, 512)
			copy(body, magic)
			copy(body[64:], data["png"])
			if ok, _ := nonExecutableResource(bytes.NewReader(body), int64(len(body)), "renamed"+suffix); ok {
				t.Fatalf("renamed executable bypassed inspection: %s/%x", suffix, magic)
			}
		}
	}
	if ok, err := nonExecutableResource(bytes.NewReader(append([]byte("MZ"), make([]byte, 30)...)), 77<<20, "large.png"); ok || err != nil {
		t.Fatalf("resource size cap must not intercept a renamed large PE: %v %v", ok, err)
	}
}

func TestNonExecutableResourceTruncationAndCorruption(t *testing.T) {
	data := fixtureResourceImages(t)
	data["ttf"], data["otf"] = fixtureResourceFont(false), fixtureResourceFont(true)
	for ext, body := range data {
		t.Run(ext, func(t *testing.T) {
			for n := 0; n < len(body); n++ {
				if ok, _ := nonExecutableResource(bytes.NewReader(body[:n]), int64(n), "resource."+ext); ok {
					t.Fatalf("truncated resource allowed: %d/%d", n, len(body))
				}
			}
			trailing := append(bytes.Clone(body), []byte("MZ trailing payload")...)
			if ok, _ := nonExecutableResource(bytes.NewReader(trailing), int64(len(trailing)), "resource."+ext); ok {
				t.Fatal("unparsed trailing payload allowed")
			}
		})
	}
	badPNG := bytes.Clone(data["png"])
	badPNG[len(badPNG)-1] ^= 1
	if ok, err := nonExecutableResource(bytes.NewReader(badPNG), int64(len(badPNG)), "bad.png"); ok || err == nil {
		t.Fatal("bad chunk checksum was cleared")
	}
	for _, mutation := range []string{"too_many_tables", "table_outside", "overlap", "bad_head", "bad_cmap", "bad_name", "bad_metrics", "bad_loca", "wrong_cff"} {
		t.Run(mutation, func(t *testing.T) {
			body := fixtureResourceFont(false)
			at := func(tag string) int {
				for i := 0; i < int(binary.BigEndian.Uint16(body[4:6])); i++ {
					entry := body[12+i*16:]
					if string(entry[:4]) == tag {
						return int(binary.BigEndian.Uint32(entry[8:12]))
					}
				}
				panic("missing fixture table")
			}
			name := "bad.ttf"
			switch mutation {
			case "too_many_tables":
				binary.BigEndian.PutUint16(body[4:], 257)
			case "table_outside":
				binary.BigEndian.PutUint32(body[20:], 0xfffffff0)
			case "overlap":
				binary.BigEndian.PutUint32(body[12+16+8:], uint32(at("head")))
			case "bad_head":
				body[at("head")+12] ^= 1
			case "bad_cmap":
				binary.BigEndian.PutUint32(body[at("cmap")+8:], 0xfffffff0)
			case "bad_name":
				binary.BigEndian.PutUint16(body[at("name")+16:], 0xffff)
			case "bad_metrics":
				binary.BigEndian.PutUint16(body[at("hhea")+34:], 0xffff)
			case "bad_loca":
				binary.BigEndian.PutUint16(body[at("head")+50:], 2)
			case "wrong_cff":
				name, body = "bad.otf", fixtureResourceFont(true)
				body[at("CFF ")] = 2
			}
			if ok, err := nonExecutableResource(bytes.NewReader(body), int64(len(body)), name); ok || err == nil {
				t.Fatalf("bad font accepted: %v %v", ok, err)
			}
		})
	}
}

type resourceFaultReader struct {
	io.ReaderAt
	at  int64
	err error
}

func (r resourceFaultReader) ReadAt(b []byte, offset int64) (int, error) {
	if len(b) > 0 && offset <= r.at && r.at < offset+int64(len(b)) {
		return 0, r.err
	}
	return r.ReaderAt.ReadAt(b, offset)
}

func TestNonExecutableResourceReadFailureAndLimits(t *testing.T) {
	data := fixtureResourceImages(t)
	data["ttf"], data["otf"] = fixtureResourceFont(false), fixtureResourceFont(true)
	cause := errors.New("owned denied resource read")
	for ext, body := range data {
		for _, offset := range []int64{0, 20} {
			ok, err := nonExecutableResource(resourceFaultReader{bytes.NewReader(body), offset, cause}, int64(len(body)), "p."+ext)
			if ok || !errors.Is(err, cause) {
				t.Fatalf("read failure cleared or lost: %s/%d %v %v", ext, offset, ok, err)
			}
		}
	}
	body := data["png"]
	if ok, err := nonExecutableResource(bytes.NewReader(body), maxResourceSize+1, "large.png"); ok || err == nil {
		t.Fatal("size limit ignored")
	}
	buffer := make([]byte, 65536)
	limited := &resourceReader{r: bytes.NewReader(buffer), size: int64(len(buffer))}
	for i := 0; i < maxResourceRead/len(buffer); i++ {
		if _, err := limited.ReadAt(buffer, 0); err != nil {
			t.Fatalf("budget rejected before its actual bound: %v", err)
		}
	}
	if _, err := limited.ReadAt(buffer[:1], 0); !errors.Is(err, errResourceBounds) {
		t.Fatalf("read budget ignored: %v", err)
	}
	hugeDimensions := bytes.Clone(body)
	binary.BigEndian.PutUint32(hugeDimensions[16:], 16385)
	binary.BigEndian.PutUint32(hugeDimensions[29:], crc32.ChecksumIEEE(hugeDimensions[12:29]))
	if ok, err := nonExecutableResource(bytes.NewReader(hugeDimensions), int64(len(hugeDimensions)), "dimensions.png"); ok || err == nil {
		t.Fatal("dimension bound ignored")
	}
}

func TestNonExecutableResourceHighDefinitionPNG(t *testing.T) {
	body := fixtureResourceImages(t)["png"]
	// This is a real standard-encoder PNG with one valid large ancillary text
	// chunk, not a fabricated IDAT/pixel stream. Its original pixels are intact.
	payload := append([]byte("note\x00"), bytes.Repeat([]byte{'A'}, 2<<20)...)
	chunk := make([]byte, 12+len(payload))
	binary.BigEndian.PutUint32(chunk, uint32(len(payload)))
	copy(chunk[4:], "tEXt")
	copy(chunk[8:], payload)
	binary.BigEndian.PutUint32(chunk[8+len(payload):], crc32.ChecksumIEEE(chunk[4:8+len(payload)]))
	large := append(bytes.Clone(body[:33]), chunk...)
	large = append(large, body[33:]...)
	if _, err := png.Decode(bytes.NewReader(large)); err != nil {
		t.Fatalf("owned HD fixture is not a genuine decodable PNG: %v", err)
	}
	if ok, err := nonExecutableResource(bytes.NewReader(large), int64(len(large)), "HD-public.png"); err != nil || !ok {
		t.Fatalf("valid >2MiB public PNG rejected: %v %v", ok, err)
	}
}
