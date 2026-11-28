package nativeupload

import (
	"encoding/binary"
	"encoding/hex"
	"hash/adler32"
	"io"

	"qqtang/internal/game/contests"
)

// Row is a borrowed exact A18 FileSink row, including its length and Adler.
// The caller must own/copy it within its existing budget before the callback
// returns. Native recorder acceptance is not evidence of actual application.
type Row struct {
	Ordinal, NativeEpoch                                                           uint64
	GameID, MapID, ItemSeed, Kind, Index, Schema, TimeMS, Sequence, GameTime, Flag uint32
	NativeRecorderAccepted                                                         bool
	Body, Raw                                                                      []byte
}

type JournalSummary struct {
	Rows, RecorderEndRows uint64
	HasOrdinalGaps        bool
	NativeDataComplete    bool
}

func ParseNJR(r io.Reader, total uint64, scope Scope, visit func(Row) error) (summary JournalSummary, err error) {
	if !scope.valid() || total < 8 || total > MaxArchive || visit == nil {
		return summary, ErrLimit
	}
	var header [8]byte
	if _, err = io.ReadFull(r, header[:]); err != nil {
		return summary, err
	}
	if string(header[:4]) != "NJR1" || binary.LittleEndian.Uint32(header[4:]) != 1 {
		return summary, ErrProtocol
	}
	remaining := total - 8
	var storage [4168]byte
	var previous uint64
	for remaining > 0 {
		if remaining < 4 {
			return summary, ErrProtocol
		}
		if _, err = io.ReadFull(r, storage[:4]); err != nil {
			return summary, err
		}
		n := binary.LittleEndian.Uint32(storage[:4])
		if n < 68 || n > 4164 || uint64(n)+4 > remaining {
			return summary, ErrLimit
		}
		if _, err = io.ReadFull(r, storage[4:68]); err != nil {
			return summary, err
		}
		data := storage[4 : 4+n]
		length := binary.LittleEndian.Uint32(data[60:64])
		if length > 4096 || n != 68+length {
			return summary, ErrProtocol
		}
		row := Row{Ordinal: binary.LittleEndian.Uint64(data[:8]), NativeEpoch: binary.LittleEndian.Uint64(data[8:16]), GameID: binary.LittleEndian.Uint32(data[16:20]), MapID: binary.LittleEndian.Uint32(data[20:24]), ItemSeed: binary.LittleEndian.Uint32(data[24:28]), Kind: binary.LittleEndian.Uint32(data[28:32]), Index: binary.LittleEndian.Uint32(data[32:36]), Schema: binary.LittleEndian.Uint32(data[36:40]), TimeMS: binary.LittleEndian.Uint32(data[40:44]), Sequence: binary.LittleEndian.Uint32(data[44:48]), GameTime: binary.LittleEndian.Uint32(data[48:52]), Flag: binary.LittleEndian.Uint32(data[52:56]), Body: data[64 : 64+length], Raw: storage[:4+n]}
		accepted := binary.LittleEndian.Uint32(data[56:60])
		if accepted > 1 {
			return summary, ErrProtocol
		}
		row.NativeRecorderAccepted = accepted == 1
		if row.NativeEpoch != scope.NativeEpoch || row.GameID != scope.NativeGameID || row.MapID != scope.NativeMapID || row.ItemSeed != scope.ItemSeed {
			return summary, ErrScope
		}
		switch row.Kind {
		case 1:
			if length != 16 {
				return summary, ErrProtocol
			}
		case 2:
			if length == 0 {
				return summary, ErrProtocol
			}
		case 3:
			if length > 800 {
				return summary, ErrLimit
			}
		case 4:
			if length != 0 {
				return summary, ErrProtocol
			}
		case 5:
			if length != 4 {
				return summary, ErrProtocol
			}
		case 6:
			if length != 58 {
				return summary, ErrProtocol
			}
		default:
			return summary, ErrProtocol
		}
		if _, err = io.ReadFull(r, storage[68:4+n]); err != nil {
			return summary, err
		}
		if adler32.Checksum(data[:n-4]) != binary.LittleEndian.Uint32(data[n-4:]) {
			return summary, ErrProtocol
		}
		if row.Kind == 4 {
			summary.RecorderEndRows++
		}
		if summary.Rows == 0 && row.Ordinal != 0 || summary.Rows != 0 && (previous == ^uint64(0) || row.Ordinal != previous+1) {
			summary.HasOrdinalGaps = true
		}
		previous = row.Ordinal
		summary.Rows++
		if err = visit(row); err != nil {
			return summary, err
		}
		remaining -= uint64(n) + 4
	}
	var extra [1]byte
	n, e := r.Read(extra[:])
	if n != 0 {
		return summary, ErrProtocol
	}
	if e != io.EOF {
		if e == nil {
			e = io.ErrNoProgress
		}
		return summary, e
	}
	return summary, nil
}

// SourceEvidence does NOT map row ordinal/recorderAccepted to CaptureID, ApplyID,
// ApplySequence or any witness. receiptIndex belongs to the existing server's
// archive-envelope lane, never to original native consumption. Bytes are borrowed.
func (r Row) SourceEvidence(scope Scope, receiptIndex uint64) (contests.NativeDataCapture, error) {
	if !scope.valid() || receiptIndex == 0 || r.NativeEpoch != scope.NativeEpoch || r.GameID != scope.NativeGameID || r.MapID != scope.NativeMapID || r.ItemSeed != scope.ItemSeed {
		return contests.NativeDataCapture{}, ErrScope
	}
	return contests.NativeDataCapture{Kind: "source-evidence", CaptureSessionID: "archive:" + hex.EncodeToString(scope.Stream[:]), PerspectiveID: hex.EncodeToString(scope.Perspective[:]), UIN: scope.UIN, PlayerID: scope.PlayerID, Index: receiptIndex, Schema: r.Schema, TimeMS: r.TimeMS, Sequence: r.Sequence, GameTime: r.GameTime, Flag: r.Flag, Body: r.Body, SourceEnvelope: r.Raw}, nil
}
