// Package disconnectconfirm authenticates private current-generation queries.
package disconnectconfirm

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

const Magic = "QQTDST01"
const RequestSize = 97
const ResponseSize = 102
const (
	Unknown byte = 0
	Alive   byte = 1
	Closed  byte = 2
)

type Request struct {
	UIN                         uint32
	Identity, Generation, Nonce [16]byte
}
type Response struct {
	State                       byte
	Identity, Generation, Nonce [16]byte
	ServerTime                  int64
}
type Arm struct {
	Challenge, Identity, Generation [16]byte
	UIN, Section                    uint32
	Expires                         int64
}

func DeriveKey(master []byte) ([]byte, error) {
	if len(master) != 32 {
		return nil, fmt.Errorf("invalid master key")
	}
	m := hmac.New(sha256.New, master)
	m.Write([]byte("QQTang disconnect confirm key v1\x00"))
	return m.Sum(nil), nil
}
func tag(key []byte, domain string, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("QQTang disconnect confirm " + domain + " v1\x00"))
	m.Write(data)
	return m.Sum(nil)
}
func IsFrame(b []byte) bool { return len(b) >= 12 && string(b[4:12]) == Magic }
func EncodeRequest(key []byte, r Request) ([]byte, error) {
	if len(key) != 32 || r.UIN == 0 || r.Identity == ([16]byte{}) || r.Generation == ([16]byte{}) || r.Nonce == ([16]byte{}) {
		return nil, fmt.Errorf("invalid query")
	}
	b := make([]byte, 4)
	b = append(b, Magic...)
	b = append(b, 1)
	b = binary.BigEndian.AppendUint32(b, r.UIN)
	b = append(b, r.Identity[:]...)
	b = append(b, r.Generation[:]...)
	b = append(b, r.Nonce[:]...)
	b = append(b, tag(key, "request", b[4:])...)
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b, nil
}
func ParseRequest(b []byte) (r Request, err error) {
	if len(b) != RequestSize || !IsFrame(b) || b[12] != 1 || int(binary.BigEndian.Uint32(b)) != len(b) {
		return r, fmt.Errorf("invalid query frame")
	}
	r.UIN = binary.BigEndian.Uint32(b[13:])
	copy(r.Identity[:], b[17:33])
	copy(r.Generation[:], b[33:49])
	copy(r.Nonce[:], b[49:65])
	return r, nil
}
func VerifyRequest(key, b []byte) bool {
	return len(key) == 32 && len(b) == RequestSize && hmac.Equal(tag(key, "request", b[4:65]), b[65:])
}
func EncodeResponse(key []byte, r Response) ([]byte, error) {
	if len(key) != 32 || r.State > Closed {
		return nil, fmt.Errorf("invalid response")
	}
	b := make([]byte, 4)
	b = append(b, Magic...)
	b = append(b, 2, r.State)
	b = append(b, r.Identity[:]...)
	b = append(b, r.Generation[:]...)
	b = append(b, r.Nonce[:]...)
	b = binary.BigEndian.AppendUint64(b, uint64(r.ServerTime))
	b = append(b, tag(key, "response", b[4:])...)
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b, nil
}
func DecodeResponse(key, b []byte, want Request) (r Response, err error) {
	if len(key) != 32 || len(b) != ResponseSize || !IsFrame(b) || b[12] != 2 || int(binary.BigEndian.Uint32(b)) != len(b) || !hmac.Equal(tag(key, "response", b[4:70]), b[70:]) {
		return r, fmt.Errorf("invalid response")
	}
	r.State = b[13]
	copy(r.Identity[:], b[14:30])
	copy(r.Generation[:], b[30:46])
	copy(r.Nonce[:], b[46:62])
	r.ServerTime = int64(binary.BigEndian.Uint64(b[62:70]))
	if r.State > Closed || r.Identity != want.Identity || r.Generation != want.Generation || r.Nonce != want.Nonce {
		return Response{}, fmt.Errorf("response scope mismatch")
	}
	return r, nil
}
func ArmText(key []byte, a Arm) string {
	content := fmt.Sprintf("QQT_DSTATE1|arm|%x|%x|%x|%d|%d|%d", a.Challenge, a.Identity, a.Generation, a.UIN, a.Section, a.Expires)
	return content + "|" + hex.EncodeToString(tag(key, "arm", []byte(content)))
}
func ParseArm(key []byte, text string) (a Arm, err error) {
	p := strings.Split(text, "|")
	if len(key) != 32 || len(p) != 9 || p[0] != "QQT_DSTATE1" || p[1] != "arm" {
		return a, fmt.Errorf("invalid arm")
	}
	sig, e := hex.DecodeString(p[8])
	if e != nil || !hmac.Equal(sig, tag(key, "arm", []byte(strings.Join(p[:8], "|")))) {
		return a, fmt.Errorf("invalid arm tag")
	}
	for i, d := range []*[16]byte{&a.Challenge, &a.Identity, &a.Generation} {
		v, e := hex.DecodeString(p[i+2])
		if e != nil || len(v) != 16 {
			return Arm{}, fmt.Errorf("invalid arm identity")
		}
		copy(d[:], v)
	}
	u, e := strconv.ParseUint(p[5], 10, 32)
	if e != nil {
		return a, e
	}
	s, e := strconv.ParseUint(p[6], 10, 32)
	if e != nil {
		return a, e
	}
	a.Expires, e = strconv.ParseInt(p[7], 10, 64)
	a.UIN = uint32(u)
	a.Section = uint32(s)
	return a, e
}
