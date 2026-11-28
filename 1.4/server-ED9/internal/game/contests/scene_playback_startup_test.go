package contests

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Cold-replay fixture with a recorded 10 FPS timeline. The archive is dense by
// construction, so any frame the puller loses is created by the playback clock
// or by the replay stream, never by the recording side.
//
// The pull loop mirrors native/qqt-features/spectator_screen.h Worker() in
// mode 2: QqtScreenCadence::Clock::Ready() gates every non-burst request
// (including the 'W' no-frame answer), a partial 'C' blob re-requests at once
// (replayBurst), and a completed snapshot waits on WaitFrame(cadence).
// A frame is *displayed* when the client has received it, not when it asked.

const startupFramesPerSecond = 10
const startupFrameInterval = time.Second / startupFramesPerSecond

// cadenceClock is a direct port of QqtScreenCadence::Clock with
// FramesPerSecond == 10 (the remainder term is therefore always zero).
type cadenceClock struct {
	next time.Duration
	set  bool
}

func (c *cadenceClock) Ready(now time.Duration) bool {
	if c.set && now < c.next {
		return false
	}
	if !c.set || now > c.next+startupFrameInterval {
		c.next = now
	}
	for {
		c.next += startupFrameInterval
		if c.next > now {
			break
		}
	}
	c.set = true
	return true
}

func (c *cadenceClock) Wait(now time.Duration) time.Duration {
	if c.set && c.next > now {
		return c.next - now
	}
	return 0
}

func startupMaterial(t *testing.T, seed int64, width uint16) (string, []byte) {
	t.Helper()
	raw := append([]byte("QSA2"), make([]byte, 32)...)
	raw = binary.LittleEndian.AppendUint16(raw, width)
	raw = binary.LittleEndian.AppendUint16(raw, width)
	raw = append(raw, []byte("RGBA")...)
	pixels := make([]byte, int(width)*int(width)*4)
	random := rand.New(rand.NewSource(seed))
	random.Read(pixels)
	for i := 3; i < len(pixels); i += 4 {
		pixels[i] = 255
	}
	raw = append(raw, pixels...)
	key := sha256.Sum256(raw[36:])
	copy(raw[4:36], key[:])
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(key[:]), encoded.Bytes()
}

func startupFrame(t *testing.T, sequence uint32, keys []string) []byte {
	t.Helper()
	raw := append([]byte("QSC2"), make([]byte, 16)...)
	binary.LittleEndian.PutUint32(raw[4:], sequence)
	binary.LittleEndian.PutUint16(raw[8:], 800)
	binary.LittleEndian.PutUint16(raw[10:], 600)
	binary.LittleEndian.PutUint16(raw[12:], uint16(1+len(keys)))
	clear := make([]byte, 66)
	clear[2] = 48
	binary.LittleEndian.PutUint32(clear[16:], 0xff182030)
	binary.LittleEndian.PutUint16(clear[24:], 800)
	binary.LittleEndian.PutUint16(clear[26:], 600)
	binary.LittleEndian.PutUint32(clear[28:], math.Float32bits(1))
	raw = append(raw, clear...)
	for index, key := range keys {
		draw := make([]byte, 66)
		draw[0] = 1
		draw[1] = 5
		draw[2] = 17
		copy(draw[4:16], []byte{5, 6, 8, 4, 0, 108, 4, 2, 3, 4, 2, 3})
		binary.LittleEndian.PutUint16(draw[20:], uint16(10+(index%4)*100))
		binary.LittleEndian.PutUint16(draw[22:], uint16(10+(index/4)*40))
		binary.LittleEndian.PutUint16(draw[24:], 96)
		binary.LittleEndian.PutUint16(draw[26:], 32)
		binary.LittleEndian.PutUint32(draw[28:], math.Float32bits(1))
		decoded, _ := hex.DecodeString(key)
		copy(draw[32:64], decoded)
		binary.LittleEndian.PutUint16(draw[64:], 4)
		raw = append(raw, draw...)
		for _, v := range [][5]float32{{20, 30, 1, 0, 0}, {180, 30, 1, 1, 0}, {20, 190, 1, 0, 1}, {180, 190, 1, 1, 1}} {
			for _, f := range v {
				raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(f))
			}
			raw = binary.LittleEndian.AppendUint32(raw, 0xffffffff)
		}
	}
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

