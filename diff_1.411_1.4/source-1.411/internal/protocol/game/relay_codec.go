package game

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"qqtang/internal/protocol/qqtea"
)

// RelayCodecMaxSize bounds both the original datagram and its representation.
// The codec is stateless and neither authenticates a peer nor selects a route.
const RelayCodecMaxSize = 1024

// EncodeRelayCodec losslessly compresses a complete native Type-2 datagram.
// Only the QQ-TEA ciphertext is reversibly transformed to its full formatted
// plaintext, including the original random prefix. No event or ACK is parsed.
// False means send the original; the caller must also count its own envelope
// and MAC overhead before choosing the representation. Input is never changed.
func EncodeRelayCodec(datagram []byte) ([]byte, bool) {
	at, err := relayCodecBatchOffset(datagram, true)
	if err != nil {
		return nil, false
	}
	formatted, err := qqtea.DecryptFormatted(datagram[at:], qqtpppGameplayKey)
	if err != nil {
		return nil, false
	}
	var scratch [RelayCodecMaxSize]byte
	transformed := scratch[:len(datagram)]
	copy(transformed, datagram[:at])
	copy(transformed[at:], formatted)
	encoded := relayCodecPack(transformed)
	if len(encoded) >= len(datagram) {
		return nil, false
	}
	return encoded, true
}

// PreparedRelayCodec belongs to one multicast invocation, not a peer or game.
// It holds only an owned copy of that datagram and its formatted QQ-TEA body,
// with a body-relative LZ search index. No login key, nonce or dictionary crosses
// invocations. It is immutable after construction and safe for concurrent reads.
type PreparedRelayCodec struct {
	original     []byte
	bodyOffset   int
	formatted    []byte
	previous     []uint16
	hashes       []uint16
	firstEncoded []byte
}

// PrepareRelayCodec performs the body transform and indexes it once. Recipient
// headers may differ; Encode still validates each complete packet and reconstructs
// precisely the same search chain/tie-break as the original whole-packet codec.
func PrepareRelayCodec(datagram []byte) (*PreparedRelayCodec, bool) {
	at, err := relayCodecBatchOffset(datagram, true)
	if err != nil {
		return nil, false
	}
	formatted, err := qqtea.DecryptFormatted(datagram[at:], qqtpppGameplayKey)
	if err != nil {
		return nil, false
	}
	p := &PreparedRelayCodec{original: bytes.Clone(datagram), bodyOffset: at, formatted: formatted}
	index := make([]uint16, 2*len(formatted))
	p.previous, p.hashes = index[:len(formatted)], index[len(formatted):]
	var heads [1024]uint16
	for i := 0; i+2 < len(formatted); i++ {
		h := relayCodecHash(formatted[i:])
		p.hashes[i], p.previous[i] = uint16(h), heads[h]
		heads[h] = uint16(i + 1)
	}
	p.firstEncoded, _ = p.encode(datagram)
	return p, true
}

// Encode returns the exact original codec bytes for this recipient's packet.
// matched=false means a different/invalid body; process it independently. A nil
// representation with matched=true means this valid packet is unprofitable.
// Returned bytes are owned by the caller; input and preparation remain unchanged.
func (p *PreparedRelayCodec) Encode(datagram []byte) (encoded []byte, matched bool) {
	if p == nil {
		return nil, false
	}
	if bytes.Equal(datagram, p.original) {
		return bytes.Clone(p.firstEncoded), true
	}
	return p.encode(datagram)
}

func (p *PreparedRelayCodec) encode(datagram []byte) ([]byte, bool) {
	at, err := relayCodecBatchOffset(datagram, true)
	if err != nil || !bytes.Equal(datagram[at:], p.original[p.bodyOffset:]) {
		return nil, false
	}
	var scratch [RelayCodecMaxSize]byte
	transformed := scratch[:len(datagram)]
	copy(transformed, datagram[:at])
	copy(transformed[at:], p.formatted)
	var heads [1024]uint16
	var previous [RelayCodecMaxSize]uint16
	// Include the two triples crossing the header/body boundary. They vary by
	// recipient and must never be taken from the original recipient's index.
	for i := 0; i < at && i+2 < len(transformed); i++ {
		h := relayCodecHash(transformed[i:])
		previous[i], heads[h] = heads[h], uint16(i+1)
	}
	for i := 0; i+2 < len(p.formatted); i++ {
		if p.previous[i] != 0 {
			previous[at+i] = uint16(at) + p.previous[i]
		} else {
			previous[at+i] = heads[p.hashes[i]]
		}
	}
	encoded := relayCodecPackWithIndex(transformed, &previous)
	if len(encoded) >= len(datagram) {
		return nil, true
	}
	return encoded, true
}

// DecodeRelayCodec returns exactly the original native datagram, including its
// ciphertext, random formatting, outer sequence and checksum. Authenticate and
// bind the enclosing transport before calling this function. The representation
// itself provides no authentication. A trailing token or byte is an error.
func DecodeRelayCodec(encoded []byte, originalLength int) ([]byte, error) {
	if originalLength < 40 || originalLength > RelayCodecMaxSize || len(encoded) == 0 || len(encoded) >= originalLength {
		return nil, fmt.Errorf("relay codec size invalid")
	}
	transformed, err := relayCodecUnpack(encoded, originalLength)
	if err != nil {
		return nil, err
	}
	at, err := relayCodecBatchOffset(transformed, false)
	if err != nil {
		return nil, err
	}
	ciphertext, err := qqtea.EncryptFormatted(transformed[at:], qqtpppGameplayKey)
	if err != nil {
		return nil, fmt.Errorf("relay codec QQ-TEA format: %w", err)
	}
	copy(transformed[at:], ciphertext)
	if _, err = relayCodecBatchOffset(transformed, true); err != nil {
		return nil, err
	}
	return transformed, nil
}

