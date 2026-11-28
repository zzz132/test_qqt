package clientpatch

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
)

// Newbie weekly roles use three identity bits outside every native QQ/staff
// bit. QQTSection's chat-line colour selector is the existing colour chain;
// this patch teaches its default branch the three display-only colours while
// preserving the staff-title patch's streamer/default dispatcher when present.
const (
	newbieColorSection        = ".qqtnewb"
	newbieColorSelectorRVA    = uint32(0x1F918)
	newbieColorCodeOffset     = uint32(0x20)
	newbieColorSectionPayload = uint32(0x200)

	newbieColorGreen  = uint32(0x0032FF6B) // 绿名: 小队长/中队长
	newbieColorBlue   = uint32(0x003B9BFF) // 蓝名: 大队长/元帅
	newbieColorPurple = uint32(0x00B45CFF) // 紫名: 守护神

	newbieIdentityGreen  = uint32(1 << 21)
	newbieIdentityBlue   = uint32(1 << 22)
	newbieIdentityPurple = uint32(1 << 23)
)

// The stock selector's default-colour computation. It is copied verbatim into
// the fallback when the staff-title patch is not installed.
var newbieColorOriginalSelector = []byte{
	0x25, 0x06, 0x00, 0x03, 0x00, // and eax,0x30006
	0xF7, 0xD8, // neg eax
	0x1B, 0xC0, // sbb eax,eax
	0x25, 0xE7, 0x14, 0xA0, 0xFF, // and eax,0xFFA014E7
	0x05, 0xFF, 0xEA, 0xBD, 0x00, // add eax,0xBDEAFF
	0xC3, // ret
}

type NewbieColorPatchResult struct {
	Path           string   `json:"path,omitempty"`
	BeforeSHA256   string   `json:"before_sha256,omitempty"`
	AfterSHA256    string   `json:"after_sha256,omitempty"`
	AlreadyPatched bool     `json:"already_patched"`
	SectionRVA     uint32   `json:"section_rva,omitempty"`
	SelectorRVA    uint32   `json:"selector_rva,omitempty"`
	Colors         []string `json:"colors,omitempty"`
	Behavior       string   `json:"behavior,omitempty"`
}

func newbieColorPayload(rva uint32, staffTitleFallback bool) []byte {
	out := make([]byte, newbieColorSectionPayload)
	copy(out, []byte("QQT-NEWBIE-COLORS-1\x00"))
	b := newX86Builder(rva + newbieColorCodeOffset)
	b.emit(0x8B, 0x44, 0x24, 0x04) // mov eax,[esp+4] (sender identity)
	// Existing staff colours win. 网管/巡查/裁判 are handled before this
	// default branch; 主播 reaches here and must keep the staff-title orange.
	b.emit(0xF7, 0xC0, 0x00, 0x00, 0x08, 0x00) // test eax,0x80000
	b.short(0x75, "fallback")
	b.emit(0xF7, 0xC0, byte(newbieIdentityPurple&0xFF), byte((newbieIdentityPurple>>8)&0xFF), byte((newbieIdentityPurple>>16)&0xFF), byte((newbieIdentityPurple>>24)&0xFF))
	b.short(0x75, "purple")
	b.emit(0xF7, 0xC0, byte(newbieIdentityBlue&0xFF), byte((newbieIdentityBlue>>8)&0xFF), byte((newbieIdentityBlue>>16)&0xFF), byte((newbieIdentityBlue>>24)&0xFF))
	b.short(0x75, "blue")
	b.emit(0xF7, 0xC0, byte(newbieIdentityGreen&0xFF), byte((newbieIdentityGreen>>8)&0xFF), byte((newbieIdentityGreen>>16)&0xFF), byte((newbieIdentityGreen>>24)&0xFF))
	b.short(0x75, "green")
	b.short(0xEB, "fallback")
	b.mark("green")
	b.emit(0xB8, byte(newbieColorGreen&0xFF), byte((newbieColorGreen>>8)&0xFF), byte((newbieColorGreen>>16)&0xFF), byte((newbieColorGreen>>24)&0xFF))
	b.emit(0xC3)
	b.mark("blue")
	b.emit(0xB8, byte(newbieColorBlue&0xFF), byte((newbieColorBlue>>8)&0xFF), byte((newbieColorBlue>>16)&0xFF), byte((newbieColorBlue>>24)&0xFF))
	b.emit(0xC3)
	b.mark("purple")
	b.emit(0xB8, byte(newbieColorPurple&0xFF), byte((newbieColorPurple>>8)&0xFF), byte((newbieColorPurple>>16)&0xFF), byte((newbieColorPurple>>24)&0xFF))
	b.emit(0xC3)
	b.mark("fallback")
	if staffTitleFallback {
		// Preserve the staff-title patch's orange streamer and fallback colour
		// computation in the same chained selector.
		b.near(0xE9, staffStreamerColorDispRVA)
	} else {
		b.emit(newbieColorOriginalSelector...)
	}
	code := b.finish()
	if len(code) > int(newbieColorSectionPayload-newbieColorCodeOffset) {
		panic("newbie colour payload overlap")
	}
	copy(out[newbieColorCodeOffset:], code)
	return out
}

