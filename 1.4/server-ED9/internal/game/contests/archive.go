package contests

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	jpegcodec "image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const archiveMagic = "QQTCONTEST1\n"
const maximumRecordBytes = 65536

// Archive streams a public scene journal and its rendered viewport to disk.
// It never stores login packets, sockets, credentials or the desktop. The
// independent lock keeps image IO outside the account and room actor locks.
type Archive struct {
	mu                                 sync.Mutex
	file                               *os.File
	buffer                             *bufio.Writer
	digest                             hash.Hash
	path                               string
	sequence                           uint32
	frames, events                     uint32
	firstFrame, lastFrame, maxFrameGap uint32
	closed                             bool
	scene                              bool
	sceneAssets                        map[string]int
	sceneAssetBytes                    int
	negotiating                        bool
	pendingMetadata                    []byte
	pendingEvents                      []pendingArchiveEvent
	pendingBytes                       int
	validateViewport                   bool
}

type ArchiveSummary struct {
	SHA256            string `json:"sha256"`
	Frames            uint32 `json:"frames"`
	Events            uint32 `json:"events"`
	FirstFrameMS      uint32 `json:"first_frame_ms"`
	LastFrameMS       uint32 `json:"last_frame_ms"`
	MaximumFrameGapMS uint32 `json:"maximum_frame_gap_ms"`
	VideoComplete     bool   `json:"video_complete"`
}

