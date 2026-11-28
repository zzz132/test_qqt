package disconnectconfirm

import (
	"bytes"
	"testing"
)

func TestWireScopeAndTamper(t *testing.T) {
	key, _ := DeriveKey(bytes.Repeat([]byte{3}, 32))
	r := Request{UIN: 123, Identity: [16]byte{1}, Generation: [16]byte{2}, Nonce: [16]byte{3}}
	b, e := EncodeRequest(key, r)
	if e != nil || len(b) != RequestSize {
		t.Fatal(e, len(b))
	}
	p, e := ParseRequest(b)
	if e != nil || p != r || !VerifyRequest(key, b) {
		t.Fatal("request")
	}
	for i := range b {
		v := append([]byte(nil), b...)
		v[i] ^= 1
		p, e := ParseRequest(v)
		_ = p
		if e == nil && VerifyRequest(key, v) {
			t.Fatal("accepted mutated request", i)
		}
	}
	reply, e := EncodeResponse(key, Response{State: Closed, Identity: r.Identity, Generation: r.Generation, Nonce: r.Nonce, ServerTime: 123})
	if e != nil || len(reply) != ResponseSize {
		t.Fatal(e, len(reply))
	}
	got, e := DecodeResponse(key, reply, r)
	if e != nil || got.State != Closed {
		t.Fatal(e)
	}
	for i := range reply {
		v := append([]byte(nil), reply...)
		v[i] ^= 1
		if _, e := DecodeResponse(key, v, r); e == nil {
			t.Fatal("accepted mutated reply", i)
		}
	}
	stale := r
	stale.Nonce[0]++
	if _, e := DecodeResponse(key, reply, stale); e == nil {
		t.Fatal("old nonce")
	}
	arm := Arm{Challenge: [16]byte{1}, Identity: r.Identity, Generation: r.Generation, UIN: r.UIN, Section: 9, Expires: 999}
	text := ArmText(key, arm)
	parsed, e := ParseArm(key, text)
	if e != nil || parsed != arm {
		t.Fatal(e)
	}
	if _, e := ParseArm(bytes.Repeat([]byte{7}, 32), text); e == nil {
		t.Fatal("wrong key")
	}
}
