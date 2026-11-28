package contests

import (
	"encoding/binary"
	"fmt"
	"time"
)

type serverDataStreamState struct {
	started       time.Time
	sent, ack     uint32
	frame         []byte
	frameSequence uint32
	offset        int
	sentAt        time.Time
}

// ReplayStatusPacket is explicitly acknowledged progress, separate from pixels.
func ReplayStatusPacket(status, format byte, elapsed, total, last uint32) []byte {
	out := []byte{'T', status, format, 0}
	out = binary.BigEndian.AppendUint32(out, elapsed)
	out = binary.BigEndian.AppendUint32(out, total)
	return binary.BigEndian.AppendUint32(out, last)
}

// DataChunkAt retains a whole snapshot until acknowledgement. Future ACKs are
// rejected; a stale ACK cannot advance the clock or declare the replay ended.
func (s *SceneStream) DataChunkAt(now time.Time, length, ack uint32) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.replay.ServerDataFormat() || len(s.replay.frames) == 0 {
		return nil, fmt.Errorf("not a server data replay")
	}
	if s.dataState == nil {
		s.dataState = &serverDataStreamState{}
	}
	d := s.dataState
	if ack > d.sent {
		return ReplayStatusPacket(4, 2, 0, length, d.sent), nil
	}
	if ack > d.ack {
		d.ack = ack
	}
	if d.sent != 0 && d.ack == d.sent && d.started.IsZero() {
		d.started = now
	}
	elapsed := s.replay.frames[0].elapsed
	if !d.started.IsZero() && now.After(d.started) {
		value := uint64(elapsed) + uint64(now.Sub(d.started)/time.Millisecond)
		if value > uint64(length) {
			value = uint64(length)
		}
		elapsed = uint32(value)
	}
	final := s.replay.frames[len(s.replay.frames)-1].sequence
	if d.sent == final && d.ack == final && elapsed >= length {
		return ReplayStatusPacket(2, 2, elapsed, length, d.ack), nil
	}
	if d.offset == 0 && len(d.frame) > 0 && d.sent > d.ack {
		if now.Sub(d.sentAt) < 250*time.Millisecond {
			return ReplayStatusPacket(0, 2, elapsed, length, d.ack), nil
		}
		// Retransmit from fragment zero. The authenticated viewer may reconnect
		// instead; it receives a new ticket and independent stream state.
	} else if d.offset == 0 {
		blobs, err := s.replay.SceneFrame(elapsed, s.known)
		if err != nil {
			return nil, err
		}
		if len(blobs) == 0 {
			status := byte(1)
			if d.started.IsZero() {
				status = 0
			}
			return ReplayStatusPacket(status, 2, elapsed, length, d.ack), nil
		}
		if len(blobs) != 1 || blobs[0].Kind != 'S' {
			return nil, fmt.Errorf("data reconstruction unexpectedly needs external assets")
		}
		d.frame, d.frameSequence = blobs[0].Encoded, blobs[0].Sequence
	}
	end := d.offset + 58000
	if end > len(d.frame) {
		end = len(d.frame)
	}
	flags := byte(2)
	if end == len(d.frame) {
		flags = 1
	}
	out := []byte{'C', 'S', flags}
	out = binary.BigEndian.AppendUint32(out, d.frameSequence)
	out = binary.BigEndian.AppendUint32(out, uint32(len(d.frame)))
	out = binary.BigEndian.AppendUint32(out, uint32(d.offset))
	out = append(out, d.frame[d.offset:end]...)
	d.offset = end
	if end == len(d.frame) {
		d.sent = d.frameSequence
		d.sentAt = now
		d.offset = 0
	}
	return out, nil
}
