// Package nativeupload is a bounded archive-transfer candidate, not a listener,
// run owner, native verifier, or authority to change a sealed recording.
package nativeupload

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
)

const (
	HeaderSize = 208
	TagSize    = 32
	MaxChunk   = 32 * 1024
	MaxFrame   = HeaderSize + MaxChunk + TagSize
	MaxArchive = 64 * 1024 * 1024
	MaxChunks  = 2048
	Window     = 4
)

var (
	ErrLimit     = errors.New("native upload limit")
	ErrScope     = errors.New("native upload trusted scope mismatch")
	ErrAuth      = errors.New("native upload authentication failed")
	ErrProtocol  = errors.New("native upload protocol invalid")
	ErrConflict  = errors.New("native upload immutable identity conflict")
	ErrClosed    = errors.New("native upload closed")
	ErrBusy      = errors.New("native upload sink busy; input not accepted")
	ErrWindow    = errors.New("native upload reorder window; input not accepted")
	ErrMissing   = errors.New("native upload chunks missing")
	ErrEvidence  = errors.New("native upload independent end evidence adapter unavailable")
	ErrSinkPanic = errors.New("native upload sink panicked")
)

type Kind byte

const (
	Begin Kind = iota + 1
	Chunk
	Finish
	AckFrame
	ConflictFrame
	SourceEnd
	ApplyEnd
)

type Status byte

const (
	Pending Status = iota + 1
	Durable
	ArchiveReceived
	ConflictStatus
	ClosedStatus
	Retry
)

type Direction byte

const (
	ClientToServer Direction = 1
	ServerToClient Direction = 2
)

// Scope is supplied by the trusted current-session/registration owner, never
// reconstructed from an incoming header. NativeEpoch is NOT StageEpoch.
type Scope struct {
	UIN                                 uint32
	Session                             [16]byte
	ConnectionGeneration                uint64
	GameID, StageGameID, MapID          uint32
	StageEpoch                          uint64
	Source                              [16]byte
	SourceEpoch                         uint64
	Stream, Revision, Perspective       [16]byte
	NativeEpoch                         uint64
	NativeGameID, NativeMapID, ItemSeed uint32
	PlayerID                            uint16
}

func (s Scope) valid() bool {
	return s.UIN != 0 && s.PlayerID != 0 && s.Session != [16]byte{} && s.ConnectionGeneration != 0 && s.GameID != 0 && s.StageGameID != 0 && s.MapID != 0 && s.StageEpoch != 0 && s.Source != [16]byte{} && s.SourceEpoch != 0 && s.Stream != [16]byte{} && s.Revision != [16]byte{} && s.Perspective != [16]byte{} && s.NativeEpoch != 0 && s.NativeGameID != 0 && s.NativeMapID != 0
}

type Header struct {
	Kind                    Kind
	Status                  Status
	Scope                   Scope
	Index, Count, ChunkSize uint32
	Total                   uint64
	Digest                  [32]byte // Begin/Finish: whole archive; Chunk: this exact chunk
	BodyLength              uint32
	Next                    uint32 // ACK-only durable byte-prefix in chunks; wire uint16, <=2048
}

// MAC is a trusted session callback. Nil is rejected. It must not do IO or
// accept a client-supplied key; its owner handles key revocation/generation.
type MAC func(Direction, []byte, []byte) ([32]byte, error)

// Validator lets the existing private session verify a received tag in-place;
// the archive layer needs no getter or client-direction signing capability.
type Validator func(Direction, []byte, []byte, [32]byte) error

func MACValidator(mac MAC) Validator {
	if mac == nil {
		return nil
	}
	return func(d Direction, h, b []byte, tag [32]byte) error {
		want, err := mac(d, h, b)
		if err != nil || subtle.ConstantTimeCompare(want[:], tag[:]) != 1 {
			return ErrAuth
		}
		return nil
	}
}

