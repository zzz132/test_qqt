package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/hex"
	"fmt"
	"os"
)

const (
	ResizableWindowStyleRVA   uint32 = 0x2B57A
	ResizableWindowWndProcRVA uint32 = 0x2B4A7
	ResizableWindowCaveRVA    uint32 = 0x223800
)

var (
	resizableStyleFixed         = mustResizableHex("c785a8fdffff00000a82")
	resizableStyleButtons       = mustResizableHex("c785a8fdffff0000cf82")
	resizableStyleLockedCaption = mustResizableHex("c785a8fdffff0000c482")
	resizableStyleLocked        = mustResizableHex("c785a8fdffff00000482")
	resizableWndProcOriginal    = mustResizableHex("c785b0fdffffe9f34000")
	resizableWndProcHooked      = mustResizableHex("c785b0fdffff00386200")
	resizableCavePrevious       = mustResizableHex("817c2408140200000f85160100005356578b74241c8b7c2410833d4001860000756083ec408d04245057ff15082586008d4424105057ff15682486008b4424182b442410a3440186008b4c24082b0c2429c1890d4c0186008b44241c2b442414a3480186008b4c240c2b4c240429c1890d50018600c705400186000100000083c4408b46082b062b054c01860089c38b460c2b46042b05500186008b4c241883f901741783f902741289c7f72544018600f7354801860089c3eb1289df89d8f72548018600f7354401860089c7031d4c018600033d5001860083f901741383f904740e83f90774098b0601d8894608eb078b460829d8890683f903741483f904740f83f905740a8b460401f889460ceb088b460c29f8894604b8010000005f5e5bc21000e9c0badeff")
	resizableCaveHooked         = mustResizableHex("608b0d600186008b4424288b54242cc1e0100fb7d209d083e17f89048d640186004183e17f890d600186008b54242883fa4675518b5424308b4218a90100000075438b42108b4a14a368038600890d6c038600a17003860085c074298b0d7403860085c9741f817a10200300007516817a1458020000750d3d200300007406894210894a14618b4424083d140200000f84e60000003d83000000740c3d840000007411e941bbdeff837c240c0074f431c0c21000535683ec108d042450ff742420ff15082586008b7424280fbfce0fbf54242a31db89c82b042483f8087f0383cb018b44240829c883f8087f0383cb0289d02b44240483f8087f0383cb048b44240c29d083f8087f0383cb0885db746183fb05742583fb06742783fb09742983fb0a742b83fb01742d83fb02742f83fb047431b80f000000eb2fb80d000000eb28b80e000000eb21b810000000eb1ab811000000eb13b80a000000eb0cb80b000000eb05b80c00000083c4105e5bc2100083c4105e5be96ebadeff5356578b74241c8b7c2410833d4001860000756083ec408d04245057ff15082586008d4424105057ff15682486008b4424182b442410a3440186008b4c24082b0c2429c1890d4c0186008b44241c2b442414a3480186008b4c240c2b4c240429c1890d50018600c705400186000100000083c4408b46082b062b054c01860089c38b460c2b46042b05500186008b4c241883f901741783f902741289c7f72544018600f7354801860089c3eb1289df89d8f72548018600f7354401860089c7031d4c018600033d50018600891d70038600893d7403860083f901741383f904740e83f90774098b0601d8894608eb078b460829d8890683f903741483f904740f83f905740a8b460401f889460ceb088b460c29f8894604b8010000005f5e5bc21000")
)

type ResizableWindowSiteResult struct {
	Name           string `json:"name"`
	RVA            string `json:"rva"`
	FileOffset     string `json:"file_offset"`
	OriginalBytes  string `json:"original_bytes"`
	PatchedBytes   string `json:"patched_bytes"`
	AlreadyPatched bool   `json:"already_patched"`
}

type ResizableWindowPatchResult struct {
	Path           string                      `json:"path"`
	BeforeSHA256   string                      `json:"before_sha256"`
	AfterSHA256    string                      `json:"after_sha256"`
	AlreadyPatched bool                        `json:"already_patched"`
	Behavior       string                      `json:"behavior"`
	MetadataPath   string                      `json:"metadata_path,omitempty"`
	MetadataSHA256 string                      `json:"metadata_sha256,omitempty"`
	Sites          []ResizableWindowSiteResult `json:"sites"`
}

type resizableWindowSite struct {
	name      string
	rva       uint32
	originals [][]byte
	patched   []byte
}

