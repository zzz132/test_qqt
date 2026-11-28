package contests

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"qqtang/internal/game/scenedata"
)

const sceneArchiveMagic = "QQTCONTEST2\n"
const SceneReplayFormat = "scene-v2"

func archiveRecordLimit(scene bool, kind byte) int {
	if scene && (kind == 'A' || kind == 'S') {
		return scenedata.MaxAsset
	}
	return maximumRecordBytes
}

func newSceneArchive(root, id string, metadata []byte) (*Archive, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(root, id+".partial")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	a := &Archive{file: file, buffer: bufio.NewWriterSize(file, 64*1024), digest: sha256.New(), path: path, scene: true, sceneAssets: map[string]int{}}
	if _, err = a.write([]byte(sceneArchiveMagic)); err == nil {
		err = a.record('M', 0, metadata)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return a, nil
}

func (a *Archive) SceneFormat() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.scene
}
func (r *Replay) SceneFormat() bool { return r.scene }

// Scene commits one complete drawing snapshot and only the materials it has
// not already written. Every referenced material must validate before any
// record is appended. No JPEG/framebuffer data enters a scene archive.
func (a *Archive) Scene(elapsed uint32, encoded []byte, assets map[string][]byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if (!a.scene && !a.negotiating) || a.closed {
		return fmt.Errorf("not an open scene archive")
	}
	raw, err := scenedata.Inflate(encoded, scenedata.MaxFrame)
	if err != nil {
		return err
	}
	_, refs, err := scenedata.ValidateFrame(raw)
	if err != nil {
		return err
	}
	if a.frames > 0 && elapsed < a.lastFrame {
		return fmt.Errorf("out of order scene snapshot")
	}
	type material struct {
		key     string
		encoded []byte
		pixels  int
	}
	pending := []material{}
	bytes := a.sceneAssetBytes
	activePixels := 0
	for _, key := range refs {
		if a.sceneAssets[key] > 0 {
			activePixels += a.sceneAssets[key]
			continue
		}
		data, found := assets[key]
		if !found {
			return fmt.Errorf("scene material %s missing", key)
		}
		actual, asset, err := scenedata.DecodeAsset(data)
		if err != nil || actual != key {
			return fmt.Errorf("scene material digest mismatch")
		}
		bytes += len(asset.Compressed)
		activePixels += asset.Pixels
		pending = append(pending, material{key, asset.Compressed, asset.Pixels})
	}
	if len(a.sceneAssets)+len(pending) > 4096 || bytes > 16*1024*1024 || activePixels > 32*1024*1024 {
		return fmt.Errorf("scene archive material limit")
	}
	if err := a.selectFormatLocked(true); err != nil {
		return err
	}
	for _, asset := range pending {
		if err = a.record('A', elapsed, asset.encoded); err != nil {
			return err
		}
		a.sceneAssets[asset.key] = asset.pixels
		a.sceneAssetBytes += len(asset.encoded)
	}
	if err = a.record('S', elapsed, encoded); err != nil {
		return err
	}
	if a.frames == 0 {
		a.firstFrame = elapsed
	} else if elapsed-a.lastFrame > a.maxFrameGap {
		a.maxFrameGap = elapsed - a.lastFrame
	}
	a.frames++
	a.lastFrame = elapsed
	return nil
}

func OpenReplayContext(ctx context.Context, root, id, expectedSHA string) (*Replay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ValidID(id) || len(expectedSHA) != 64 {
		return nil, fmt.Errorf("invalid replay identity")
	}
	file, err := os.Open(filepath.Join(root, id+".qcr"))
	if err != nil {
		return nil, err
	}
	var magic [12]byte
	_, err = io.ReadFull(file, magic[:])
	file.Close()
	if err != nil {
		return nil, err
	}
	if string(magic[:]) != sceneArchiveMagic {
		return openLegacyReplayContext(ctx, root, id, expectedSHA)
	}
	return openSceneReplayContext(ctx, root, id, expectedSHA)
}

