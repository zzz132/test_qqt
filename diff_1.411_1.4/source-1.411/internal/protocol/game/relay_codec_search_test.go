package game

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

// Frozen exhaustive encoder from 26fe7ea. Keep this independent of the indexed
// search: equal decompressed output alone would miss changed tie-breaking,
// compressed sizes and the authenticated-wire selection boundary.
func relayCodecPackReference(data []byte) []byte {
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
		for back := 1; back <= at && back <= 255; back++ {
			n := 0
			for n < 130 && at+n < len(data) && data[at+n] == data[at+n-back] {
				n++
			}
			if n > best {
				best, distance = n, back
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

func TestRelayCodecSearchPreservesCanonicalTokens(t *testing.T) {
	cases := 0
	check := func(data []byte) {
		t.Helper()
		original := bytes.Clone(data)
		want := relayCodecPackReference(data)
		got := relayCodecPack(data)
		if !bytes.Equal(got, want) || !bytes.Equal(data, original) {
			t.Fatalf("case %d len %d: changed input or tokens\ndata=%x\nwant=%x\ngot=%x", cases, len(data), data, want, got)
		}
		cases++
	}
	// Exhaustive binary words include overlapping copies and equal-length ties.
	for n := 0; n <= 12; n++ {
		for word := 0; word < 1<<n; word++ {
			data := make([]byte, n)
			for i := range data {
				data[i] = byte((word >> i) & 1)
			}
			check(data)
		}
	}
	rng := rand.New(rand.NewSource(20261011))
	for n := 0; n <= RelayCodecMaxSize; n++ {
		for _, alphabet := range []int{1, 4, 16, 256} {
			data := make([]byte, n)
			for i := range data {
				data[i] = byte(rng.Intn(alphabet))
			}
			check(data)
		}
	}
	// Matches just inside/outside the distance window, and beyond match/literal
	// limits. Candidate chains must retain skipped positions and hash collisions.
	for distance := 1; distance <= 260; distance++ {
		pattern := make([]byte, distance)
		rng.Read(pattern)
		data := bytes.Repeat(pattern, RelayCodecMaxSize/distance+1)[:RelayCodecMaxSize]
		check(data)
	}
	t.Logf("%d exact canonical-token comparisons", cases)
}

func BenchmarkRelayCodecSearch(b *testing.B) {
	rng := rand.New(rand.NewSource(42))
	random := make([]byte, 1024)
	rng.Read(random)
	for name, data := range map[string][]byte{
		"zero":       make([]byte, 1024),
		"random":     random,
		"structured": bytes.Repeat([]byte{0, 0, 0, 77, 0, 1, 0, 0, 4, 5, 0, 1}, 64),
		"short":      random[:160],
	} {
		for _, ref := range []bool{true, false} {
			b.Run(fmt.Sprintf("%s/reference_%t", name, ref), func(b *testing.B) {
				encode := relayCodecPack
				if ref {
					encode = relayCodecPackReference
				}
				b.ReportAllocs()
				b.SetBytes(int64(len(data)))
				for b.Loop() {
					_ = encode(data)
				}
			})
		}
	}
}