func relayCodecBatchOffset(data []byte, checksum bool) (int, error) {
	if len(data) < 40 || len(data) > RelayCodecMaxSize || int(binary.BigEndian.Uint16(data[:2])) != len(data) ||
		binary.BigEndian.Uint16(data[13:15]) != uint16(LegacyUDPMulticastType) ||
		binary.BigEndian.Uint16(data[7:9]) == 0 || binary.BigEndian.Uint32(data[9:13]) == 0 {
		return 0, fmt.Errorf("relay codec native header invalid")
	}
	routes := int(data[17])
	at := LegacyUDPControlHeaderSize + routes
	if routes < 6 || routes%6 != 0 || routes/6 > LegacyUDPMaxTargets || at > len(data)-16 || (len(data)-at)%8 != 0 {
		return 0, fmt.Errorf("relay codec native routes/length invalid")
	}
	for offset := LegacyUDPControlHeaderSize; offset < at; offset += 6 {
		if binary.BigEndian.Uint16(data[offset:offset+2]) == 0 || binary.BigEndian.Uint32(data[offset+2:offset+6]) == 0 {
			return 0, fmt.Errorf("relay codec native target invalid")
		}
	}
	if checksum && legacyUDPChecksum(data) != 0 {
		return 0, fmt.Errorf("relay codec native checksum invalid")
	}
	return at, nil
}

// LZ255: token 0..127 is followed by token+1 literal bytes. Token 128..255
// copies (token&127)+3 bytes from the following one-byte distance (1..255).
// Copies may overlap. There is no cross-datagram dictionary or implicit tail.
func relayCodecPack(data []byte) []byte {
	// EncodeRelayCodec already enforces this bound. The fixed index is private
	// to one datagram; it retains no plaintext or dictionary across recipients.
	if len(data) > RelayCodecMaxSize {
		return nil
	}
	var heads [1024]uint16
	var previous [RelayCodecMaxSize]uint16
	for i := 0; i+2 < len(data); i++ {
		hash := relayCodecHash(data[i:])
		previous[i] = heads[hash]
		heads[hash] = uint16(i + 1) // zero means no earlier candidate
	}
	return relayCodecPackWithIndex(data, &previous)
}

func relayCodecHash(data []byte) uint32 {
	word := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
	return (word * 0x1e35a7bd) >> 22
}

func relayCodecPackWithIndex(data []byte, previous *[RelayCodecMaxSize]uint16) []byte {
	out := make([]byte, 0, len(data)+8)
	literalStart, at := 0, 0
	flush := func(end int) {
		if end > literalStart {
			out = append(out, byte(end-literalStart-1))
			out = append(out, data[literalStart:end]...)
		}
	}
	for at < len(data) {
		best, distance := 0, 0
		if at+2 < len(data) {
			limit := min(130, len(data)-at)
			// Only a three-byte match can produce a token. Walk candidates from
			// nearest to farthest so equal-length matches keep the original
			// distance tie-break. Indexing every input position also retains
			// overlapping matches and positions skipped by a previous token.
			for candidate := int(previous[at]) - 1; candidate >= 0 && at-candidate <= 255; candidate = int(previous[candidate]) - 1 {
				if data[candidate] != data[at] || data[candidate+1] != data[at+1] || data[candidate+2] != data[at+2] {
					continue // hash collision, not a matching prefix
				}
				n := 3
				for n < limit && data[at+n] == data[candidate+n] {
					n++
				}
				if n > best {
					best, distance = n, at-candidate
					if best == limit {
						break // no farther candidate can improve this token
					}
				}
			}
		}
		if best >= 3 {
			flush(at)
			out = append(out, 0x80|byte(best-3), byte(distance))
			at += best
			literalStart = at
		} else {
			at++
			if at-literalStart == 128 {
				flush(at)
				literalStart = at
			}
		}
	}
	flush(at)
	return out
}

func relayCodecUnpack(data []byte, length int) ([]byte, error) {
	if length < 0 || length > RelayCodecMaxSize || len(data) == 0 || len(data) > RelayCodecMaxSize {
		return nil, fmt.Errorf("relay codec packed size invalid")
	}
	out := make([]byte, 0, length)
	for at := 0; at < len(data); {
		token := data[at]
		at++
		if token&128 != 0 {
			n := int(token&127) + 3
			if at == len(data) {
				return nil, fmt.Errorf("relay codec missing distance")
			}
			back := int(data[at])
			at++
			if back == 0 || back > len(out) || n > length-len(out) {
				return nil, fmt.Errorf("relay codec distance/expansion invalid")
			}
			for i := 0; i < n; i++ {
				out = append(out, out[len(out)-back])
			}
		} else {
			n := int(token) + 1
			if n > len(data)-at || n > length-len(out) {
				return nil, fmt.Errorf("relay codec literal truncated/overlong")
			}
			out = append(out, data[at:at+n]...)
			at += n
		}
	}
	if len(out) != length {
		return nil, fmt.Errorf("relay codec output length mismatch")
	}
	return out, nil
}