func newbieColorPatchBytes(sectionRVA uint32) []byte {
	patch := bytes.Repeat([]byte{0x90}, len(newbieColorOriginalSelector))
	patch[0] = 0xE9
	binary.LittleEndian.PutUint32(patch[1:5], sectionRVA+newbieColorCodeOffset-newbieColorSelectorRVA-5)
	return patch
}

func newbieSelectorTarget(data []byte) (uint32, bool) {
	at, err := peRVAFileOffsetFromBytes(data, newbieColorSelectorRVA, 5)
	if err != nil || data[at] != 0xE9 {
		return 0, false
	}
	delta := int32(binary.LittleEndian.Uint32(data[at+1 : at+5]))
	target := uint32(int64(newbieColorSelectorRVA+5) + int64(delta))
	return target, true
}

func peRVAFileOffsetFromBytes(data []byte, rva, size uint32) (uint32, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	defer image.Close()
	return peRVAFileOffset(image, "QQTSection.dll", rva, size)
}

// newbieColorBytes transforms an in-memory copy. It accepts both the stock
// selector and the staff-title-patched jmp so the two tools compose.
func newbieColorBytes(data []byte, check bool) ([]byte, bool, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, false, err
	}
	defer image.Close()
	opt, ok := image.OptionalHeader.(*pe.OptionalHeader32)
	if !ok || opt.ImageBase != 0x10000000 {
		return nil, false, fmt.Errorf("newbie colours require retail PE32 QQTSection")
	}
	if opt.SectionAlignment == 0 || opt.FileAlignment == 0 {
		return nil, false, fmt.Errorf("invalid newbie colour PE alignment")
	}
	var section *pe.Section
	end := uint32(0)
	for _, s := range image.Sections {
		if e := s.VirtualAddress + maxUint32(s.VirtualSize, s.Size); e > end {
			end = e
		}
		if s.Name == newbieColorSection {
			if section != nil {
				return nil, false, fmt.Errorf("duplicate newbie colour section")
			}
			section = s
		}
	}
	var rva uint32
	if section != nil {
		rva = section.VirtualAddress
	} else {
		rva = alignUint32(end, opt.SectionAlignment)
	}
	at, err := peRVAFileOffset(image, "QQTSection.dll", newbieColorSelectorRVA, uint32(len(newbieColorOriginalSelector)))
	if err != nil {
		return nil, false, err
	}
	current := data[at : at+uint32(len(newbieColorOriginalSelector))]
	if section != nil {
		if target, hasJmp := newbieSelectorTarget(data); hasJmp && target == rva+newbieColorCodeOffset {
			payload := newbieColorPayload(rva, false)
			// The section payload is self-describing; accept either fallback
			// variant and verify that the installed bytes are one of them.
			if bytes.Equal(data[section.Offset:section.Offset+uint32(len(payload))], payload) ||
				bytes.Equal(data[section.Offset:section.Offset+uint32(len(payload))], newbieColorPayload(rva, true)) {
				return data, true, nil
			}
			return nil, false, fmt.Errorf("newbie colour selector points at a foreign section payload")
		}
	}
	staffTitleFallback := false
	if !bytes.Equal(current, newbieColorOriginalSelector) {
		target, hasJmp := newbieSelectorTarget(data)
		if !hasJmp || target != staffStreamerColorDispRVA {
			return nil, false, fmt.Errorf("newbie colour selector has an unknown pre-image: %x", current)
		}
		if !allZeroOrNop(current[5:]) {
			return nil, false, fmt.Errorf("newbie colour selector staff-title tail is not padding")
		}
		staffTitleFallback = true
	}
	payload := newbieColorPayload(rva, staffTitleFallback)
	patchedSelector := newbieColorPatchBytes(rva)
	present := section != nil
	if present && (section.Characteristics != 0x60000020 || section.Size < uint32(len(payload)) ||
		section.VirtualSize != uint32(len(payload)) || rva%opt.SectionAlignment != 0 ||
		uint64(rva)+uint64(len(payload)) > uint64(opt.SizeOfImage) ||
		!bytes.Equal(data[section.Offset:section.Offset+uint32(len(payload))], payload)) {
		return nil, false, fmt.Errorf("newbie colour section differs from owned payload")
	}
	if !present && !bytes.Equal(current, newbieColorOriginalSelector) && !staffTitleFallback {
		return nil, false, fmt.Errorf("newbie colour selector pre-image mismatch")
	}
	if present {
		return nil, false, fmt.Errorf("newbie colour section exists but selector is not installed")
	}
	if check {
		return nil, false, fmt.Errorf("newbie colour patch missing")
	}
	raw := alignUint32(uint32(len(data)), opt.FileAlignment)
	peAt := binary.LittleEndian.Uint32(data[0x3c:0x40])
	opAt := peAt + 24
	table := opAt + uint32(image.FileHeader.SizeOfOptionalHeader)
	hdr := table + uint32(len(image.Sections))*40
	if hdr+40 > opt.SizeOfHeaders || hdr+40 > uint32(len(data)) || !allZero(data[hdr:hdr+40]) {
		return nil, false, fmt.Errorf("no empty newbie colour section header")
	}
	size := alignUint32(uint32(len(payload)), opt.FileAlignment)
	out := append([]byte{}, data...)
	out = append(out, make([]byte, int(raw+size)-len(out))...)
	copy(out[raw:], payload)
	header := out[hdr : hdr+40]
	copy(header, []byte(newbieColorSection))
	binary.LittleEndian.PutUint32(header[8:12], uint32(len(payload)))
	binary.LittleEndian.PutUint32(header[12:16], rva)
	binary.LittleEndian.PutUint32(header[16:20], size)
	binary.LittleEndian.PutUint32(header[20:24], raw)
	binary.LittleEndian.PutUint32(header[36:40], 0x60000020)
	binary.LittleEndian.PutUint16(out[peAt+6:peAt+8], image.FileHeader.NumberOfSections+1)
	binary.LittleEndian.PutUint32(out[opAt+56:opAt+60], alignUint32(rva+uint32(len(payload)), opt.SectionAlignment))
	binary.LittleEndian.PutUint32(out[opAt+64:opAt+68], 0)
	binary.LittleEndian.PutUint32(out[opAt+4:opAt+8], opt.SizeOfCode+size)
	copy(out[at:at+uint32(len(patchedSelector))], patchedSelector)
	return out, false, nil
}

