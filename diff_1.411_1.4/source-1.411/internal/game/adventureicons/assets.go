// Package adventureicons stages the independent level 31..40 courage medals.
//
// Levels 31..38 keep their single retail-format frame.  The approved 39/40
// medals are eight-frame resources: every frame shares one 25x25 canvas, one
// geometry and one alpha silhouette, and only polished gem/gold pixels change
// brightness.  The manifest, the native keys and the HD index must form a
// closed loop, so a silently dropped or duplicated frame is a hard error.
package adventureicons

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petassets"
)

//go:embed resources
var payload embed.FS

// Retained shipped 20px images support an exact, auditable upgrade allowlist.
//
//go:embed previous20
var previous20 embed.FS

// Superseded v3 39/40 images (single frame, 25px) allow the same exact-match
// upgrade without accepting arbitrary third-party art.
//
//go:embed previous-top
var previousTopFS embed.FS

type Source struct {
	Level  int    `json:"level"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	SchemaVersion int               `json:"schema_version"`
	Levels        []int             `json:"levels"`
	Frames        map[string]int    `json:"frames"`
	Files         map[string]string `json:"files"`
	Sources       []Source          `json:"sources"`
}

type priorManifest struct {
	SchemaVersion int               `json:"schema_version"`
	Levels        []int             `json:"levels"`
	Files         map[string]string `json:"files"`
}

type frameIndex struct {
	key     [32]byte
	digest  string
	level   int
	frame   int
	logical int
	upload  int
}

func Resource(path string) ([]byte, error) { return payload.ReadFile("resources/" + path) }

func manifestPath(level int) string  { return fmt.Sprintf("object/ui/level/adventure/%03d.img", level) }
func planePath(digest string) string { return "res/qqt-hd/pixels/" + digest + ".bin" }

func Validate() (Manifest, error) {
	var m Manifest
	data, err := Resource("manifest.json")
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if m.SchemaVersion != 2 {
		return m, fmt.Errorf("unsupported adventure icon manifest schema %d", m.SchemaVersion)
	}
	if len(m.Levels) != 10 {
		return m, fmt.Errorf("invalid adventure icon inventory")
	}
	for i, level := range m.Levels {
		if level != 31+i {
			return m, fmt.Errorf("invalid adventure level %d", level)
		}
		if m.Frames[fmt.Sprint(level)] < 1 || m.Frames[fmt.Sprint(level)] > 32 {
			return m, fmt.Errorf("invalid declared frame count for level %d", level)
		}
		if m.Files[manifestPath(level)] == "" {
			return m, fmt.Errorf("missing adventure level %d", level)
		}
	}
	index, err := Resource("res/qqt-hd/index.bin")
	if err != nil {
		return m, err
	}
	records, err := parseIndex(index)
	if err != nil {
		return m, err
	}
	referenced := map[string]bool{"res/qqt-hd/index.bin": true}
	seen := map[[32]byte]frameIndex{}
	seenPlane := map[string]frameIndex{}
	for _, level := range m.Levels {
		rel := manifestPath(level)
		referenced[rel] = true
		raw, err := Resource(rel)
		if err != nil {
			return m, err
		}
		if err = itemcatalog.ValidateDIMG(raw, false); err != nil {
			return m, err
		}
		frames, err := parseFrames(raw)
		if err != nil {
			return m, fmt.Errorf("%s: %w", rel, err)
		}
		if len(frames) != m.Frames[fmt.Sprint(level)] {
			return m, fmt.Errorf("%s: %d frames, manifest declares %d", rel, len(frames), m.Frames[fmt.Sprint(level)])
		}
		wantAlpha := string(frames[0].alpha)
		for i, f := range frames {
			if string(f.alpha) != wantAlpha {
				return m, fmt.Errorf("%s: frame %d changed the alpha silhouette", rel, i)
			}
			for _, a := range f.alpha {
				if a != 0 && a != 32 {
					return m, fmt.Errorf("%s: frame %d alpha halo", rel, i)
				}
			}
			for y := 0; y < 25; y++ {
				for x := 0; x < 25; x++ {
					if (x == 0 || x == 24 || y == 0 || y == 24) && f.alpha[y*25+x] != 0 {
						return m, fmt.Errorf("%s: frame %d touches the clipping edge", rel, i)
					}
				}
			}
			key := nativeKey(f.plane, f.alpha)
			record, ok := records[key]
			if !ok {
				return m, fmt.Errorf("%s: frame %d has no HD record", rel, i)
			}
			if record.logical != 25 || record.upload != 50 {
				return m, fmt.Errorf("%s: frame %d has %dx%d/%dx%d HD dims", rel, i, record.logical, record.logical, record.upload, record.upload)
			}
			if prior, dup := seen[key]; dup {
				return m, fmt.Errorf("native key of %s frame %d collides with level %d frame %d",
					rel, i, prior.level, prior.frame)
			}
			seen[key] = frameIndex{key: key, digest: record.digest, level: level, frame: i}
			if prior, dup := seenPlane[record.digest]; dup {
				return m, fmt.Errorf("%s frame %d reuses the HD plane of level %d frame %d",
					rel, i, prior.level, prior.frame)
			}
			seenPlane[record.digest] = seen[key]
			relPlane := planePath(record.digest)
			plane, err := Resource(relPlane)
			if err != nil {
				return m, err
			}
			sum := sha256.Sum256(plane)
			if hex.EncodeToString(sum[:]) != record.digest {
				return m, fmt.Errorf("HD plane digest mismatch: %s", relPlane)
			}
			if len(plane) != 16+50*50*4 || string(plane[:8]) != "QTHDPIX1" ||
				binary.LittleEndian.Uint32(plane[8:12]) != 50 || binary.LittleEndian.Uint32(plane[12:16]) != 50 {
				return m, fmt.Errorf("invalid HD plane %s", relPlane)
			}
			referenced[relPlane] = true
		}
	}
	// Every index record must belong to a declared frame: an extra record
	// would ship an unreachable HD plane (or a stale superseded key).
	if err := indexCoversExactly(records, seen); err != nil {
		return m, err
	}
	// The manifest file set must equal the referenced set exactly: no orphan
	// records, no undeclared plane, no missing bitmap.
	for path, want := range m.Files {
		if filepath.IsAbs(path) || strings.Contains(path, "..") || strings.ContainsAny(path, "\\:") {
			return m, fmt.Errorf("unsafe resource path %q", path)
		}
		if !referenced[path] {
			return m, fmt.Errorf("manifest lists unreferenced file %s", path)
		}
		raw, err := Resource(path)
		if err != nil {
			return m, err
		}
		sum := sha256.Sum256(raw)
		if hex.EncodeToString(sum[:]) != want {
			return m, fmt.Errorf("checksum mismatch: %s", path)
		}
	}
	for path := range referenced {
		if _, ok := m.Files[path]; !ok {
			return m, fmt.Errorf("referenced file missing from manifest: %s", path)
		}
	}
	return m, nil
}

type dimgFrame struct {
	plane []byte
	alpha []byte
}

func parseFrames(raw []byte) ([]dimgFrame, error) {
	if len(raw) < 40 || string(raw[:8]) != "QQF\x1aDIMG" {
		return nil, fmt.Errorf("not a QQF/DIMG file")
	}
	version := binary.LittleEndian.Uint32(raw[8:12])
	headerSize := binary.LittleEndian.Uint32(raw[12:16])
	count := binary.LittleEndian.Uint32(raw[16:20])
	directions := binary.LittleEndian.Uint32(raw[20:24])
	width := binary.LittleEndian.Uint32(raw[32:36])
	height := binary.LittleEndian.Uint32(raw[36:40])
	if version != 0x10000 || headerSize != 24 || directions != 1 || width != 25 || height != 25 {
		return nil, fmt.Errorf("unexpected DIMG header %x size=%d %dx%d dirs=%d", version, headerSize, width, height, directions)
	}
	if count < 1 || count > 32 {
		return nil, fmt.Errorf("unexpected frame count %d", count)
	}
	at := 40
	frames := make([]dimgFrame, 0, count)
	for i := 0; i < int(count); i++ {
		if at+28 > len(raw) {
			return nil, fmt.Errorf("truncated frame header %d", i)
		}
		x := int32(binary.LittleEndian.Uint32(raw[at+4:]))
		y := int32(binary.LittleEndian.Uint32(raw[at+8:]))
		mode := binary.LittleEndian.Uint32(raw[at+12:])
		w := binary.LittleEndian.Uint32(raw[at+16:])
		h := binary.LittleEndian.Uint32(raw[at+20:])
		stride := binary.LittleEndian.Uint32(raw[at+24:])
		if x != 0 || y != 0 || mode != 3 || w != 25 || h != 25 || stride != 50 {
			return nil, fmt.Errorf("frame %d is not a 25x25 RGB565 plane at 0,0", i)
		}
		at += 28
		planeSize := int(w * h * 2)
		if at+planeSize+int(w*h) > len(raw) {
			return nil, fmt.Errorf("truncated frame %d", i)
		}
		frames = append(frames, dimgFrame{plane: raw[at : at+planeSize], alpha: raw[at+planeSize : at+planeSize+int(w*h)]})
		at += planeSize + int(w*h)
	}
	if at != len(raw) {
		return nil, fmt.Errorf("trailing bytes after frames")
	}
	return frames, nil
}

// nativeKey hashes the RGB565 plane followed by the alpha plane, matching the
// encoder that produced every shipped record.
// indexCoversExactly rejects an HD index that carries records no frame
// references; MergeIndex alone only checks record shape and key uniqueness.
func indexCoversExactly(records, referenced map[[32]byte]frameIndex) error {
	if len(records) != len(referenced) {
		return fmt.Errorf("HD index has %d records but %d frames reference one", len(records), len(referenced))
	}
	for key := range records {
		if _, ok := referenced[key]; !ok {
			return fmt.Errorf("HD index record %x is not referenced by any frame", key[:8])
		}
	}
	return nil
}

func nativeKey(plane, alpha []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte("QQTHDS01"))
	var head [12]byte
	binary.LittleEndian.PutUint32(head[0:], 3)
	binary.LittleEndian.PutUint32(head[4:], 25)
	binary.LittleEndian.PutUint32(head[8:], 25)
	h.Write(head[:])
	h.Write(plane)
	h.Write(alpha)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func parseIndex(data []byte) (map[[32]byte]frameIndex, error) {
	if _, err := petassets.MergeIndex(nil, data); err != nil {
		return nil, err
	}
	count := int(binary.LittleEndian.Uint32(data[8:12]))
	records := make(map[[32]byte]frameIndex, count)
	for off := 12; off < len(data); off += 80 {
		record := data[off : off+80]
		logicalWidth := int(binary.LittleEndian.Uint32(record[32:36]))
		logicalHeight := int(binary.LittleEndian.Uint32(record[36:40]))
		uploadWidth := int(binary.LittleEndian.Uint32(record[40:44]))
		uploadHeight := int(binary.LittleEndian.Uint32(record[44:48]))
		// MergeIndex only enforces the 2x relation, so a non-square or
		// wrongly sized record must be rejected here.
		if logicalWidth != 25 || logicalHeight != 25 || uploadWidth != 50 || uploadHeight != 50 {
			return nil, fmt.Errorf("HD record is %dx%d/%dx%d, want 25x25/50x50",
				logicalWidth, logicalHeight, uploadWidth, uploadHeight)
		}
		var key [32]byte
		copy(key[:], record[:32])
		records[key] = frameIndex{
			key:     key,
			logical: logicalWidth,
			upload:  uploadWidth,
			digest:  hex.EncodeToString(record[48:]),
		}
	}
	return records, nil
}

// Install preserves old medals and shared HD records; preflight all collisions.
func Install(root string) (int, error) {
	m, err := Validate()
	if err != nil {
		return 0, err
	}
	var previous priorManifest
	oldManifest, err := previous20.ReadFile("previous20/manifest.json")
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(oldManifest, &previous); err != nil {
		return 0, err
	}
	var superseded priorManifest
	topManifest, err := previousTopFS.ReadFile("previous-top/manifest.json")
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(topManifest, &superseded); err != nil {
		return 0, err
	}
	staged := map[string][]byte{}
	for path := range m.Files {
		raw, e := Resource(path)
		if e != nil {
			return 0, e
		}
		prior, e := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if e != nil && !os.IsNotExist(e) {
			return 0, e
		}
		if path == "res/qqt-hd/index.bin" {
			prior, e = withoutPreviousBadgeIndex(prior)
			if e != nil {
				return 0, e
			}
			prior, e = withoutSupersededTopIndex(prior)
			if e != nil {
				return 0, e
			}
			raw, e = petassets.MergeIndex(prior, raw)
			if e != nil {
				return 0, e
			}
		} else if e == nil && !bytes.Equal(prior, raw) {
			sum := sha256.Sum256(prior)
			known := hex.EncodeToString(sum[:])
			// Only these exact superseded generations may be upgraded: the
			// 20px v2 medals and the single-frame v3 39/40 tops.
			allowed := previous.Files[path] == known ||
				(superseded.Files[path] != "" && superseded.Files[path] == known)
			if !allowed {
				return 0, fmt.Errorf("adventure icon collision: %s", path)
			}
		}
		staged[path] = raw
	}
	paths := make([]string, 0, len(staged))
	for path := range staged {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	changed := 0
	for _, relative := range paths {
		path := filepath.Join(root, filepath.FromSlash(relative))
		raw := staged[relative]
		if prior, e := os.ReadFile(path); e == nil && bytes.Equal(prior, raw) {
			continue
		}
		if e := os.MkdirAll(filepath.Dir(path), 0755); e != nil {
			return changed, e
		}
		if e := writeAtomic(path, raw); e != nil {
			return changed, e
		}
		changed++
	}
	return changed, nil
}

// writeAtomic replaces the destination through a same-directory temporary
// file, so a hard-linked read-only asset tree is never written through.
func writeAtomic(path string, raw []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".qqt-rank-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if _, err = temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Remove only exact old badge records, retaining every unrelated UI/pet key.
// The original images/planes remain available for rollback.
func withoutPreviousBadgeIndex(existing []byte) ([]byte, error) {
	if len(existing) == 0 {
		return nil, nil
	}
	if _, err := petassets.MergeIndex(nil, existing); err != nil {
		return nil, err
	}
	old, err := previous20.ReadFile("previous20/index.bin")
	if err != nil {
		return nil, err
	}
	return withoutRecords(existing, old, "previous badge")
}

// withoutSupersededTopIndex drops the two v3 39/40 planes once their exact
// bytes matched the allowlist.  Everything else in the installed index stays.
func withoutSupersededTopIndex(existing []byte) ([]byte, error) {
	if len(existing) == 0 {
		return nil, nil
	}
	if _, err := petassets.MergeIndex(nil, existing); err != nil {
		return nil, err
	}
	old, err := previousTopFS.ReadFile("previous-top/index.bin")
	if err != nil {
		return nil, err
	}
	return withoutRecords(existing, old, "previous top-rank")
}

func withoutRecords(existing, superseded []byte, label string) ([]byte, error) {
	known := map[string][]byte{}
	for p := 12; p < len(superseded); p += 80 {
		known[string(superseded[p:p+32])] = superseded[p : p+80]
	}
	out := append([]byte{}, existing[:12]...)
	for p := 12; p < len(existing); p += 80 {
		record := existing[p : p+80]
		if prior, ok := known[string(record[:32])]; ok {
			if !bytes.Equal(record, prior) {
				return nil, fmt.Errorf("%s HD record changed", label)
			}
			continue
		}
		out = append(out, record...)
	}
	binary.LittleEndian.PutUint32(out[8:12], uint32((len(out)-12)/80))
	return out, nil
}
