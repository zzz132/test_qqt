package game

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestValidateBombExplodeBoundaries(t *testing.T) {
	// These are body-parser limits, not a claim that the largest body fits
	// every transport envelope. Zero inner IDs retain the old parser contract.
	for _, counts := range [][3]int{{1, 0, 0}, {8, 4, 4}, {60, 0, 0}, {64, 32, 32}} {
		t.Run(fmt.Sprint(counts), func(t *testing.T) {
			body := make([]byte, 9+counts[0]*13+counts[1]*4+counts[2]*6)
			binary.BigEndian.PutUint16(body, 30001)
			binary.BigEndian.PutUint32(body[2:], 4321)
			mapCount := 7 + counts[0]*13
			itemCount := mapCount + 1 + counts[1]*4
			body[6], body[mapCount], body[itemCount] = byte(counts[0]), byte(counts[1]), byte(counts[2])
			original := bytes.Clone(body)
			event := GameEvent{Schema: NotifyBombExplode, Body: body}
			if err := ValidateBombExplodeEvent(event); err != nil {
				t.Fatal(err)
			}
			got, err := ParseBombExplodeEvent(event)
			if err != nil || got.PlayerID != 30001 || got.ClientTime != 4321 ||
				got.BombCount != counts[0] || got.MapElemCount != counts[1] || got.ItemCount != counts[2] ||
				len(got.Bombs) != counts[0] || len(got.MapElems) != counts[1] || len(got.Items) != counts[2] ||
				got.MapElems == nil || got.Items == nil {
				t.Fatalf("parsed = %+v, error = %v", got, err)
			}
			var validationErr error
			if allocations := testing.AllocsPerRun(100, func() {
				validationErr = ValidateBombExplodeEvent(event)
			}); allocations != 0 || validationErr != nil {
				t.Fatalf("valid preflight allocations = %g, error = %v", allocations, validationErr)
			}
			for end := 0; end < len(body); end++ {
				if err := ValidateBombExplodeEvent(GameEvent{Schema: NotifyBombExplode, Body: body[:end]}); err == nil {
					t.Fatalf("accepted incomplete body at %d/%d", end, len(body))
				}
			}
			for _, bad := range []struct{ offset, value int }{
				{6, 0}, {6, 65}, {mapCount, 33}, {itemCount, 33},
			} {
				mutated := bytes.Clone(body)
				mutated[bad.offset] = byte(bad.value)
				if err := ValidateBombExplodeEvent(GameEvent{Schema: NotifyBombExplode, Body: mutated}); err == nil {
					t.Fatalf("accepted counter at %d set to %d", bad.offset, bad.value)
				}
			}
			if err := ValidateBombExplodeEvent(GameEvent{Schema: NotifyBombExplode, Body: append(bytes.Clone(body), 0)}); err == nil {
				t.Fatal("accepted trailing byte")
			}
			if err := ValidateBombExplodeEvent(GameEvent{Schema: PlayerBeExploded, Body: body}); err == nil {
				t.Fatal("accepted a different schema")
			}
			if !bytes.Equal(body, original) {
				t.Fatal("preflight or parser modified the caller's body")
			}
		})
	}
}