// openSameReplay verifies and opens a second independent viewer over the same
// archived file.
func openSameReplay(t *testing.T, replay *Replay) *Replay {
	t.Helper()
	name := replay.File.Name()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	second, err := OpenReplay(filepath.Dir(name), strings.TrimSuffix(filepath.Base(name), ".qcr"), hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	return second
}

type displayedFrame struct {
	sequence uint32
	recorded time.Duration // archived timeline position
	at       time.Duration // wall clock from the client's first request
}

type startupStream struct {
	replay *Replay
	stream *SceneStream
	length uint32
	start  time.Time
	now    time.Time
	rtt    time.Duration
	clock  cadenceClock
	burst  bool
	shown  []displayedFrame
	// Preroll counts the material bytes requested before the first snapshot.
	prerollBytes  int
	prerollChunks int
}

func newStartupStream(t *testing.T, replay *Replay, length uint32, rtt time.Duration) *startupStream {
	t.Helper()
	start := time.Unix(1700000000, 0)
	return &startupStream{replay: replay, stream: NewSceneStream(replay), length: length,
		start: start, now: start, rtt: rtt}
}

// Pull drives the real replay stream with the installed client's worker loop.
func (s *startupStream) Pull(t *testing.T, limit time.Duration) {
	t.Helper()
	for steps := 0; steps < 20000; steps++ {
		if s.now.Sub(s.start) > limit {
			return
		}
		if !s.burst {
			if !s.clock.Ready(s.now.Sub(s.start)) {
				s.now = s.start.Add(s.clock.next)
				continue
			}
		}
		chunk, err := s.stream.ChunkAt(s.now, s.length)
		if err != nil {
			t.Fatalf("chunk at %v: %v", s.now.Sub(s.start), err)
		}
		received := s.now.Add(s.rtt)
		if len(chunk) == 1 && chunk[0] == 'W' {
			// No newer snapshot is due yet; the client keeps the current
			// picture and still honours the cadence wait below.
			s.burst = false
		} else if len(chunk) >= 15 && chunk[0] == 'C' {
			if chunk[1] == 'A' && len(s.shown) == 0 {
				s.prerollBytes += len(chunk) - 15
				s.prerollChunks++
			}
			if chunk[2]&1 == 0 {
				s.burst = true
			} else {
				s.burst = false
				if chunk[1] == 'S' {
					sequence := binary.BigEndian.Uint32(chunk[3:7])
					s.shown = append(s.shown, displayedFrame{sequence: sequence,
						recorded: time.Duration(s.frameElapsed(sequence)) * time.Millisecond,
						at:       received.Sub(s.start)})
				}
			}
		} else {
			t.Fatalf("unexpected scene chunk %v", chunk)
		}
		s.now = received
		if !s.burst {
			// WaitFrame(s.event, frameTimer, cadence.WaitMicroseconds(now))
			s.now = s.now.Add(s.clock.Wait(s.now.Sub(s.start)))
		}
	}
	t.Fatal("playback pull did not converge")
}

func (s *startupStream) frameElapsed(sequence uint32) uint32 {
	for _, frame := range s.replay.frames {
		if frame.sequence == sequence {
			return frame.elapsed
		}
	}
	return 0
}

// missing lists archived snapshots the viewer never saw.
func (s *startupStream) missing() []uint32 {
	seen := map[uint32]bool{}
	for _, frame := range s.shown {
		seen[frame.sequence] = true
	}
	var gaps []uint32
	for _, frame := range s.replay.frames {
		if !seen[frame.sequence] {
			gaps = append(gaps, frame.sequence)
		}
	}
	return gaps
}

// wallFPS counts pictures the viewer received during the first window of
// wall-clock viewing time, measured from the first displayed picture.
func (s *startupStream) wallFPS(window time.Duration) float64 {
	if len(s.shown) == 0 {
		return 0
	}
	first := s.shown[0].at
	count := 0
	for _, frame := range s.shown {
		if frame.at-first < window {
			count++
		}
	}
	return float64(count) / window.Seconds()
}

// frozen lists the wall-clock spans without a new picture.
func (s *startupStream) frozen() []time.Duration {
	var gaps []time.Duration
	for index := 1; index < len(s.shown); index++ {
		gaps = append(gaps, s.shown[index].at-s.shown[index-1].at)
	}
	return gaps
}

func buildStartupReplay(t *testing.T, frames, lateMaterials, lateAt int) *Replay {
	t.Helper()
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	archive, err := NewArchive(root, id, []byte(`{"replay_format":"scene-v2"}`))
	if err != nil {
		t.Fatal(err)
	}
	baseKey, base := startupMaterial(t, 11, 16)
	materials := map[string][]byte{baseKey: base}
	keys := []string{baseKey}

	// Materials first referenced one snapshot after playback starts: the
	// ordinary "new sprites appear right after the opening frame" pattern.
	var late []string
	for index := 0; index < lateMaterials; index++ {
		key, asset := startupMaterial(t, int64(20+index), 256)
		materials[key] = asset
		late = append(late, key)
	}
	for frame := 0; frame < frames; frame++ {
		if frame == lateAt {
			keys = append(keys, late...)
		}
		if err := archive.Scene(uint32(frame)*100, startupFrame(t, uint32(frame+1), keys), materials); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := archive.Close(uint32(frames) * 100)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replay.Close() })
	return replay
}