func check(h Header) error {
	if !h.Scope.valid() {
		return ErrScope
	}
	if h.Total < 8 || h.Total > MaxArchive || h.ChunkSize < 1024 || h.ChunkSize > MaxChunk || h.Count == 0 || h.Count > MaxChunks || uint64(h.Count) != (h.Total+uint64(h.ChunkSize)-1)/uint64(h.ChunkSize) || h.BodyLength > MaxChunk {
		return ErrLimit
	}
	if h.Kind != AckFrame && h.Kind != ConflictFrame && h.Status != 0 {
		return ErrProtocol
	}
	if h.Next > h.Count || h.Kind != AckFrame && h.Kind != ConflictFrame && h.Next != 0 {
		return ErrProtocol
	}
	switch h.Kind {
	case Begin:
		if h.Index != 0 || h.BodyLength != 0 {
			return ErrProtocol
		}
	case Chunk:
		if h.Index >= h.Count {
			return ErrLimit
		}
		want := uint64(h.ChunkSize)
		if remaining := h.Total - uint64(h.Index)*uint64(h.ChunkSize); remaining < want {
			want = remaining
		}
		if uint64(h.BodyLength) != want {
			return ErrLimit
		}
	case Finish:
		if h.Index != h.Count || h.BodyLength != 0 {
			return ErrProtocol
		}
	case AckFrame, ConflictFrame:
		if h.Index > h.Count || h.BodyLength != 0 || h.Status < Pending || h.Status > Retry {
			return ErrProtocol
		}
		if (h.Kind == ConflictFrame) != (h.Status == ConflictStatus) {
			return ErrProtocol
		}
	case SourceEnd, ApplyEnd:
		if h.BodyLength == 0 || h.BodyLength > 4096 {
			return ErrLimit
		}
	default:
		return ErrProtocol
	}
	return nil
}

func headerBytes(h Header) [HeaderSize]byte {
	var b [HeaderSize]byte
	copy(b[:4], "NUA1")
	b[4] = 1
	b[5] = byte(h.Kind)
	b[7] = byte(h.Status)
	binary.BigEndian.PutUint32(b[8:12], h.BodyLength)
	s := h.Scope
	binary.BigEndian.PutUint32(b[12:16], s.UIN)
	copy(b[16:32], s.Session[:])
	binary.BigEndian.PutUint64(b[32:40], s.ConnectionGeneration)
	binary.BigEndian.PutUint32(b[40:44], s.GameID)
	binary.BigEndian.PutUint32(b[44:48], s.StageGameID)
	binary.BigEndian.PutUint32(b[48:52], s.MapID)
	binary.BigEndian.PutUint64(b[52:60], s.StageEpoch)
	copy(b[60:76], s.Source[:])
	binary.BigEndian.PutUint64(b[76:84], s.SourceEpoch)
	copy(b[84:100], s.Stream[:])
	copy(b[100:116], s.Revision[:])
	copy(b[116:132], s.Perspective[:])
	binary.BigEndian.PutUint64(b[132:140], s.NativeEpoch)
	binary.BigEndian.PutUint32(b[140:144], s.NativeGameID)
	binary.BigEndian.PutUint32(b[144:148], s.NativeMapID)
	binary.BigEndian.PutUint32(b[148:152], s.ItemSeed)
	binary.BigEndian.PutUint16(b[152:154], s.PlayerID)
	binary.BigEndian.PutUint16(b[154:156], uint16(h.Next))
	binary.BigEndian.PutUint32(b[156:160], h.Index)
	binary.BigEndian.PutUint32(b[160:164], h.Count)
	binary.BigEndian.PutUint32(b[164:168], h.ChunkSize)
	binary.BigEndian.PutUint64(b[168:176], h.Total)
	copy(b[176:208], h.Digest[:])
	return b
}

func parseHeader(b []byte) (h Header, err error) {
	if len(b) < HeaderSize || string(b[:4]) != "NUA1" || b[4] != 1 || b[6] != 0 {
		return h, ErrProtocol
	}
	h.Kind = Kind(b[5])
	h.Status = Status(b[7])
	h.BodyLength = binary.BigEndian.Uint32(b[8:12])
	h.Next = uint32(binary.BigEndian.Uint16(b[154:156]))
	s := &h.Scope
	s.UIN = binary.BigEndian.Uint32(b[12:16])
	copy(s.Session[:], b[16:32])
	s.ConnectionGeneration = binary.BigEndian.Uint64(b[32:40])
	s.GameID = binary.BigEndian.Uint32(b[40:44])
	s.StageGameID = binary.BigEndian.Uint32(b[44:48])
	s.MapID = binary.BigEndian.Uint32(b[48:52])
	s.StageEpoch = binary.BigEndian.Uint64(b[52:60])
	copy(s.Source[:], b[60:76])
	s.SourceEpoch = binary.BigEndian.Uint64(b[76:84])
	copy(s.Stream[:], b[84:100])
	copy(s.Revision[:], b[100:116])
	copy(s.Perspective[:], b[116:132])
	s.NativeEpoch = binary.BigEndian.Uint64(b[132:140])
	s.NativeGameID = binary.BigEndian.Uint32(b[140:144])
	s.NativeMapID = binary.BigEndian.Uint32(b[144:148])
	s.ItemSeed = binary.BigEndian.Uint32(b[148:152])
	s.PlayerID = binary.BigEndian.Uint16(b[152:154])
	h.Index = binary.BigEndian.Uint32(b[156:160])
	h.Count = binary.BigEndian.Uint32(b[160:164])
	h.ChunkSize = binary.BigEndian.Uint32(b[164:168])
	h.Total = binary.BigEndian.Uint64(b[168:176])
	copy(h.Digest[:], b[176:208])
	return h, check(h)
}