func openSceneReplayContext(ctx context.Context, root, id, expectedSHA string) (*Replay, error) {
	file, err := os.Open(filepath.Join(root, id+".qcr"))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Replay, error) { file.Close(); return nil, err }
	digest := sha256.New()
	if _, err = io.Copy(digest, contestContextReader{ctx: ctx, source: file}); err != nil {
		return fail(err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != expectedSHA {
		return fail(fmt.Errorf("scene archive checksum mismatch"))
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	magic := make([]byte, len(sceneArchiveMagic))
	if _, err = io.ReadFull(file, magic); err != nil || string(magic) != sceneArchiveMagic {
		return fail(fmt.Errorf("scene archive magic"))
	}
	r := &Replay{File: file, index: -1, scene: true, assets: map[string]archivedFrame{}, references: map[uint32][]string{}}
	pixels := map[string]int{}
	assetBytes := 0
	sequence := uint32(0)
	finished := false
	for {
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		var header [13]byte
		if _, err = io.ReadFull(file, header[:]); err == io.EOF {
			break
		} else if err != nil {
			return fail(err)
		}
		elapsed, seq, size := binary.BigEndian.Uint32(header[1:5]), binary.BigEndian.Uint32(header[5:9]), binary.BigEndian.Uint32(header[9:13])
		if finished || seq != sequence+1 || size > uint32(archiveRecordLimit(true, header[0])) {
			return fail(fmt.Errorf("invalid scene archive record"))
		}
		if seq == 1 && header[0] != 'M' {
			return fail(fmt.Errorf("scene archive needs metadata first"))
		}
		sequence = seq
		offset, _ := file.Seek(0, io.SeekCurrent)
		payload := make([]byte, size)
		if _, err = io.ReadFull(file, payload); err != nil {
			return fail(err)
		}
		switch header[0] {
		case 'M':
			var mode struct {
				Format string `json:"replay_format"`
			}
			if seq != 1 || elapsed != 0 || json.Unmarshal(payload, &mode) != nil || mode.Format != SceneReplayFormat {
				return fail(fmt.Errorf("invalid scene metadata"))
			}
			r.Metadata = payload
		case 'A':
			key, asset, err := scenedata.DecodeAsset(payload)
			if err != nil {
				return fail(err)
			}
			if _, exists := r.assets[key]; exists {
				return fail(fmt.Errorf("duplicate scene material"))
			}
			assetBytes += len(payload)
			if len(r.assets) >= 4096 || assetBytes > 16*1024*1024 {
				return fail(fmt.Errorf("archive materials exceed bounds"))
			}
			pixels[key] = asset.Pixels
			r.assets[key] = archivedFrame{elapsed, offset, size, seq}
		case 'S':
			raw, err := scenedata.Inflate(payload, scenedata.MaxFrame)
			if err != nil {
				return fail(err)
			}
			_, refs, err := scenedata.ValidateFrame(raw)
			if err != nil {
				return fail(err)
			}
			activePixels := 0
			for _, key := range refs {
				if _, ok := r.assets[key]; !ok {
					return fail(fmt.Errorf("scene archive references missing material"))
				}
				activePixels += pixels[key]
			}
			if activePixels > 32*1024*1024 {
				return fail(fmt.Errorf("scene active materials exceed bounds"))
			}
			if len(r.frames) > 0 && elapsed < r.frames[len(r.frames)-1].elapsed {
				return fail(fmt.Errorf("scene archive clock reversed"))
			}
			r.frames = append(r.frames, archivedFrame{elapsed, offset, size, seq})
			r.references[seq] = refs
		case 'E':
			if !json.Valid(payload) {
				return fail(fmt.Errorf("invalid scene event"))
			}
		case 'Z':
			if !json.Valid(payload) {
				return fail(fmt.Errorf("invalid scene trailer"))
			}
			finished = true
		default:
			return fail(fmt.Errorf("unsupported scene archive record"))
		}
	}
	if !finished || len(r.Metadata) == 0 || len(r.frames) == 0 {
		return fail(fmt.Errorf("scene archive has no finished drawing stream"))
	}
	return r, nil
}

type SceneBlob struct {
	Kind     byte
	Sequence uint32
	Encoded  []byte
}

// SceneFrame supplies complete materials before the selected full snapshot.
// The transport keeps its own material IDs; every new viewer gets the full
// dependency set even when playback starts after the first scene.
func (r *Replay) SceneFrame(elapsed uint32, known map[string]bool) ([]SceneBlob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.scene {
		return nil, fmt.Errorf("not a drawing-data replay")
	}
	index := r.index
	if index < 0 {
		index = 0
	}
	for index+1 < len(r.frames) && r.frames[index+1].elapsed <= elapsed {
		index++
	}
	frame := r.frames[index]
	if frame.elapsed > elapsed || index == r.index {
		return nil, nil
	}
	load := func(record archivedFrame) ([]byte, error) {
		data := make([]byte, record.size)
		_, err := r.File.ReadAt(data, record.offset)
		return data, err
	}
	out := []SceneBlob{}
	for _, key := range r.references[frame.sequence] {
		if known[key] {
			continue
		}
		data, err := load(r.assets[key])
		if err != nil {
			return nil, err
		}
		out = append(out, SceneBlob{'A', frame.sequence, data})
		known[key] = true
	}
	data, err := load(frame)
	if err != nil {
		return nil, err
	}
	out = append(out, SceneBlob{'S', frame.sequence, data})
	r.index = index
	return out, nil
}

// Opening-second buffering: a new viewer prepares the materials first
// referenced inside this recorded window before its timeline starts. The
// compressed budget keeps the preroll bounded; anything beyond it streams
// during playback without changing the recorded timeline.
const sceneWarmupWindowMS = 2000
const sceneWarmupBudget = 4 * 1024 * 1024

// SceneMaterialsAhead returns materials first referenced by the snapshots
// inside the opening window so a viewer can buffer them before the recorded
// clock starts. It never advances the delivered index and stops at budget;
// the remaining materials keep arriving with their own snapshots.
func (r *Replay) SceneMaterialsAhead(windowMS uint32, budget int, known map[string]bool) ([]SceneBlob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.scene {
		return nil, fmt.Errorf("not a drawing-data replay")
	}
	if len(r.frames) == 0 || budget <= 0 {
		return nil, nil
	}
	limit := r.frames[0].elapsed + windowMS
	out, prepared := []SceneBlob{}, 0
	queued := map[string]bool{}
	for _, frame := range r.frames {
		if frame.elapsed > limit {
			break
		}
		for _, key := range r.references[frame.sequence] {
			if known[key] || queued[key] {
				continue
			}
			record, found := r.assets[key]
			if !found {
				return nil, fmt.Errorf("scene archive references missing material")
			}
			if prepared+int(record.size) > budget {
				return out, nil
			}
			data := make([]byte, record.size)
			if _, err := r.File.ReadAt(data, record.offset); err != nil {
				return nil, err
			}
			out = append(out, SceneBlob{'A', frame.sequence, data})
			queued[key], known[key] = true, true
			prepared += int(record.size)
		}
	}
	return out, nil
}

// SceneStream keeps the existing <64 KiB QSV1 envelope. Assets and snapshots
// are compressed and fragmented; an old viewer cannot accidentally decode
// them as JPEG. All time queries are server-owned replay clock values.
type SceneStream struct {
	mu        sync.Mutex
	replay    *Replay
	known     map[string]bool
	pending   []SceneBlob
	offset    int
	started   time.Time
	preroll   bool          // opening materials were requested before the clock
	paused    time.Duration // material transfer time excluded from playback
	last      time.Time     // previous ChunkAt request time
	material  bool          // the previous answer was a material fragment
	dataState *serverDataStreamState
}

func NewSceneStream(replay *Replay) *SceneStream {
	return &SceneStream{replay: replay, known: map[string]bool{}}
}
func (s *SceneStream) Chunk(elapsed uint32) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chunkLocked(elapsed)
}

func (s *SceneStream) ChunkAt(now time.Time, length uint32) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Materials are a prerequisite for the snapshot that references them, not
	// playback. Excluding their transfer keeps the recorded clock from moving
	// past frames that are only waiting for their own dependencies.
	if s.material && !s.last.IsZero() && now.After(s.last) {
		s.paused += now.Sub(s.last)
	}
	s.last = now
	elapsed := s.replay.frames[0].elapsed
	if !s.started.IsZero() {
		delta := now.Sub(s.started) - s.paused
		if delta > 0 {
			value := uint64(elapsed) + uint64(delta.Milliseconds())
			if value > uint64(length) {
				value = uint64(length)
			}
			elapsed = uint32(value)
		}
	}
	out, err := s.chunkLocked(elapsed)
	if err == nil && len(out) >= 3 && out[0] == 'C' && out[1] == 'S' && out[2]&1 != 0 && s.started.IsZero() {
		s.started = now
		s.paused = 0
		s.material = false
		s.last = now
		return out, err
	}
	s.material = err == nil && len(out) >= 2 && out[0] == 'C' && out[1] == 'A'
	return out, err
}

