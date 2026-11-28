//go:build windows

package disconnectdiag

import (
	"encoding/binary"
	"fmt"
)

// AutonomyRecord ABI (frozen turn_autonomy.h): 96 bytes.
//
//	offset 0..15: sequence, kind, id, serial (read)
//	offset 16..31: game/entity/sprite/controller (NEVER read)
//	offset 32..95: tick..modeChanges (read as one 64-byte body)
type autonomyRecordSlices struct {
	Slot       uint32
	HeadBefore []byte
	Body       []byte
	HeadAfter  []byte
}

type autonomyRecordHead struct {
	Sequence uint32
	Kind     uint32
	ID       uint32
	Serial   uint32
}

type autonomyRecordBody struct {
	Tick        uint32
	NativeX     int32
	NativeY     int32
	X           int32
	Y           int32
	NextX       int32
	NextY       int32
	Mode        uint32
	Reason      uint32
	Direction   uint32
	Moving      uint32
	ExtraSpeed  uint32
	NativeTick  uint32
	Revision    uint32
	FinderCalls uint32
	ModeChanges uint32
}

var autonomyReasonNames = [...]string{
	"Moving", "Stopped", "AtTarget", "NoPath", "NoTarget", "BadSpeed",
	"Stale", "ClockGap", "Explicit", "StopGrace", "SpatialStop", "StopBoundary",
}

func parseAutonomyRecordHead(data []byte) (autonomyRecordHead, error) {
	if len(data) != autonomyRecordHeadSize {
		return autonomyRecordHead{}, fmt.Errorf("autonomy record head is %d bytes", len(data))
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(data[off : off+4]) }
	return autonomyRecordHead{Sequence: u(0), Kind: u(4), ID: u(8), Serial: u(12)}, nil
}

func parseAutonomyRecordBody(data []byte) (autonomyRecordBody, error) {
	if len(data) != autonomyRecordBodySize {
		return autonomyRecordBody{}, fmt.Errorf("autonomy record body is %d bytes", len(data))
	}
	u := func(off int) uint32 { return binary.LittleEndian.Uint32(data[off : off+4]) }
	return autonomyRecordBody{
		Tick: u(0), NativeX: int32(u(4)), NativeY: int32(u(8)), X: int32(u(12)),
		Y: int32(u(16)), NextX: int32(u(20)), NextY: int32(u(24)),
		Mode: u(28), Reason: u(32), Direction: u(36), Moving: u(40),
		ExtraSpeed: u(44), NativeTick: u(48), Revision: u(52),
		FinderCalls: u(56), ModeChanges: u(60),
	}, nil
}

// Only these two fixed slices are allowed inside a record. The four pointers
// at offset 16..31 and the full 96-byte record are deliberately rejected.
func autonomyRecordSliceAllowed(offset, size int) bool {
	return (offset == 0 && size == autonomyRecordHeadSize) ||
		(offset == autonomyRecordBodyOffset && size == autonomyRecordBodySize)
}

func autonomyPixel(value int32) int32 {
	if value >= 0 {
		return (value + autonomyQ/2) / autonomyQ
	}
	return -((-value + autonomyQ/2) / autonomyQ)
}