// Control: without new materials the recorded 100ms cadence is reproduced on a
// 30ms link and every archived snapshot is displayed.
func TestSceneReplayKeepsRecordedCadenceWithoutNewMaterials(t *testing.T) {
	replay := buildStartupReplay(t, 21, 0, 1)
	stream := newStartupStream(t, replay, 2100, 30*time.Millisecond)
	stream.Pull(t, 2200*time.Millisecond)
	if gaps := stream.missing(); len(gaps) != 0 {
		t.Fatalf("dense archive lost frames %v", gaps)
	}
	for index, frame := range stream.shown {
		if want := replay.frames[index].sequence; want != frame.sequence {
			t.Fatalf("displayed %v, want recorded order", stream.shown)
		}
		if lag := frame.at - frame.recorded; lag > 150*time.Millisecond {
			t.Fatalf("frame %d displayed %v after its recorded position", frame.sequence, lag)
		}
	}
	if fps := stream.wallFPS(time.Second); fps < 9.5 {
		t.Fatalf("startup wall-clock %.2f FPS, want the recorded 10 FPS", fps)
	}
}

// The reported symptom: the saved replay is choppy only for its first seconds
// while the participating game stays smooth. Materials first referenced after
// the opening snapshot are ordinary, so they must be prepared before the
// recorded clock starts instead of being skipped as overdue frames.
func TestSceneReplayStartupWithNewMaterials(t *testing.T) {
	replay := buildStartupReplay(t, 21, 4, 1)
	stream := newStartupStream(t, replay, 2100, 30*time.Millisecond)
	stream.Pull(t, 4000*time.Millisecond)
	gaps := stream.missing()
	first, last := stream.shown[0], stream.shown[len(stream.shown)-1]
	recorded := last.recorded - first.recorded
	displayed := last.at - first.at
	t.Logf("gaps=%v preroll=%v frames=%d wall FPS 1s=%.2f 2s=%.2f display span=%v recorded span=%v",
		gaps, first.at, len(stream.shown), stream.wallFPS(time.Second), stream.wallFPS(2*time.Second), displayed, recorded)
	if len(gaps) != 0 {
		t.Fatalf("playback dropped recorded frames in the first seconds: %v", gaps)
	}
	if fps := stream.wallFPS(time.Second); fps < 9.5 {
		t.Fatalf("startup wall-clock %.2f FPS, want the recorded 10 FPS", fps)
	}
	if stretch := displayed - recorded; stretch > 150*time.Millisecond {
		t.Fatalf("preroll buffer stretched displayed playback by %v", stretch)
	}
}

// Materials first referenced after the warm-up window cannot be prepared in
// advance. Their transfer pauses the recorded clock instead of dropping the
// frames due meanwhile: content is complete, playback resumes at 10 FPS, and
// the only extra wall time is that transfer.
func TestSceneReplayKeepsFramesForMaterialsOutsideWarmup(t *testing.T) {
	replay := buildStartupReplay(t, 61, 4, 35)
	stream := newStartupStream(t, replay, 6100, 30*time.Millisecond)
	stream.Pull(t, 9000*time.Millisecond)
	gaps := stream.missing()
	var pause time.Duration
	slow := 0
	for index, gap := range stream.frozen() {
		if index == 0 {
			continue // startup cadence alignment, not a material pause
		}
		if gap > 150*time.Millisecond {
			slow++
			pause = gap
		}
	}
	first, last := stream.shown[0], stream.shown[len(stream.shown)-1]
	t.Logf("gaps=%v slow=%d preroll=%v largest frozen span=%v display span=%v recorded span=%v",
		gaps, slow, first.at, pause, last.at-first.at, last.recorded-first.recorded)
	if len(gaps) != 0 {
		t.Fatalf("late materials dropped recorded frames: %v", gaps)
	}
	if slow != 1 || pause <= 150*time.Millisecond {
		t.Fatalf("late material transfer was not isolated as one pause (%d slow gaps, %v)", slow, pause)
	}
	if stretch := (last.at - first.at) - (last.recorded - first.recorded); stretch > pause+150*time.Millisecond {
		t.Fatalf("display span stretched by %v, more than the %v transfer", stretch, pause)
	}
}