func resizableWindowSites() []resizableWindowSite {
	return []resizableWindowSite{
		{name: "borderless-resizable-style", rva: ResizableWindowStyleRVA, originals: [][]byte{resizableStyleFixed, resizableStyleButtons, resizableStyleLockedCaption}, patched: resizableStyleLocked},
		{name: "window-procedure-hook", rva: ResizableWindowWndProcRVA, originals: [][]byte{resizableWndProcOriginal}, patched: resizableWndProcHooked},
		{name: "aspect-locked-resize-handler", rva: ResizableWindowCaveRVA, originals: [][]byte{bytes.Repeat([]byte{0xCC}, len(resizableCaveHooked)), resizableCavePrevious}, patched: resizableCaveHooked},
	}
}

func PatchStaticResizableWindow(path string) (ResizableWindowPatchResult, error) {
	data, image, result, err := loadResizableWindow(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	writes, allPatched, err := inspectResizableWindow(data, image, &result)
	if err != nil {
		return result, err
	}
	result.AlreadyPatched = allPatched
	if !allPatched {
		for _, write := range writes {
			copy(data[write.offset:write.offset+uint32(len(write.data))], write.data)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			return result, fmt.Errorf("write resizable-window patched Client.exe: %w", err)
		}
	}
	result.AfterSHA256 = sha256Hex(data)
	return result, nil
}

func CheckStaticResizableWindow(path string) (ResizableWindowPatchResult, error) {
	data, image, result, err := loadResizableWindow(path)
	if err != nil {
		return result, err
	}
	defer image.Close()
	_, allPatched, err := inspectResizableWindow(data, image, &result)
	if err != nil {
		return result, err
	}
	result.AlreadyPatched = allPatched
	result.AfterSHA256 = result.BeforeSHA256
	if !allPatched {
		return result, fmt.Errorf("Client.exe resizable-window patch is incomplete")
	}
	return result, nil
}

type resizableWindowWrite struct {
	offset uint32
	data   []byte
}

func loadResizableWindow(path string) ([]byte, *pe.File, ResizableWindowPatchResult, error) {
	result := ResizableWindowPatchResult{Path: path, Behavior: "borderless four-edge resizing, 4:3 aspect lock, persistent user size, and direct eight-pixel edge hit testing"}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, result, fmt.Errorf("read Client.exe image: %w", err)
	}
	result.BeforeSHA256 = sha256Hex(data)
	image, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return nil, nil, result, fmt.Errorf("parse Client.exe PE: %w", err)
	}
	if image.FileHeader.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		image.Close()
		return nil, nil, result, fmt.Errorf("Client.exe machine 0x%X is not x86", image.FileHeader.Machine)
	}
	return data, image, result, nil
}

func inspectResizableWindow(data []byte, image *pe.File, result *ResizableWindowPatchResult) ([]resizableWindowWrite, bool, error) {
	result.Sites = nil
	var writes []resizableWindowWrite
	allPatched := true
	for _, site := range resizableWindowSites() {
		offset, err := peRVAFileOffset(image, "Client.exe", site.rva, uint32(len(site.patched)))
		if err != nil {
			return nil, false, err
		}
		current := data[offset : offset+uint32(len(site.patched))]
		alreadyPatched := bytes.Equal(current, site.patched)
		if !alreadyPatched {
			recognized := false
			for _, original := range site.originals {
				if len(original) <= len(current) && bytes.Equal(current[:len(original)], original) {
					recognized = true
					break
				}
			}
			if !recognized {
				return nil, false, fmt.Errorf("Client.exe %s signature mismatch at RVA 0x%X: got %X", site.name, site.rva, current)
			}
			allPatched = false
			writes = append(writes, resizableWindowWrite{offset: offset, data: append([]byte(nil), site.patched...)})
		}
		result.Sites = append(result.Sites, ResizableWindowSiteResult{
			Name: site.name, RVA: fmt.Sprintf("0x%X", site.rva), FileOffset: fmt.Sprintf("0x%X", offset),
			OriginalBytes: hex.EncodeToString(site.originals[0]), PatchedBytes: hex.EncodeToString(site.patched), AlreadyPatched: alreadyPatched,
		})
	}
	return writes, allPatched, nil
}

func mustResizableHex(value string) []byte {
	decoded, err := hex.DecodeString(value)
	if err != nil {
		panic(err)
	}
	return decoded
}
