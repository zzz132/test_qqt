package game

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"
)

func TestInspectRoomFastPacketOwnsStorage(t *testing.T) {
	for _, fixture := range []struct{ name, wire string }{
		{"move", capturedRoomMovePacket}, {"bomb", capturedRoomBombPacket}, {"gameplay", capturedMatchFastPacket},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			packet := decodeRoomFastVector(t, fixture.wire)
			got, err := InspectRoomFastPacket(packet)
			if err != nil {
				t.Fatal(err)
			}
			// A serialized snapshot cannot alias any returned mutable field.
			want, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			check := func(view RoomFastPacketInspection) {
				t.Helper()
				encoded, err := json.Marshal(view)
				if err != nil || !bytes.Equal(encoded, want) {
					t.Error("inspection shares mutable storage", err)
				}
			}
			clear(packet)
			check(got)
			for _, field := range []*[]byte{&got.Plaintext, &got.BatchData} {
				owned := bytes.Clone(*field)
				clear(*field)
				*field = owned
				check(got)
			}
			var data *[]byte
			if len(got.Events) != 0 {
				data = &got.Events[0].Data
			} else {
				data = &got.GameplayPackages[0].Messages[0].Data
			}
			owned := bytes.Clone(*data)
			clear(*data)
			*data = owned
			check(got)

			packet = decodeRoomFastVector(t, fixture.wire)
			var workers sync.WaitGroup
			for worker := 0; worker < 8; worker++ {
				workers.Add(1)
				go func() {
					defer workers.Done()
					for iteration := 0; iteration < 16; iteration++ {
						view, err := InspectRoomFastPacket(packet)
						if err != nil {
							t.Error(err)
							return
						}
						check(view)
						clear(view.Plaintext)
						clear(view.BatchData)
					}
				}()
			}
			workers.Wait()
			check(got)
		})
	}
}