// The preroll is bounded: a recording whose opening window needs more material
// bytes than the budget prepares only the budget, then keeps the remaining
// materials for their own snapshots without losing frames.
func TestSceneReplayWarmupIsBoundedByBudget(t *testing.T) {
	replay := buildStartupReplay(t, 21, 20, 1) // 20 * 256x256 RGBA > 4MiB compressed
	stream := newStartupStream(t, replay, 2100, 30*time.Millisecond)
	stream.Pull(t, 8000*time.Millisecond)
	if stream.prerollBytes > sceneWarmupBudget {
		t.Fatalf("preroll transferred %d bytes, budget %d", stream.prerollBytes, sceneWarmupBudget)
	}
	if gaps := stream.missing(); len(gaps) != 0 {
		t.Fatalf("bounded preroll dropped recorded frames: %v", gaps)
	}
	t.Logf("bounded preroll=%d bytes in %d chunks, frames=%d", stream.prerollBytes, stream.prerollChunks, len(stream.shown))
}

// A single material larger than the whole preroll budget is not prepared in
// advance and is not duplicated into the cache: it still streams with its own
// snapshot, and the warm-up never advances the delivered index.
func TestSceneReplayWarmupSkipsAssetOverBudget(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	archive, err := NewArchive(root, id, []byte(`{"replay_format":"scene-v2"}`))
	if err != nil {
		t.Fatal(err)
	}
	small, smallAsset := startupMaterial(t, 11, 16)
	hugeKey, hugeAsset := startupMaterial(t, 77, 1024) // ~4.19MB compressed > 4MiB
	if len(hugeAsset) <= sceneWarmupBudget {
		t.Fatalf("fixture material %d is not larger than the %d budget", len(hugeAsset), sceneWarmupBudget)
	}
	materials := map[string][]byte{small: smallAsset, hugeKey: hugeAsset}
	for frame := 0; frame < 6; frame++ {
		keys := []string{small}
		if frame >= 1 {
			keys = append(keys, hugeKey)
		}
		if err = archive.Scene(uint32(frame)*100, startupFrame(t, uint32(frame+1), keys), materials); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := archive.Close(600)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := OpenReplay(root, id, summary.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	stream := newStartupStream(t, replay, 600, 30*time.Millisecond)
	stream.Pull(t, 3000*time.Millisecond)
	if gaps := stream.missing(); len(gaps) != 0 {
		t.Fatalf("over-budget material lost recorded frames: %v", gaps)
	}
	if stream.prerollBytes >= len(hugeAsset) {
		t.Fatalf("preroll preloaded the over-budget material (%d bytes)", stream.prerollBytes)
	}
	t.Logf("over-budget asset=%d preroll=%d bytes frames=%d", len(hugeAsset), stream.prerollBytes, len(stream.shown))
}

// Preparing the opening materials must not consume a snapshot: the delivered
// index stays at the start until the first SceneFrame() call, and each viewer
// keeps its own material index.
func TestSceneReplayWarmupDoesNotAdvanceIndexAndKeepsViewersIndependent(t *testing.T) {
	replay := buildStartupReplay(t, 21, 4, 1)
	stream := NewSceneStream(replay)
	now := time.Unix(1700000000, 0)
	chunk, err := stream.ChunkAt(now, 2100)
	if err != nil || len(chunk) < 15 || chunk[1] != 'A' {
		t.Fatalf("first chunk is not a prerolled material: %v %v", chunk, err)
	}
	if replay.index != -1 {
		t.Fatalf("warm-up advanced the delivered index to %d", replay.index)
	}
	second := openSameReplay(t, replay)

	defer second.Close()
	// The two streams keep independent material indexes over the same file.
	if _, err = second.SceneFrame(0, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if replay.index != -1 {
		t.Fatalf("another viewer's material index leaked: %d", replay.index)
	}
}