func allZeroOrNop(data []byte) bool {
	for _, b := range data {
		if b != 0 && b != 0x90 && b != 0xCC {
			return false
		}
	}
	return true
}

func PatchStaticNewbieColors(path string) (NewbieColorPatchResult, error) {
	var result NewbieColorPatchResult
	before, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	after, already, err := newbieColorBytes(before, false)
	if err != nil {
		return result, err
	}
	result.Path = path
	result.BeforeSHA256 = fmt.Sprintf("%x", sha256.Sum256(before))
	result.AfterSHA256 = fmt.Sprintf("%x", sha256.Sum256(after))
	result.AlreadyPatched = already
	result.SelectorRVA = newbieColorSelectorRVA
	result.Colors = []string{"#32FF6B green", "#3B9BFF blue", "#B45CFF purple"}
	result.Behavior = "identity bits 0x200000/0x400000/0x800000 colour the existing QQTSection chat line; staff-title streamer/default dispatch is preserved when present; no server authority is derived from these bits"
	if section, sectionErr := peSectionHeaderFromBytes(after, newbieColorSection); sectionErr == nil {
		result.SectionRVA = section
	}
	if !already {
		if err = os.WriteFile(path, after, 0o755); err != nil {
			return result, err
		}
	}
	return result, nil
}

func CheckStaticNewbieColors(path string) (NewbieColorPatchResult, error) {
	var result NewbieColorPatchResult
	data, err := os.ReadFile(path)
	if err != nil {
		return result, err
	}
	if _, _, err = newbieColorBytes(data, true); err != nil {
		return result, err
	}
	result.Path = path
	result.AlreadyPatched = true
	result.SelectorRVA = newbieColorSelectorRVA
	result.Colors = []string{"#32FF6B green", "#3B9BFF blue", "#B45CFF purple"}
	if section, sectionErr := peSectionHeaderFromBytes(data, newbieColorSection); sectionErr == nil {
		result.SectionRVA = section
	}
	return result, nil
}

func peSectionHeaderFromBytes(data []byte, name string) (uint32, error) {
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	defer image.Close()
	for _, s := range image.Sections {
		if s.Name == name {
			return s.VirtualAddress, nil
		}
	}
	return 0, fmt.Errorf("section %s not found", name)
}