// sampleAutonomyRecords reads at most the latest 32 sequence slots once per
// sample. It filters by the current record generation and game-clock range so
// records from an older scene are not presented as current.
func sampleAutonomyRecords(mem nativeMemory, p *nativeProfile, gen *nativeGeneration, aut AutonomyDiagnostics, state NativeCounters) AutonomyRecordSample {
	stats := AutonomyRecordSample{
		Published: aut.Published, CurrentSceneTick: state.SceneTick,
		Status: "no_records", Generation: gen.RecordGeneration,
	}
	if p == nil || p.AutonomyRecordSlots == 0 || p.AutonomyRecordSize == 0 {
		stats.Status = "unknown"
		stats.Unknown++
		return stats
	}
	if gen.RecordGeneration == 0 {
		gen.RecordGeneration = 1
		gen.RecordStartTick = state.SceneTick
	}
	if gen.RecordStartTick == 0 {
		gen.RecordStartTick = state.SceneTick
	}
	if aut.Published < gen.RecordPublished {
		gen.RecordGeneration++
		gen.RecordStartTick = state.SceneTick
		gen.RecordPublished = 0
		gen.RecordFloor = aut.Published
	}
	stats.Generation = gen.RecordGeneration
	stats.SceneStartTick = gen.RecordStartTick
	if aut.Published == 0 {
		gen.RecordPublished = 0
		return stats
	}
	if aut.Published == gen.RecordPublished {
		stats.Status = "no_new_records"
		return stats
	}
	cutoff := gen.RecordFloor
	if gen.RecordPublished > cutoff {
		cutoff = gen.RecordPublished
	}
	count := int(aut.Published)
	if count > p.AutonomyRecordsPerSample {
		count = p.AutonomyRecordsPerSample
	}
	stats.Examined = count
	upperTick := state.SceneTick + 100
	for i := 0; i < count; i++ {
		sequence := aut.Published - uint32(i)
		if sequence <= cutoff {
			stats.Filtered++
			continue
		}
		slot := (sequence - 1) % p.AutonomyRecordSlots
		read, err := mem.ReadAutonomyRecord(slot)
		if err != nil || read.Slot != slot || len(read.HeadBefore) != p.AutonomyRecordHeadSize ||
			len(read.Body) != p.AutonomyRecordBodySize || len(read.HeadAfter) != p.AutonomyRecordHeadSize {
			stats.Unknown++
			continue
		}
		before, err := parseAutonomyRecordHead(read.HeadBefore)
		if err != nil {
			stats.Unknown++
			continue
		}
		after, err := parseAutonomyRecordHead(read.HeadAfter)
		if err != nil || before.Sequence != sequence || after.Sequence != sequence ||
			before.Kind != after.Kind || before.ID != after.ID || before.Serial != after.Serial {
			stats.Unknown++
			continue
		}
		body, err := parseAutonomyRecordBody(read.Body)
		if err != nil {
			stats.Unknown++
			continue
		}
		if body.Tick < gen.RecordStartTick || body.Tick > upperTick {
			stats.Filtered++
			continue
		}
		if before.Kind > 1 {
			stats.Unknown++
			continue
		}
		stats.Valid++
		if before.Kind == 0 {
			stats.Kind0++
		} else {
			stats.Kind1++
			dx := int(autonomyPixel(body.X)) - int(body.NativeX/autonomyQ)
			dy := int(autonomyPixel(body.Y)) - int(body.NativeY/autonomyQ)
			if dx == 0 && dy == 0 {
				stats.Kind1ZeroOffset++
			} else {
				stats.Kind1NonZeroOffset++
			}
			if absInt(dx) > stats.MaxAbsDX {
				stats.MaxAbsDX = absInt(dx)
			}
			if absInt(dy) > stats.MaxAbsDY {
				stats.MaxAbsDY = absInt(dy)
			}
		}
		if body.Reason >= uint32(len(stats.ReasonCounts)) {
			stats.ReasonOutOfRange++
		} else {
			stats.ReasonCounts[body.Reason]++
		}
		if body.Tick > stats.LatestTick {
			stats.LatestTick = body.Tick
		}
	}
	gen.RecordPublished = aut.Published
	switch {
	case stats.Valid > 0:
		stats.Status = "sampled"
	case stats.Unknown > 0:
		stats.Status = "unknown"
	case stats.Filtered > 0:
		stats.Status = "filtered"
	default:
		stats.Status = "no_records"
	}
	return stats
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func reasonName(reason uint32) string {
	if reason < uint32(len(autonomyReasonNames)) {
		return autonomyReasonNames[reason]
	}
	return "Unknown"
}

// MainReason is the most frequent reason in the latest sampled window.
func (s AutonomyRecordSample) MainReason() string { return mainAutonomyReason(s) }

func reasonHistogramText(stats AutonomyRecordSample) string {
	out := ""
	for reason, count := range stats.ReasonCounts {
		if count > 0 {
			out += fmt.Sprintf("%s=%d ", reasonName(uint32(reason)), count)
		}
	}
	if out == "" {
		return "none"
	}
	return out
}

func mainAutonomyReason(stats AutonomyRecordSample) string {
	best := -1
	bestCount := uint32(0)
	for reason, count := range stats.ReasonCounts {
		if count > bestCount {
			best, bestCount = reason, count
		}
	}
	if best < 0 {
		return "none"
	}
	return reasonName(uint32(best))
}

func autonomyRecordLine(stats AutonomyRecordSample) string {
	if stats.Examined == 0 {
		return "AutonomyRecord：本窗口无记录（published=0）。"
	}
	var reasons string
	for reason, count := range stats.ReasonCounts {
		if count > 0 {
			reasons += fmt.Sprintf("%s=%d ", reasonName(uint32(reason)), count)
		}
	}
	if reasons == "" {
		reasons = "none"
	}
	return fmt.Sprintf("AutonomyRecord：%d/%d 有效（unknown %d，filtered %d，kind0 %d，kind1 %d；零偏移 %d / 非零偏移 %d；max |dx|=%d |dy|=%d；reason %s；tick %d）。nativeX/Y 截断到 1/%d px，差量为估计整数像素；不含地址或实体。",
		stats.Valid, stats.Examined, stats.Unknown, stats.Filtered, stats.Kind0, stats.Kind1,
		stats.Kind1ZeroOffset, stats.Kind1NonZeroOffset, stats.MaxAbsDX, stats.MaxAbsDY, reasons, stats.LatestTick, autonomyQ)
}
