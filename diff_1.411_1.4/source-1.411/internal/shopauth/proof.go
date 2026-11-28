// Package shopauth authenticates shop requests using a purpose-separated
// derivative of the existing password login key. It never trusts a peer IP.
package shopauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	Version                    = 1
	HeaderSize                 = 40
	ProofSize                  = HeaderSize + sha256.Size
	CapabilityProbeFlag uint32 = 0x80000000
	CapabilityReason           = "QQTang shop-auth v1"
)

var magic = [4]byte{'Q', 'S', 'H', '1'}

type Proof struct {
	Identity [16]byte
	Counter  uint64
	Expires  int64
	Schema   uint32
	Tag      [32]byte
}

func DeriveKey(master []byte) ([]byte, error) {
	if len(master) != sha256.Size {
		return nil, errors.New("invalid shop master key")
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("QQTang shop proof key v1\x00"))
	return mac.Sum(nil), nil
}

func header(p Proof) []byte {
	b := make([]byte, HeaderSize)
	copy(b, magic[:])
	copy(b[4:20], p.Identity[:])
	binary.BigEndian.PutUint64(b[20:28], p.Counter)
	binary.BigEndian.PutUint64(b[28:36], uint64(p.Expires))
	binary.BigEndian.PutUint32(b[36:40], p.Schema)
	return b
}

func tag(key []byte, p Proof, uin uint32, command, section uint16, payload []byte, routing ...[]byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("QQTang shop request v1\x00"))
	mac.Write(header(p))
	var binding [22]byte
	binary.BigEndian.PutUint32(binding[0:4], uin)
	binary.BigEndian.PutUint16(binding[4:6], command)
	binary.BigEndian.PutUint16(binding[16:18], section)
	if len(routing) != 0 {
		copy(binding[4:18], routing[0])
	}
	binary.BigEndian.PutUint32(binding[18:22], uint32(len(payload)))
	mac.Write(binding[:])
	mac.Write(payload)
	return mac.Sum(nil)
}

func Seal(master []byte, identity [16]byte, counter uint64, expires int64, uin uint32, command, section uint16, schema uint32, payload []byte, routing ...[]byte) ([]byte, error) {
	if err := validateRouting(command, section, routing); err != nil {
		return nil, err
	}
	if identity == [16]byte{} || counter == 0 || expires <= 0 || uin == 0 || command == 0 || schema == 0 || len(payload) > 0x7f2-ProofSize {
		return nil, errors.New("invalid shop proof context")
	}
	key, err := DeriveKey(master)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	p := Proof{Identity: identity, Counter: counter, Expires: expires, Schema: schema}
	out := make([]byte, 0, len(payload)+ProofSize)
	out = append(out, payload...)
	out = append(out, header(p)...)
	out = append(out, tag(key, p, uin, command, section, payload, routing...)...)
	return out, nil
}

func Split(payload []byte) ([]byte, Proof, bool, error) {
	var p Proof
	if len(payload) < ProofSize || string(payload[len(payload)-ProofSize:len(payload)-ProofSize+4]) != string(magic[:]) {
		return payload, p, false, nil
	}
	b := payload[len(payload)-ProofSize:]
	copy(p.Identity[:], b[4:20])
	p.Counter = binary.BigEndian.Uint64(b[20:28])
	p.Expires = int64(binary.BigEndian.Uint64(b[28:36]))
	p.Schema = binary.BigEndian.Uint32(b[36:40])
	copy(p.Tag[:], b[40:])
	if p.Identity == [16]byte{} || p.Counter == 0 || p.Expires <= 0 || p.Schema == 0 {
		return nil, p, true, errors.New("invalid shop proof header")
	}
	return payload[:len(payload)-ProofSize], p, true, nil
}

func Verify(key []byte, proof Proof, uin uint32, command, section uint16, payload []byte, now time.Time, routing ...[]byte) error {
	if err := validateRouting(command, section, routing); err != nil {
		return err
	}
	if len(key) != sha256.Size || proof.Identity == [16]byte{} || proof.Counter == 0 || proof.Schema == 0 || uin == 0 || command == 0 || len(payload) > 0x7f2-ProofSize {
		return errors.New("invalid shop proof context")
	}
	seconds := now.Unix()
	if proof.Expires < seconds || proof.Expires > seconds+60 {
		return errors.New("shop proof expired or future-dated")
	}
	if !hmac.Equal(proof.Tag[:], tag(key, proof, uin, command, section, payload, routing...)) {
		return errors.New("shop proof authentication failed")
	}
	return nil
}

func validateRouting(command, section uint16, routing [][]byte) error {
	if len(routing) > 1 || len(routing) == 1 && (len(routing[0]) != 14 || binary.BigEndian.Uint16(routing[0][:2]) != command || binary.BigEndian.Uint16(routing[0][12:14]) != section) {
		return errors.New("shop routing header is inconsistent")
	}
	return nil
}

func NegotiationTag(master []byte, uin uint32, version uint32, serverUnix int64, purpose string) ([]byte, error) {
	if len(master) != sha256.Size || uin == 0 || version != Version || serverUnix <= 0 || (purpose != "offer" && purpose != "accept") {
		return nil, fmt.Errorf("invalid shop negotiation context")
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("QQTang shop negotiation v1\x00"))
	mac.Write([]byte(purpose))
	mac.Write([]byte{0})
	var context [16]byte
	binary.BigEndian.PutUint32(context[:4], uin)
	binary.BigEndian.PutUint32(context[4:8], version)
	binary.BigEndian.PutUint64(context[8:], uint64(serverUnix))
	mac.Write(context[:])
	return mac.Sum(nil), nil
}

// ReplayWindow is shared by every shop connection of one password login.
// Its bounded set permits out-of-order arrival without accepting a replay.
type ReplayWindow struct {
	mu      sync.Mutex
	highest uint64
	seen    map[uint64]struct{}
}

func (w *ReplayWindow) Accept(counter uint64) bool {
	if counter == 0 {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if counter <= w.highest && w.highest-counter >= 256 {
		return false
	}
	if _, exists := w.seen[counter]; exists {
		return false
	}
	if counter > w.highest {
		w.highest = counter
	}
	if w.seen == nil {
		w.seen = make(map[uint64]struct{})
	}
	for old := range w.seen {
		if w.highest-old >= 256 {
			delete(w.seen, old)
		}
	}
	w.seen[counter] = struct{}{}
	return true
}