func (s *SceneStream) chunkLocked(elapsed uint32) ([]byte, error) {
	// Buffer the materials first referenced by the opening seconds before the
	// recorded timeline starts. Cold resources are playback preparation, so a
	// new viewer does not lose those frames while they download; the byte
	// budget keeps the preroll bounded and the rest streams during playback.
	if len(s.pending) == 0 && !s.preroll && s.started.IsZero() {
		s.preroll = true
		warm, err := s.replay.SceneMaterialsAhead(sceneWarmupWindowMS, sceneWarmupBudget, s.known)
		if err != nil {
			return nil, err
		}
		s.pending, s.offset = warm, 0
	}
	if len(s.pending) == 0 {
		var err error
		s.pending, err = s.replay.SceneFrame(elapsed, s.known)
		if err != nil {
			return nil, err
		}
		s.offset = 0
	}
	if len(s.pending) == 0 {
		return []byte{'W'}, nil
	}
	blob := s.pending[0]
	end := s.offset + 58000
	if end > len(blob.Encoded) {
		end = len(blob.Encoded)
	}
	flags := byte(2)
	if blob.Kind == 'S' && end == len(blob.Encoded) {
		flags = 1
	}
	out := []byte{'C', blob.Kind, flags}
	out = binary.BigEndian.AppendUint32(out, blob.Sequence)
	out = binary.BigEndian.AppendUint32(out, uint32(len(blob.Encoded)))
	out = binary.BigEndian.AppendUint32(out, uint32(s.offset))
	out = append(out, blob.Encoded[s.offset:end]...)
	s.offset = end
	if end == len(blob.Encoded) {
		s.pending = s.pending[1:]
		s.offset = 0
	}
	return out, nil
}