type Frame struct {
	Header Header
	Body   []byte
}

// Decode borrows input; no body allocation or decompression is performed.
// Version 1 rejects all compression before decode (expansion ratio exactly 1).
func Decode(wire []byte, expected Scope, direction Direction, mac MAC) (Frame, error) {
	return DecodeWithValidator(wire, expected, direction, MACValidator(mac))
}

func DecodeWithValidator(wire []byte, expected Scope, direction Direction, verify Validator) (Frame, error) {
	var result Frame
	if direction < ClientToServer || direction > ServerToClient {
		return result, ErrAuth
	}
	h, err := parseHeader(wire)
	if err != nil {
		return result, err
	}
	if !expected.valid() || h.Scope != expected {
		return result, ErrScope
	}
	if len(wire) != HeaderSize+int(h.BodyLength)+TagSize {
		return result, ErrProtocol
	}
	if verify == nil {
		return result, ErrAuth
	}
	body := wire[HeaderSize : HeaderSize+int(h.BodyLength)]
	var tag [32]byte
	copy(tag[:], wire[len(wire)-TagSize:])
	if verify(direction, wire[:HeaderSize], body, tag) != nil {
		return result, ErrAuth
	}
	if h.Kind == Chunk || h.Kind == SourceEnd || h.Kind == ApplyEnd {
		if sha256.Sum256(body) != h.Digest {
			return Frame{h, body}, ErrConflict // authenticated contradictory bytes
		}
	}
	return Frame{h, body}, nil
}

// ReadFrame uses caller-owned fixed scratch. Oversized declarations are refused
// after reading the fixed header, before reading or allocating any body.
func ReadFrame(r io.Reader, scratch []byte, expected Scope, direction Direction, mac MAC) (Frame, error) {
	if len(scratch) < MaxFrame {
		return Frame{}, ErrLimit
	}
	if _, err := io.ReadFull(r, scratch[:HeaderSize]); err != nil {
		return Frame{}, err
	}
	h, err := parseHeader(scratch[:HeaderSize])
	if err != nil {
		return Frame{}, err
	}
	if h.Scope != expected {
		return Frame{}, ErrScope
	}
	end := HeaderSize + int(h.BodyLength) + TagSize
	if _, err = io.ReadFull(r, scratch[HeaderSize:end]); err != nil {
		return Frame{}, err
	}
	return Decode(scratch[:end], expected, direction, mac)
}

func Encode(h Header, body []byte, direction Direction, mac MAC) ([]byte, error) {
	if direction < ClientToServer || direction > ServerToClient {
		return nil, ErrAuth
	}
	if len(body) > MaxChunk {
		return nil, ErrLimit
	}
	h.BodyLength = uint32(len(body))
	if h.Kind == Chunk || h.Kind == SourceEnd || h.Kind == ApplyEnd {
		h.Digest = sha256.Sum256(body)
	}
	if err := check(h); err != nil {
		return nil, err
	}
	if mac == nil {
		return nil, ErrAuth
	}
	header := headerBytes(h)
	tag, err := mac(direction, header[:], body)
	if err != nil {
		return nil, ErrAuth
	}
	result := make([]byte, HeaderSize+len(body)+TagSize)
	copy(result, header[:])
	copy(result[HeaderSize:], body)
	copy(result[len(result)-TagSize:], tag[:])
	return result, nil
}