func NewArchive(root, id string, metadata []byte) (*Archive, error) {
	if !ValidID(id) || len(metadata) > maximumRecordBytes || !json.Valid(metadata) {
		return nil, fmt.Errorf("invalid challenge archive header")
	}
	var mode struct {
		Format string `json:"replay_format"`
	}
	if err := json.Unmarshal(metadata, &mode); err != nil {
		return nil, err
	}
	if mode.Format == SceneReplayFormat {
		return newSceneArchive(root, id, metadata)
	}
	if mode.Format != "" && mode.Format != NegotiatedReplayFormat {
		return nil, fmt.Errorf("unsupported replay format")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(root, id+".partial")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	a := &Archive{file: f, buffer: bufio.NewWriterSize(f, 64*1024), digest: sha256.New(), path: path}
	if mode.Format == NegotiatedReplayFormat {
		a.negotiating = true
		a.validateViewport = true
		a.pendingMetadata = append([]byte(nil), metadata...)
		return a, nil
	}
	if _, err = a.write([]byte(archiveMagic)); err == nil {
		err = a.record('M', 0, metadata)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return a, nil
}

func (a *Archive) write(data []byte) (int, error) {
	n, err := a.buffer.Write(data)
	if n > 0 {
		_, _ = a.digest.Write(data[:n])
	}
	return n, err
}

func (a *Archive) record(kind byte, elapsed uint32, payload []byte) error {
	if a.closed || a.sequence == ^uint32(0) || len(payload) > archiveRecordLimit(a.scene, kind) {
		return fmt.Errorf("challenge archive closed or record too large")
	}
	a.sequence++
	var header [13]byte
	header[0] = kind
	binary.BigEndian.PutUint32(header[1:5], elapsed)
	binary.BigEndian.PutUint32(header[5:9], a.sequence)
	binary.BigEndian.PutUint32(header[9:13], uint32(len(payload)))
	if _, err := a.write(header[:]); err != nil {
		return err
	}
	_, err := a.write(payload)
	return err
}

func (a *Archive) Event(elapsed uint32, payload []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || len(payload) > maximumRecordBytes || !json.Valid(payload) {
		return fmt.Errorf("invalid challenge event")
	}
	if a.negotiating {
		if a.pendingBytes+len(payload) <= maximumPendingArchiveBytes {
			a.pendingEvents = append(a.pendingEvents, pendingArchiveEvent{elapsed, append([]byte(nil), payload...)})
			a.pendingBytes += len(payload)
			a.events++
			return nil
		}
		// An unresponsive publisher cannot keep an unbounded in-memory journal.
		if err := a.selectFormatLocked(false); err != nil {
			return err
		}
	}
	if err := a.record('E', elapsed, payload); err != nil {
		return err
	}
	a.events++
	return nil
}

func (a *Archive) Frame(elapsed uint32, jpeg []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scene {
		return fmt.Errorf("JPEG is not permitted in a scene-data archive")
	}
	if len(jpeg) < 4 || len(jpeg) > 60000 || jpeg[0] != 0xff || jpeg[1] != 0xd8 {
		return fmt.Errorf("invalid challenge JPEG")
	}
	if a.validateViewport {
		config, err := jpegcodec.DecodeConfig(bytes.NewReader(jpeg))
		if err != nil || config.Width != 600 || config.Height != 520 {
			return fmt.Errorf("invalid challenge viewport dimensions")
		}
		if _, err := jpegcodec.Decode(bytes.NewReader(jpeg)); err != nil {
			return fmt.Errorf("invalid challenge viewport image: %w", err)
		}
	}
	if a.frames > 0 && elapsed < a.lastFrame {
		return fmt.Errorf("out of order challenge frame")
	}
	if err := a.selectFormatLocked(false); err != nil {
		return err
	}
	if err := a.record('V', elapsed, jpeg); err != nil {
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

func (a *Archive) Close(elapsed uint32) (ArchiveSummary, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return ArchiveSummary{}, fmt.Errorf("challenge archive already closed")
	}
	if err := a.selectFormatLocked(false); err != nil {
		a.closed = true
		a.file.Close()
		return ArchiveSummary{}, err
	}
	summary := ArchiveSummary{Frames: a.frames, Events: a.events, FirstFrameMS: a.firstFrame, LastFrameMS: a.lastFrame, MaximumFrameGapMS: a.maxFrameGap}
	summary.VideoComplete = a.frames >= 2 && a.firstFrame <= 5000 && uint64(a.lastFrame)+2000 >= uint64(elapsed) && a.maxFrameGap <= 3000
	trailer, _ := json.Marshal(summary)
	if err := a.record('Z', elapsed, trailer); err != nil {
		a.closed = true
		a.file.Close()
		return summary, err
	}
	a.closed = true
	if err := a.buffer.Flush(); err != nil {
		a.file.Close()
		return summary, err
	}
	if err := a.file.Sync(); err != nil {
		a.file.Close()
		return summary, err
	}
	if err := a.file.Close(); err != nil {
		return summary, err
	}
	if err := os.Rename(a.path, a.path[:len(a.path)-len(".partial")]+".qcr"); err != nil {
		return summary, err
	}
	summary.SHA256 = hex.EncodeToString(a.digest.Sum(nil))
	return summary, nil
}

type archivedFrame struct {
	elapsed  uint32
	offset   int64
	size     uint32
	sequence uint32
}
type Replay struct {
	mu         sync.Mutex
	File       *os.File
	Metadata   json.RawMessage
	frames     []archivedFrame
	index      int
	scene      bool
	assets     map[string]archivedFrame
	references map[uint32][]string
}

// OpenReplay verifies the complete immutable file before exposing its frames.
// Only a random run ID can form a filename; no client supplies a path.
func OpenReplay(root, id, expectedSHA string) (*Replay, error) {
	return OpenReplayContext(context.Background(), root, id, expectedSHA)
}

// OpenReplayContext is the same verifier with a cancellable file scan for
// request-scoped historical champion validation. Existing replay callers keep
// their original API and behavior through OpenReplay.
func openLegacyReplayContext(ctx context.Context, root, id, expectedSHA string) (*Replay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !ValidID(id) || len(expectedSHA) != 64 {
		return nil, fmt.Errorf("invalid replay identity")
	}
	f, err := os.Open(filepath.Join(root, id+".qcr"))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Replay, error) { f.Close(); return nil, err }
	digest := sha256.New()
	if _, err = io.Copy(digest, contestContextReader{ctx: ctx, source: f}); err != nil {
		return fail(err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != expectedSHA {
		return fail(fmt.Errorf("challenge replay checksum mismatch"))
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	magic := make([]byte, len(archiveMagic))
	if _, err = io.ReadFull(f, magic); err != nil || string(magic) != archiveMagic {
		return fail(fmt.Errorf("invalid replay header"))
	}
	r := &Replay{File: f, index: -1}
	sequence := uint32(0)
	finished := false
	for {
		if err = ctx.Err(); err != nil {
			return fail(err)
		}
		var header [13]byte
		if _, err = io.ReadFull(f, header[:]); err == io.EOF {
			break
		} else if err != nil {
			return fail(err)
		}
		at, _ := f.Seek(0, io.SeekCurrent)
		elapsed, seq, size := binary.BigEndian.Uint32(header[1:5]), binary.BigEndian.Uint32(header[5:9]), binary.BigEndian.Uint32(header[9:13])
		if finished || seq != sequence+1 || size > maximumRecordBytes {
			return fail(fmt.Errorf("invalid replay record"))
		}
		sequence = seq
		switch header[0] {
		case 'M':
			if seq != 1 {
				return fail(fmt.Errorf("duplicate replay metadata"))
			}
			r.Metadata = make([]byte, size)
			if _, err = io.ReadFull(f, r.Metadata); err != nil || !json.Valid(r.Metadata) {
				return fail(fmt.Errorf("invalid replay metadata"))
			}
		case 'V':
			if size > 60000 || (len(r.frames) > 0 && elapsed < r.frames[len(r.frames)-1].elapsed) {
				return fail(fmt.Errorf("invalid replay frame"))
			}
			r.frames = append(r.frames, archivedFrame{elapsed, at, size, seq})
			if _, err = f.Seek(int64(size), io.SeekCurrent); err != nil {
				return fail(err)
			}
		case 'E':
			if _, err = f.Seek(int64(size), io.SeekCurrent); err != nil {
				return fail(err)
			}
		case 'Z':
			finished = true
			if _, err = f.Seek(int64(size), io.SeekCurrent); err != nil {
				return fail(err)
			}
		default:
			return fail(fmt.Errorf("unknown replay record"))
		}
	}
	if !finished || len(r.frames) == 0 {
		return fail(fmt.Errorf("challenge has no finished recording"))
	}
	return r, nil
}

type contestContextReader struct {
	ctx    context.Context
	source io.Reader
}

func (reader contestContextReader) Read(data []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.source.Read(data)
}

// CompleteVideo checks actual frame coverage as well as the immutable result's
// recording flag. A checksum-valid partial archive cannot certify a champion.
func (r *Replay) CompleteVideo(elapsed uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.frames) < 2 || r.frames[0].elapsed > 5000 || uint64(r.frames[len(r.frames)-1].elapsed)+2000 < uint64(elapsed) {
		return false
	}
	for i := 1; i < len(r.frames); i++ {
		if r.frames[i].elapsed-r.frames[i-1].elapsed > 3000 {
			return false
		}
	}
	return true
}

func (r *Replay) Frame(elapsed uint32) (uint32, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.scene {
		return 0, nil, fmt.Errorf("drawing-data replay requires a scene-capable viewer")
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
		return 0, nil, nil
	}
	payload := make([]byte, frame.size)
	if _, err := r.File.ReadAt(payload, frame.offset); err != nil {
		return 0, nil, err
	}
	r.index = index
	return frame.sequence, payload, nil
}

func (r *Replay) Close() error { r.mu.Lock(); defer r.mu.Unlock(); return r.File.Close() }
