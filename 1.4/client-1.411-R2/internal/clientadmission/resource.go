package clientadmission

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"path/filepath"
	"strings"
)

const (
	maxResourceSize  = 64 << 20
	maxResourceRead  = 65 << 20 // <=64MiB container plus <=1MiB DecodeConfig
	maxResourceParts = 4096
)

var errResourceBounds = errors.New("resource format or bounds unavailable")

// All parsing is inert, bounded metadata/container inspection. No decoder
// materializes pixels or glyphs. Unknown formats remain on the PE check path.
type resourceReader struct {
	r       io.ReaderAt
	size    int64
	used    int
	failure error
}

func (r *resourceReader) ReadAt(b []byte, offset int64) (int, error) {
	if offset < 0 || len(b) > 65536 || offset > r.size-int64(len(b)) || len(b) > maxResourceRead-r.used {
		if r.failure == nil {
			r.failure = errResourceBounds
		}
		return 0, errResourceBounds
	}
	if len(b) == 0 {
		return 0, nil
	}
	r.used += len(b)
	n, err := r.r.ReadAt(b, offset)
	if n != len(b) && err == nil {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && r.failure == nil {
		r.failure = err
	}
	return n, err
}

func (r *resourceReader) read(offset int64, n int) ([]byte, error) {
	if n < 0 || n > 65536 {
		return nil, errResourceBounds
	}
	b := make([]byte, n)
	_, err := r.ReadAt(b, offset)
	return b, err
}

func resourceDimensions(c image.Config) bool {
	return c.Width > 0 && c.Height > 0 && c.Width <= 16384 && c.Height <= 16384 && uint64(c.Width)*uint64(c.Height) <= 64<<20
}

// nonExecutableResource recognizes a small content-and-suffix intersection,
// never a suffix allowlist. MZ/PE data, resource-only DLLs, unknown formats,
// malformed/truncated files and actual read failures cannot become a skip.
// The reader's declared size must be the already-open file's actual size.
func nonExecutableResource(r io.ReaderAt, size int64, path string) (bool, error) {
	ext := strings.ToLower(filepath.Ext(strings.ReplaceAll(path, `\`, "/")))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".ttf", ".otf":
	default:
		return false, nil
	}
	if size < 0 {
		return false, errResourceBounds
	}
	reader := &resourceReader{r: r, size: size}
	header, err := reader.read(0, int(min(size, 16)))
	if err != nil {
		return false, err
	}
	if bytes.HasPrefix(header, []byte("MZ")) || bytes.HasPrefix(header, []byte{'P', 'E', 0, 0}) {
		return false, nil
	}
	if size < 4 || size > maxResourceSize {
		return false, errResourceBounds
	}
	var decode func(io.Reader) (image.Config, error)
	switch {
	case ext == ".png" && bytes.HasPrefix(header, []byte("\x89PNG\r\n\x1a\n")):
		decode = png.DecodeConfig
	case (ext == ".jpg" || ext == ".jpeg") && bytes.HasPrefix(header, []byte{0xff, 0xd8}):
		decode = jpeg.DecodeConfig
	case ext == ".gif" && (bytes.HasPrefix(header, []byte("GIF87a")) || bytes.HasPrefix(header, []byte("GIF89a"))):
		decode = gif.DecodeConfig
	case ext == ".ttf" && bytes.HasPrefix(header, []byte{0, 1, 0, 0}):
		return resourceFont(reader, false)
	case ext == ".otf" && bytes.HasPrefix(header, []byte("OTTO")):
		return resourceFont(reader, true)
	default:
		return false, nil
	}
	cfg, err := decode(io.LimitReader(io.NewSectionReader(reader, 0, size), 1<<20))
	if reader.failure != nil {
		return false, reader.failure
	}
	if err != nil {
		return false, err
	}
	if !resourceDimensions(cfg) {
		return false, errResourceBounds
	}
	switch ext {
	case ".png":
		err = resourcePNG(reader)
	case ".gif":
		err = resourceGIF(reader, cfg)
	default:
		err = resourceJPEG(reader)
	}
	if reader.failure != nil {
		return false, reader.failure
	}
	return err == nil, err
}

func resourcePNG(r *resourceReader) error {
	position := int64(8)
	idat, endedIDAT, palette := false, false, false
	buffer := make([]byte, 32768)
	for part := 0; part < maxResourceParts; part++ {
		header, err := r.read(position, 8)
		if err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint32(header))
		end := position + n + 12
		if end > r.size {
			return errResourceBounds
		}
		kind := string(header[4:8])
		for _, c := range header[4:8] {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
				return errResourceBounds
			}
		}
		if header[6] < 'A' || header[6] > 'Z' || (position == 8 && kind != "IHDR") {
			return errResourceBounds
		}
		switch kind {
		case "IHDR":
			if position != 8 || n != 13 {
				return errResourceBounds
			}
		case "PLTE":
			if palette || idat || n == 0 || n > 768 || n%3 != 0 {
				return errResourceBounds
			}
			palette = true
		case "IDAT":
			if endedIDAT {
				return errResourceBounds
			}
			idat = true
		case "IEND":
			if !idat || n != 0 || end != r.size {
				return errResourceBounds
			}
		default:
			if header[4] >= 'A' && header[4] <= 'Z' {
				return errResourceBounds // unrecognized critical chunk
			}
		}
		if idat && kind != "IDAT" {
			endedIDAT = true
		}
		hash := crc32.NewIEEE()
		_, _ = hash.Write(header[4:8])
		if _, err := io.CopyBuffer(hash, io.NewSectionReader(r, position+8, n), buffer); err != nil {
			return err
		}
		checksum, err := r.read(position+8+n, 4)
		if err != nil {
			return err
		}
		if hash.Sum32() != binary.BigEndian.Uint32(checksum) {
			return errResourceBounds
		}
		if kind == "IEND" {
			return nil
		}
		position = end
	}
	return errResourceBounds
}

func resourceEnd(r *bufio.Reader) error {
	_, err := r.ReadByte()
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return err
	}
	return errResourceBounds // no unparsed trailing executable/data payload
}

func resourceJPEG(r *resourceReader) error {
	in := bufio.NewReaderSize(io.NewSectionReader(r, 0, r.size), 4096)
	if _, err := io.CopyN(io.Discard, in, 2); err != nil {
		return err
	}
	scan, pending := false, byte(0)
	for part := 0; part < maxResourceParts; part++ {
		marker := pending
		pending = 0
		if marker == 0 {
			prefix, err := in.ReadByte()
			if err != nil {
				return err
			}
			if prefix != 0xff {
				return errResourceBounds
			}
			for marker == 0 || marker == 0xff {
				var err error
				marker, err = in.ReadByte()
				if err != nil {
					return err
				}
				if marker == 0 {
					return errResourceBounds
				}
			}
		}
		if marker == 0xd9 {
			if !scan {
				return errResourceBounds
			}
			return resourceEnd(in)
		}
		if marker == 0xd8 || marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			return errResourceBounds
		}
		var length [2]byte
		if _, err := io.ReadFull(in, length[:]); err != nil {
			return err
		}
		n := int64(binary.BigEndian.Uint16(length[:]))
		if n < 2 {
			return errResourceBounds
		}
		if _, err := io.CopyN(io.Discard, in, n-2); err != nil {
			return err
		}
		if marker != 0xda {
			continue
		}
		scan = true
		for {
			value, err := in.ReadByte()
			if err != nil {
				return err
			}
			if value != 0xff {
				continue
			}
			next, err := in.ReadByte()
			if err != nil {
				return err
			}
			for next == 0xff {
				next, err = in.ReadByte()
				if err != nil {
					return err
				}
			}
			if next == 0 || (next >= 0xd0 && next <= 0xd7) {
				continue
			}
			pending = next
			break
		}
	}
	return errResourceBounds
}

func resourceGIF(r *resourceReader, cfg image.Config) error {
	in := bufio.NewReaderSize(io.NewSectionReader(r, 0, r.size), 4096)
	var header [13]byte
	if _, err := io.ReadFull(in, header[:]); err != nil {
		return err
	}
	if header[10]&0x80 != 0 {
		if _, err := io.CopyN(io.Discard, in, int64(3*(2<<uint(header[10]&7)))); err != nil {
			return err
		}
	}
	frames, parts := 0, 0
	subblocks := func() error {
		for parts < maxResourceParts {
			parts++
			n, err := in.ReadByte()
			if err != nil {
				return err
			}
			if n == 0 {
				return nil
			}
			if _, err := io.CopyN(io.Discard, in, int64(n)); err != nil {
				return err
			}
		}
		return errResourceBounds
	}
	for parts < maxResourceParts {
		parts++
		tag, err := in.ReadByte()
		if err != nil {
			return err
		}
		switch tag {
		case 0x3b:
			if frames == 0 {
				return errResourceBounds
			}
			return resourceEnd(in)
		case 0x21:
			if _, err := in.ReadByte(); err != nil {
				return err
			}
			if err := subblocks(); err != nil {
				return err
			}
		case 0x2c:
			var frame [9]byte
			if _, err := io.ReadFull(in, frame[:]); err != nil {
				return err
			}
			left, top := uint32(binary.LittleEndian.Uint16(frame[:2])), uint32(binary.LittleEndian.Uint16(frame[2:4]))
			width, height := uint32(binary.LittleEndian.Uint16(frame[4:6])), uint32(binary.LittleEndian.Uint16(frame[6:8]))
			if width == 0 || height == 0 || left+width > uint32(cfg.Width) || top+height > uint32(cfg.Height) || frame[8]&0x18 != 0 {
				return errResourceBounds
			}
			if frame[8]&0x80 != 0 {
				if _, err := io.CopyN(io.Discard, in, int64(3*(2<<uint(frame[8]&7)))); err != nil {
					return err
				}
			}
			code, err := in.ReadByte()
			if err != nil {
				return err
			}
			if code < 2 || code > 8 {
				return errResourceBounds
			}
			if err := subblocks(); err != nil {
				return err
			}
			frames++
		default:
			return errResourceBounds
		}
	}
	return errResourceBounds
}

func resourceFont(r *resourceReader, cff bool) (bool, error) {
	header, err := r.read(0, 12)
	if err != nil {
		return false, err
	}
	n := int(binary.BigEndian.Uint16(header[4:6]))
	if n == 0 || n > 256 {
		return false, errResourceBounds
	}
	directory, err := r.read(12, n*16)
	if err != nil {
		return false, err
	}
	type table struct{ offset, length uint32 }
	tables := make(map[string]table, n)
	end := uint64(12 + n*16)
	for i := 0; i < n; i++ {
		entry := directory[i*16:]
		tag := string(entry[:4])
		item := table{binary.BigEndian.Uint32(entry[8:12]), binary.BigEndian.Uint32(entry[12:16])}
		if _, exists := tables[tag]; exists {
			return false, errResourceBounds
		}
		if item.offset%4 != 0 || uint64(item.offset) < uint64(12+n*16) || uint64(item.offset)+uint64(item.length) > uint64(r.size) {
			return false, errResourceBounds
		}
		for _, old := range tables {
			if item.length != 0 && old.length != 0 && uint64(item.offset) < uint64(old.offset)+uint64(old.length) && uint64(old.offset) < uint64(item.offset)+uint64(item.length) {
				return false, errResourceBounds
			}
		}
		tables[tag] = item
		end = max(end, uint64(item.offset)+uint64(item.length))
	}
	if uint64(r.size)-end > 3 {
		return false, errResourceBounds
	}
	padding, err := r.read(int64(end), int(uint64(r.size)-end))
	if err != nil {
		return false, err
	}
	for _, value := range padding {
		if value != 0 {
			return false, errResourceBounds
		}
	}
	get := func(tag string, minimum int) ([]byte, error) {
		item, found := tables[tag]
		if !found || item.length < uint32(minimum) {
			return nil, errResourceBounds
		}
		return r.read(int64(item.offset), minimum)
	}
	head, err := get("head", 54)
	if err != nil {
		return false, err
	}
	units := binary.BigEndian.Uint16(head[18:20])
	if binary.BigEndian.Uint32(head[12:16]) != 0x5f0f3cf5 || units < 16 || units > 16384 {
		return false, errResourceBounds
	}
	maxp, err := get("maxp", 6)
	if err != nil {
		return false, err
	}
	glyphs := uint32(binary.BigEndian.Uint16(maxp[4:6]))
	if glyphs == 0 || (!cff && (binary.BigEndian.Uint32(maxp[:4]) != 0x10000 || tables["maxp"].length < 32)) || (cff && binary.BigEndian.Uint32(maxp[:4]) != 0x5000) {
		return false, errResourceBounds
	}
	hhea, err := get("hhea", 36)
	if err != nil {
		return false, err
	}
	metrics := uint32(binary.BigEndian.Uint16(hhea[34:36]))
	if metrics == 0 || metrics > glyphs || tables["hmtx"].length < 4*metrics+2*(glyphs-metrics) {
		return false, errResourceBounds
	}
	cmap, err := get("cmap", 4)
	if err != nil {
		return false, err
	}
	encodings := uint32(binary.BigEndian.Uint16(cmap[2:4]))
	if binary.BigEndian.Uint16(cmap[:2]) != 0 || encodings == 0 || encodings > 256 || 4+8*encodings > tables["cmap"].length {
		return false, errResourceBounds
	}
	records, err := r.read(int64(tables["cmap"].offset)+4, int(8*encodings))
	if err != nil {
		return false, err
	}
	for i := uint32(0); i < encodings; i++ {
		offset := binary.BigEndian.Uint32(records[i*8+4 : i*8+8])
		if offset < 4+8*encodings || uint64(offset)+4 > uint64(tables["cmap"].length) {
			return false, errResourceBounds
		}
		subtable, err := r.read(int64(tables["cmap"].offset)+int64(offset), 4)
		if err != nil {
			return false, err
		}
		format := binary.BigEndian.Uint16(subtable[:2])
		length := uint32(binary.BigEndian.Uint16(subtable[2:4]))
		if format >= 8 {
			if uint64(offset)+8 > uint64(tables["cmap"].length) {
				return false, errResourceBounds
			}
			next, err := r.read(int64(tables["cmap"].offset)+int64(offset)+4, 4)
			if err != nil {
				return false, err
			}
			if format == 14 {
				length = uint32(subtable[2])<<24 | uint32(subtable[3])<<16 | uint32(next[0])<<8 | uint32(next[1])
			} else {
				length = binary.BigEndian.Uint32(next)
			}
		}
		if length < 4 || uint64(offset)+uint64(length) > uint64(tables["cmap"].length) {
			return false, errResourceBounds
		}
	}
	name, err := get("name", 6)
	if err != nil {
		return false, err
	}
	nameCount := uint32(binary.BigEndian.Uint16(name[2:4]))
	stringsAt := uint32(binary.BigEndian.Uint16(name[4:6]))
	if binary.BigEndian.Uint16(name[:2]) > 1 || nameCount == 0 || nameCount > 1024 || stringsAt < 6+12*nameCount || stringsAt > tables["name"].length {
		return false, errResourceBounds
	}
	names, err := r.read(int64(tables["name"].offset)+6, int(12*nameCount))
	if err != nil {
		return false, err
	}
	for i := uint32(0); i < nameCount; i++ {
		entry := names[i*12:]
		length, offset := uint32(binary.BigEndian.Uint16(entry[8:10])), uint32(binary.BigEndian.Uint16(entry[10:12]))
		if uint64(stringsAt)+uint64(offset)+uint64(length) > uint64(tables["name"].length) {
			return false, errResourceBounds
		}
	}
	if cff {
		cffHeader, err := get("CFF ", 4)
		if err != nil {
			return false, err
		}
		if cffHeader[0] != 1 || cffHeader[2] < 4 || uint32(cffHeader[2]) > tables["CFF "].length || cffHeader[3] < 1 || cffHeader[3] > 4 {
			return false, errResourceBounds
		}
	} else {
		format := binary.BigEndian.Uint16(head[50:52])
		if format > 1 || tables["glyf"].length == 0 || tables["loca"].length < (glyphs+1)*uint32(2+2*format) {
			return false, errResourceBounds
		}
	}
	return true, nil
}
