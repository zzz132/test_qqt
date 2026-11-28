package game

import (
	"bytes"
	"math/rand"
	"sync"
	"testing"
)

func TestQQT1PreparedRelayCodecExactRecipientIndexes(t *testing.T) {
	rng := rand.New(rand.NewSource(20261012))
	comparisons := 0
	for size := 0; size <= 930; size += 13 {
		for _, random := range []bool{false, true} {
			plain := bytes.Repeat([]byte{0, 77, 0, 3, 255, 0, 0}, size/7+1)[:size]
			if random {
				rng.Read(plain)
			}
			source := relayCodecFixture(t, plain, 7)
			prepared, ok := PrepareRelayCodec(source)
			if !ok {
				t.Fatal("valid source preparation failed", size)
			}
			at, _ := relayCodecBatchOffset(source, true)
			for routes := 1; routes <= 8; routes++ {
				full := relayCodecCipherFixture(t, source[at:], routes)
				packets := [][]byte{full}
				for target := 0; target < routes; target++ {
					packets = append(packets, CompactLegacyUDPMulticastForTarget(make([]byte, len(full)), full, uint16(target+2)))
				}
				for _, packet := range packets {
					expected, selected := EncodeRelayCodec(packet)
					got, matched := prepared.Encode(packet)
					if !matched || (got != nil) != selected || !bytes.Equal(got, expected) {
						t.Fatalf("size=%d random=%t routes=%d: original codec bytes differ", size, random, routes)
					}
					if selected {
						decoded, err := DecodeRelayCodec(got, len(packet))
						if err != nil || !bytes.Equal(decoded, packet) {
							t.Fatal("native bytes changed", err)
						}
					}
					comparisons++
				}
			}
		}
	}
	t.Logf("%d independent original/prepared compressed-byte comparisons", comparisons)
}

func TestQQT1PreparedRelayCodecOwnedBodyAndRejectsDifferentPayload(t *testing.T) {
	source := relayCodecFixture(t, bytes.Repeat([]byte{0, 77, 1, 0}, 100), 7)
	before := bytes.Clone(source)
	prepared, _ := PrepareRelayCodec(source)
	source[len(source)-1] ^= 128
	expected, _ := EncodeRelayCodec(before)
	got, matched := prepared.Encode(before)
	if !matched || !bytes.Equal(got, expected) {
		t.Fatal("preparation aliased caller scratch")
	}
	got[0] ^= 128
	got, matched = prepared.Encode(before)
	if !matched || !bytes.Equal(got, expected) {
		t.Fatal("returned encoding aliased preparation")
	}
	other := relayCodecFixture(t, bytes.Repeat([]byte{0, 33, 1, 0}, 100), 7)
	for _, packet := range [][]byte{other, source, nil, before[:39], make([]byte, 1025)} {
		if encoded, matched := prepared.Encode(packet); matched || encoded != nil {
			t.Fatal("different/invalid body reused")
		}
	}
	var absent *PreparedRelayCodec
	if encoded, matched := absent.Encode(before); matched || encoded != nil {
		t.Fatal("nil preparation selected")
	}
	if _, ok := PrepareRelayCodec(source); ok {
		t.Fatal("bad checksum prepared")
	}
}

func TestQQT1PreparedRelayCodecConcurrentReadAndUnprofitable(t *testing.T) {
	source := relayCodecFixture(t, bytes.Repeat([]byte{0, 77, 0, 3}, 120), 7)
	prepared, _ := PrepareRelayCodec(source)
	var wg sync.WaitGroup
	for target := 2; target <= 8; target++ {
		packet := CompactLegacyUDPMulticastForTarget(make([]byte, len(source)), source, uint16(target))
		expected, _ := EncodeRelayCodec(packet)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 64; i++ {
				got, matched := prepared.Encode(packet)
				if !matched || !bytes.Equal(got, expected) {
					t.Error("concurrent preparation changed")
				}
			}
		}()
	}
	wg.Wait()
	random := make([]byte, 990)
	rand.New(rand.NewSource(112)).Read(random)
	packet := relayCodecFixture(t, random, 1)
	unprofitable, ok := PrepareRelayCodec(packet)
	if !ok {
		t.Fatal("valid incompressible payload preparation failed")
	}
	if got, matched := unprofitable.Encode(packet); !matched || got != nil {
		t.Fatal("unprofitable input should retain raw path")
	}
}

func BenchmarkQQT1RelayRecipientPreparation(b *testing.B) {
	source := relayCodecFixture(b, bytes.Repeat([]byte{0, 77, 0, 3, 255, 0, 0}, 74), 7)
	for _, compact := range []bool{false, true} {
		name := "full"
		if compact {
			name = "compacted"
		}
		packets := make([][]byte, 7)
		for target := range packets {
			packets[target] = source
			if compact {
				packets[target] = CompactLegacyUDPMulticastForTarget(make([]byte, len(source)), source, uint16(target+2))
			}
		}
		b.Run(name+"/old", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for _, p := range packets {
					EncodeRelayCodec(p)
				}
			}
		})
		b.Run(name+"/prepared", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				prepared, _ := PrepareRelayCodec(packets[0])
				for _, p := range packets {
					prepared.Encode(p)
				}
			}
		})
	}
}
