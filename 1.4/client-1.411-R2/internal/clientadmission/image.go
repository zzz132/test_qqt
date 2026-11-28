// Package clientadmission enforces a local application compatibility policy.
// A match is a reason to refuse this game, not evidence to punish an account.
package clientadmission

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

type section struct {
	rva, raw, size, virtualSize, flags uint32
}

type peImage struct {
	r           io.ReaderAt
	size        int64
	base        uint64
	x86         bool
	headers     uint32
	imageSize   uint32
	sections    []section
	directories [16][2]uint32
}

// ImageInspectionError carries only a parser stage and a numeric RVA request.
// Callers should classify Err, not expose an underlying file error or path.
// A read/format failure remains incomplete; this is diagnostic context only.
type ImageInspectionError struct {
	Stage  string
	RVA    uint32
	Size   uint32
	HasRVA bool
	Err    error
}

func (e *ImageInspectionError) Error() string {
	if e == nil || e.Err == nil {
		return "image inspection unavailable"
	}
	return e.Err.Error()
}
func (e *ImageInspectionError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func imageInspectionFailure(stage string, err error) error {
	var detail *ImageInspectionError
	if errors.As(err, &detail) && detail != nil {
		copy := *detail
		copy.Stage = stage
		return &copy
	}
	return &ImageInspectionError{Stage: stage, Err: err}
}

func (p *peImage) read(offset int64, n uint32) ([]byte, error) {
	if offset < 0 || int64(n) > p.size || offset > p.size-int64(n) || n > 65536 {
		return nil, errors.New("image range unavailable")
	}
	b := make([]byte, n)
	_, err := p.r.ReadAt(b, offset)
	return b, err
}

func (p *peImage) rva(address, n uint32) (result []byte, err error) {
	defer func() {
		if err != nil {
			err = &ImageInspectionError{RVA: address, Size: n, HasRVA: true, Err: err}
		}
	}()
	if n > 65536 || uint64(address)+uint64(n) > 0x100000000 {
		return nil, errors.New("image RVA unavailable")
	}
	if uint64(address)+uint64(n) <= uint64(p.headers) {
		return p.read(int64(address), n)
	}
	for _, s := range p.sections {
		if address >= s.rva && uint64(address-s.rva)+uint64(n) <= uint64(s.size) {
			return p.read(int64(s.raw)+int64(address-s.rva), n)
		}
	}
	// VirtualSize may exceed SizeOfRawData: the loader zero-fills exactly that
	// declared tail. Adjacent virtual sections can have nonadjacent file data.
	// Never fill an unmapped hole or a failed read of declared physical bytes.
	out := make([]byte, n)
	for done := uint32(0); done < n; {
		at := address + done
		if at < p.headers {
			count := min(n-done, p.headers-at)
			b, readErr := p.read(int64(at), count)
			if readErr != nil {
				return nil, readErr
			}
			copy(out[done:], b)
			done += count
			continue
		}
		mapped := false
		for _, s := range p.sections {
			span := max(s.size, s.virtualSize)
			if at < s.rva || at-s.rva >= span {
				continue
			}
			offset := at - s.rva
			count := min(n-done, span-offset)
			if offset < s.size {
				b, readErr := p.read(int64(s.raw)+int64(offset), min(count, s.size-offset))
				if readErr != nil {
					return nil, readErr
				}
				copy(out[done:], b)
			}
			done += count
			mapped = true
			break
		}
		if !mapped {
			return nil, errors.New("image RVA unavailable")
		}
	}
	return out, nil
}

func (p *peImage) va(address uint32, n uint32) ([]byte, error) {
	if uint64(address) < p.base || uint64(address)-p.base > 0xffffffff {
		return nil, errors.New("image VA unavailable")
	}
	return p.rva(uint32(uint64(address)-p.base), n)
}

func u16(b []byte, i int) uint16 { return binary.LittleEndian.Uint16(b[i:]) }
func u32(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }

func parseImage(r io.ReaderAt, size int64) (*peImage, error) {
	p := &peImage{r: r, size: size}
	dos, err := p.read(0, 64)
	if err != nil || u16(dos, 0) != 0x5a4d {
		return nil, errors.New("not a readable PE image")
	}
	nt := int64(u32(dos, 60))
	h, err := p.read(nt, 24)
	if err != nil || u32(h, 0) != 0x4550 {
		return nil, errors.New("invalid PE header")
	}
	n, opt := u16(h, 6), u16(h, 20)
	if n == 0 || n > 96 || opt < 112 || opt > 4096 {
		return nil, errors.New("unsupported PE header bounds")
	}
	o, err := p.read(nt+24, uint32(opt))
	if err != nil {
		return nil, err
	}
	directory, count := 96, 92
	switch u16(o, 0) {
	case 0x10b:
		p.x86 = u16(h, 4) == 0x14c
		p.base = uint64(u32(o, 28))
	case 0x20b:
		p.base = binary.LittleEndian.Uint64(o[24:])
		directory, count = 112, 108
	default:
		return nil, errors.New("unsupported PE optional header")
	}
	p.headers = u32(o, 60)
	p.imageSize = u32(o, 56)
	dirs := u32(o, count)
	if dirs > 16 {
		dirs = 16
	}
	if directory+int(dirs)*8 > len(o) {
		return nil, errors.New("truncated PE directories")
	}
	for i := 0; i < int(dirs); i++ {
		p.directories[i] = [2]uint32{u32(o, directory+i*8), u32(o, directory+i*8+4)}
	}
	s, err := p.read(nt+24+int64(opt), uint32(n)*40)
	if err != nil {
		return nil, err
	}
	for i := 0; i < int(n); i++ {
		q := s[i*40:]
		v := section{rva: u32(q, 12), size: u32(q, 16), virtualSize: u32(q, 8), raw: u32(q, 20), flags: u32(q, 36)}
		span := max(v.size, v.virtualSize)
		if uint64(v.raw)+uint64(v.size) > uint64(size) || uint64(v.rva)+uint64(span) > 0x100000000 {
			return nil, errors.New("PE section outside file")
		}
		if v.virtualSize > v.size && (v.rva < p.headers || p.imageSize == 0 || uint64(v.rva)+uint64(span) > uint64(p.imageSize)) {
			return nil, errors.New("PE section outside file")
		}
		for _, old := range p.sections {
			oldSpan := max(old.size, old.virtualSize)
			if span != 0 && oldSpan != 0 && uint64(v.rva) < uint64(old.rva)+uint64(oldSpan) && uint64(old.rva) < uint64(v.rva)+uint64(span) {
				return nil, errors.New("overlapping PE sections")
			}
		}
		p.sections = append(p.sections, v)
	}
	return p, nil
}

func (p *peImage) name(address uint32) (string, error) {
	var out []byte
	for i := uint32(0); i < 256; {
		if address > 0xffffffff-i {
			break
		}
		b, err := p.rva(address+i, min(64, 256-i))
		if err != nil {
			b, err = p.rva(address+i, 1)
		}
		if err != nil {
			return "", err
		}
		if end := bytes.IndexByte(b, 0); end >= 0 {
			out = append(out, b[:end]...)
			return string(out), nil
		}
		out = append(out, b...)
		i += uint32(len(b))
	}
	return "", errors.New("unterminated PE name")
}

func coreName(name string) bool {
	name = strings.ToLower(name)
	return name == "krnln.fnr" || name == "krnln.fne"
}

func (p *peImage) runtimeImport() (bool, error) {
	for _, d := range []struct{ index, stride, name int }{{1, 20, 12}, {13, 32, 4}} {
		address, size := p.directories[d.index][0], p.directories[d.index][1]
		if address == 0 || size == 0 {
			continue
		}
		if size > 65536 || size < uint32(d.stride) {
			return false, errors.New("PE import directory bounds")
		}
		terminated := false
		for i := uint32(0); i+uint32(d.stride) <= size; i += uint32(d.stride) {
			if uint64(address)+uint64(i)+uint64(d.stride) > 0x100000000 {
				return false, errors.New("PE import address overflow")
			}
			b, err := p.rva(address+i, uint32(d.stride))
			if err != nil {
				return false, err
			}
			if bytes.Equal(b, make([]byte, d.stride)) {
				terminated = true
				break
			}
			name := u32(b, d.name)
			if d.index == 13 && u32(b, 0)&1 == 0 {
				if uint64(name) < p.base || uint64(name)-p.base > 0xffffffff {
					return false, errors.New("PE delay import name bounds")
				}
				name = uint32(uint64(name) - p.base)
			}
			text, err := p.name(name)
			if err != nil {
				return false, err
			}
			if text == "" {
				return false, errors.New("unterminated PE name")
			}
			if coreName(text) {
				return true, nil
			}
		}
		if !terminated {
			// Some legacy linkers omit the final null descriptor from Size.
			// Accept only that single, fully readable zero descriptor; never
			// treat additional imports or truncated data as a clean image.
			if size%uint32(d.stride) == 0 && uint64(address)+uint64(size)+uint64(d.stride) <= 0x100000000 {
				end, err := p.rva(address+size, uint32(d.stride))
				if err == nil && bytes.Equal(end, make([]byte, d.stride)) {
					continue
				}
			}
			return false, errors.New("unterminated PE imports")
		}
	}
	return false, nil
}

func (p *peImage) runtimeExports() (bool, error) {
	address := p.directories[0][0]
	if address == 0 || p.directories[0][1] == 0 {
		return false, nil
	}
	b, err := p.rva(address, 40)
	if err != nil {
		return false, err
	}
	n, table := u32(b, 24), u32(b, 32)
	if n > 1<<20 || uint64(table)+uint64(n)*4 > 0x100000000 {
		return false, errors.New("PE exports outside bounds")
	}
	inf, sock := false, false
	for i := uint32(0); i < n; i++ {
		entry, err := p.rva(table+i*4, 4)
		if err != nil {
			return false, err
		}
		// Real C++ libraries can have very long decorated export names. Only
		// compare the two short identifiers of interest, including their NUL;
		// an unrelated long name is not a malformed image.
		name := u32(entry, 0)
		for _, target := range []string{"GetNewInf", "GetNewSock"} {
			match := true
			for j := 0; j <= len(target); j++ {
				if uint64(name)+uint64(j) > 0xffffffff {
					return false, errors.New("PE exports outside bounds")
				}
				b, err := p.rva(name+uint32(j), 1)
				if err != nil {
					return false, err
				}
				want := byte(0)
				if j < len(target) {
					want = target[j]
				}
				if b[0] != want {
					match = false
					break
				}
			}
			inf = inf || (match && target == "GetNewInf")
			sock = sock || (match && target == "GetNewSock")
		}
	}
	return inf && sock, nil
}

var staticEntry = []byte{0x50, 0x64, 0x89, 0x25, 0, 0, 0, 0, 0x81, 0xec, 0xac, 1, 0, 0, 0x53, 0x56, 0x57}

// The startup marker alone is insufficient: follow the in-file EComHead,
// bounded library pointer array and first LIB_INFO format version as well.
// Format references are linked in docs/qa/qqt4-runtime-admission-20261018.md.
func (p *peImage) staticHead(fileOffset int64) bool {
	operand, err := p.read(fileOffset+0x25, 5)
	if err != nil || operand[0] != 0x68 {
		return false
	}
	head, err := p.va(u32(operand, 1), 40)
	if err != nil || (u32(head, 0) != 3 && u32(head, 0) != 0xffffffff) {
		return false
	}
	count := u32(head, 32)
	if count == 0 || count > 512 {
		return false
	}
	entries, err := p.va(u32(head, 36), count*4)
	if err != nil {
		return false
	}
	info, err := p.va(u32(entries, 0), 4)
	return err == nil && u32(info, 0) == 0x1312d65
}

func (p *peImage) staticRuntime() (bool, error) {
	if !p.x86 {
		return false, nil // no claim of a static x64 Easy Language signature
	}
	// Scan ordinary large code sections completely, bounded by the actual file
	// size (the caller separately limits image size). Aliased raw sections must
	// not amplify work beyond that bound. Reads and cancellation stay bounded.
	remaining := p.size
	for _, s := range p.sections {
		if s.flags&0x20000000 == 0 {
			continue
		}
		var tail []byte
		for offset := int64(0); offset < int64(s.size); {
			n := min(int64(65536-64), int64(s.size)-offset)
			if n > remaining {
				return false, errors.New("PE executable section scan limit")
			}
			b, err := p.read(int64(s.raw)+offset, uint32(n))
			if err != nil {
				return false, err
			}
			part := append(tail, b...)
			for start := 0; start < len(part); {
				i := bytes.Index(part[start:], staticEntry)
				if i < 0 {
					break
				}
				i += start
				if p.staticHead(int64(s.raw) + offset - int64(len(tail)) + int64(i)) {
					return true, nil
				}
				start = i + len(staticEntry)
			}
			tail = append([]byte(nil), part[max(0, len(part)-64):]...)
			offset += n
			remaining -= n
		}
	}
	return false, nil
}

// RecognizeImage identifies runtime metadata, never a filename or extension.
// A false result means no supported signature was found, not proof of safety.
func RecognizeImage(r io.ReaderAt, size int64) (string, error) {
	p, err := parseImage(r, size)
	if err != nil {
		return "", imageInspectionFailure("pe_header", err)
	}
	for _, detector := range []struct {
		reason string
		stage  string
		check  func() (bool, error)
	}{{"epl_core_import", "imports", p.runtimeImport}, {"epl_core_exports", "exports", p.runtimeExports}, {"epl_static_structure", "static", p.staticRuntime}} {
		hit, err := detector.check()
		if err != nil {
			return "", imageInspectionFailure(detector.stage, err)
		}
		if hit {
			return detector.reason, nil
		}
	}
	return "", nil
}
