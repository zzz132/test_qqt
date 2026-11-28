package shopauth

import (
	"bytes"
	"encoding/hex"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestProofBindsRequestAndExpiry(t *testing.T) {
	master := bytes.Repeat([]byte{0x31}, 32)
	identity := [16]byte{1, 2, 3}
	payload := []byte("complete original request")
	now := time.Unix(1795590000, 0)
	sealed, err := Seal(master, identity, 1, now.Unix()+30, 1000001, 0x35e, 0xffff, 0x1799, payload)
	if err != nil {
		t.Fatal(err)
	}
	original, p, present, err := Split(sealed)
	if err != nil || !present || !bytes.Equal(original, payload) {
		t.Fatalf("split: %t %v", present, err)
	}
	key, _ := DeriveKey(master)
	defer clear(key)
	if err := Verify(key, p, 1000001, 0x35e, 0xffff, original, now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Proof, *uint32, *uint16, *uint16, *[]byte, *time.Time)
	}{
		{"account", func(_ *Proof, u *uint32, _ *uint16, _ *uint16, _ *[]byte, _ *time.Time) { *u++ }},
		{"command", func(_ *Proof, _ *uint32, c *uint16, _ *uint16, _ *[]byte, _ *time.Time) { *c++ }},
		{"section", func(_ *Proof, _ *uint32, _ *uint16, s *uint16, _ *[]byte, _ *time.Time) { *s = 1 }},
		{"schema", func(p *Proof, _ *uint32, _ *uint16, _ *uint16, _ *[]byte, _ *time.Time) { p.Schema++ }},
		{"identity", func(p *Proof, _ *uint32, _ *uint16, _ *uint16, _ *[]byte, _ *time.Time) { p.Identity[0] ^= 1 }},
		{"counter", func(p *Proof, _ *uint32, _ *uint16, _ *uint16, _ *[]byte, _ *time.Time) { p.Counter++ }},
		{"payload", func(_ *Proof, _ *uint32, _ *uint16, _ *uint16, b *[]byte, _ *time.Time) { (*b)[0] ^= 1 }},
		{"expired", func(_ *Proof, _ *uint32, _ *uint16, _ *uint16, _ *[]byte, n *time.Time) { *n = n.Add(31 * time.Second) }},
		{"future", func(_ *Proof, _ *uint32, _ *uint16, _ *uint16, _ *[]byte, n *time.Time) {
			*n = n.Add(-31 * time.Second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, u, c, s, b, n := p, uint32(1000001), uint16(0x35e), uint16(0xffff), append([]byte(nil), payload...), now
			tc.change(&q, &u, &c, &s, &b, &n)
			if Verify(key, q, u, c, s, b, n) == nil {
				t.Fatal("modified request was accepted")
			}
		})
	}
	t.Log("cross-language vector:", hex.EncodeToString(sealed))
}

func TestReplayWindowAcrossConnectionsAndWrapBoundary(t *testing.T) {
	var w ReplayWindow
	if !w.Accept(10) || !w.Accept(8) || w.Accept(10) || w.Accept(0) {
		t.Fatal("reorder/replay policy")
	}
	if !w.Accept(300) || w.Accept(10) || !w.Accept(299) {
		t.Fatal("window eviction")
	}
	if !w.Accept(math.MaxUint64) || w.Accept(300) || w.Accept(math.MaxUint64) {
		t.Fatal("uint64 boundary")
	}
	var parallel ReplayWindow
	var accepted atomic.Int64
	var group sync.WaitGroup
	for range 64 {
		group.Add(1)
		go func() {
			defer group.Done()
			if parallel.Accept(1) {
				accepted.Add(1)
			}
		}()
	}
	group.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("same proof accepted %d times", accepted.Load())
	}
}

func TestNegotiationDomainSeparation(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	a, _ := NegotiationTag(key, 1000001, 1, 1795590000, "accept")
	b, _ := NegotiationTag(key, 1000001, 1, 1795590000, "offer")
	c, _ := NegotiationTag(key, 1000002, 1, 1795590000, "accept")
	d, _ := NegotiationTag(key, 1000001, 1, 1795590001, "accept")
	if bytes.Equal(a, b) || bytes.Equal(a, c) || bytes.Equal(a, d) {
		t.Fatal("negotiation domains collided")
	}
	if _, err := NegotiationTag(key, 1, 1, 1, "other"); err == nil {
		t.Fatal("unknown purpose accepted")
	}
}

func TestUnsignedAndTruncatedProofDoNotBecomeValid(t *testing.T) {
	key := bytes.Repeat([]byte{5}, 32)
	sealed, err := Seal(key, [16]byte{1}, 1, time.Now().Unix()+30, 1, 0x35e, 0xffff, 0x1799, make([]byte, 20))
	if err != nil {
		t.Fatal(err)
	}
	for cut := 1; cut <= ProofSize; cut++ {
		_, _, present, err := Split(sealed[:len(sealed)-cut])
		if present && err == nil {
			t.Fatalf("truncation %d parsed as valid proof", cut)
		}
	}
	if _, err := Seal(key, [16]byte{1}, 1, 1, 1, 1, 1, 1, make([]byte, 0x7f2-ProofSize+1)); err == nil {
		t.Fatal("native capacity overflow")
	}
}
