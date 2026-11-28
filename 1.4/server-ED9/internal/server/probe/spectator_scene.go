package probe

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"qqtang/internal/game/scenedata"
	"strings"
	"time"
)

const sceneMaxFrame = 2 * 1024 * 1024
const sceneMaxAsset = 4*1024*1024 + 4096

func sceneKnownAssets(value string) (map[string]bool, error) {
	known := map[string]bool{}
	if value == "" {
		return known, nil
	}
	if len(value) > 128*65 {
		return nil, fmt.Errorf("asset index bounds")
	}
	for _, key := range strings.Split(value, ",") {
		if len(key) != 64 || key != strings.ToLower(key) || known[key] || len(known) >= 128 {
			return nil, fmt.Errorf("asset index invalid")
		}
		if _, err := hex.DecodeString(key); err != nil {
			return nil, err
		}
		known[key] = true
	}
	return known, nil
}

type sceneAsset struct {
	compressed []byte
	pixels     int
}
type scenePublisher struct {
	assets          map[string]sceneAsset
	bytes, pixels   int
	partial         []byte
	kind            byte
	transfer, total uint32
	frame           []byte
	references      []string
	sequence        uint32
	at              time.Time
}

func sceneInflate(encoded []byte, limit int) ([]byte, error) {
	return scenedata.Inflate(encoded, limit)
}
func sceneDecodeAsset(encoded []byte) (string, sceneAsset, error) {
	key, asset, err := scenedata.DecodeAsset(encoded)
	return key, sceneAsset{compressed: asset.Compressed, pixels: asset.Pixels}, err
}
func sceneValidateFrame(raw []byte) (uint32, []string, error) { return scenedata.ValidateFrame(raw) }
func (server *Server) sceneDemandLocked(grant *spectatorScreenGrant, now time.Time) byte {
	sceneRequired := grant.contest != nil && grant.contest.archive != nil && grant.contest.archive.SceneFormat()
	negotiating := grant.contest != nil && grant.contest.archive != nil && grant.contest.archive.NegotiatingFormat()
	viewportFallback := negotiating && grant.contest.viewportFallbackReady(now)
	jpegWanted := (grant.contest != nil && !sceneRequired && !negotiating) || rewardProofDue(grant, now)
	sceneWanted := sceneRequired || negotiating
	if server.mobileSpectator != nil {
		jpegWanted = jpegWanted || server.mobileSpectator.watching(grant, now)
		sceneWanted = sceneWanted || server.mobileSpectator.sceneWatching(grant, now)
	}
	for _, v := range server.screenGrants {
		if v.source == grant && now.Sub(v.lastSeen) < 3*time.Second {
			jpegWanted = true
		}
	}
	// Pre-scene publishers only understand 'A' (JPEG) and 'I'. A new mobile
	// watcher used to make us return 'B', which switched JPEG off even for an
	// existing desktop patrol. Probe scene support once for at most two seconds;
	// a valid scene fragment below proves support without a version bump.
	if sceneWanted && grant.scene == nil && !grant.sceneJPEGOnly {
		if grant.sceneProbeAt.IsZero() {
			grant.sceneProbeAt = now
		} else if now.Sub(grant.sceneProbeAt) >= 2*time.Second {
			grant.sceneJPEGOnly = true
		}
	}
	if sceneWanted && grant.sceneJPEGOnly && !sceneRequired {
		sceneWanted = false
		jpegWanted = jpegWanted || negotiating
	}
	// A renderer can export the scene API yet fail to submit any drawable
	// snapshot. Partial assets are not proof of a first usable video frame.
	if viewportFallback && (grant.scene == nil || grant.scene.sequence == 0) {
		sceneWanted = false
		jpegWanted = true
	}
	if jpegWanted && sceneWanted {
		return 'B'
	}
	if sceneWanted {
		return 'S'
	}
	if jpegWanted {
		return 'A'
	}
	return 'I'
}
func (server *Server) sceneReceiveLocked(grant *spectatorScreenGrant, now time.Time, data []byte) []byte {
	if !grant.publish {
		return []byte{'E'}
	}
	if len(data) < 87 || len(data) > 60073 || (data[73] != 'A' && data[73] != 'S') {
		return []byte{'E'}
	}
	id, total, offset := binary.BigEndian.Uint32(data[74:]), binary.BigEndian.Uint32(data[78:]), binary.BigEndian.Uint32(data[82:])
	part := data[86:]
	if id == 0 || total < 1 || total > sceneMaxAsset || uint64(offset)+uint64(len(part)) > uint64(total) {
		return []byte{'E'}
	}
	// A late capable source can recover after the bounded compatibility probe.
	grant.sceneJPEGOnly = false
	grant.sceneProbeAt = now
	demand := server.sceneDemandLocked(grant, now)
	if demand != 'S' && demand != 'B' {
		return []byte{demand}
	}
	if grant.scene == nil {
		grant.scene = &scenePublisher{assets: map[string]sceneAsset{}}
	}
	scene := grant.scene
	if offset == 0 {
		scene.partial = nil
		scene.kind = data[73]
		scene.transfer = id
		scene.total = total
	}
	if scene.transfer != id || scene.kind != data[73] || scene.total != total || int(offset) != len(scene.partial) {
		scene.partial = nil
		return []byte{'E'}
	}
	partialBytes := len(part)
	for _, g := range server.screenGrants {
		if g.scene != nil {
			partialBytes += len(g.scene.partial)
		}
	}
	if partialBytes > 32*1024*1024 {
		scene.partial = nil
		return []byte{'E'}
	}
	scene.partial = append(scene.partial, part...)
	if len(scene.partial) < int(total) {
		return []byte{demand}
	}
	encoded := scene.partial
	scene.partial = nil
	if scene.kind == 'A' {
		key, asset, err := sceneDecodeAsset(encoded)
		if err != nil {
			return []byte{'E'}
		}
		if _, found := scene.assets[key]; found {
			return []byte{demand}
		}
		global := 0
		for _, g := range server.screenGrants {
			if g.scene != nil {
				global += g.scene.bytes
			}
		}
		if len(scene.assets) >= 4096 || scene.bytes+len(asset.compressed) > 16*1024*1024 || global+len(asset.compressed) > 64*1024*1024 {
			return []byte{'E'}
		}
		scene.assets[key] = asset
		scene.bytes += len(asset.compressed)
		scene.pixels += asset.pixels
	} else {
		raw, err := sceneInflate(encoded, sceneMaxFrame)
		if err != nil {
			return []byte{'E'}
		}
		seq, refs, err := sceneValidateFrame(raw)
		if err != nil {
			return []byte{'E'}
		}
		activePixels := 0
		for _, key := range refs {
			asset, found := scene.assets[key]
			if !found {
				return []byte{'R'}
			}
			activePixels += asset.pixels
		}
		if activePixels > 32*1024*1024 {
			return []byte{'E'}
		}
		if seq == scene.sequence {
			return []byte{demand}
		}
		// A complete snapshot may skip frames; never retain or apply a delta whose
		// baseline was lost. An older snapshot cannot overwrite the current view.
		if scene.sequence != 0 && int32(seq-scene.sequence) <= 0 {
			return []byte{'E'}
		}
		if now.Add(5 * time.Millisecond).Before(scene.at.Add(spectatorFrameInterval)) {
			return []byte{demand}
		}
		scene.frame = append([]byte(nil), encoded...)
		scene.references = refs
		scene.sequence = seq
		scene.at = now
	}
	return []byte{demand}
}
