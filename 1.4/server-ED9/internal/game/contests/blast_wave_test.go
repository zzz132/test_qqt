package contests

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestBlastWaveReplayUsesOpeningColor(t *testing.T) {
	header, facts := serverDataFixture(t, Speedrun)
	begin, err := json.Marshal(header.Game)
	if err != nil {
		t.Fatal(err)
	}
	event := game.BombExplodeEvent{PlayerID: 2, Bombs: []game.ExplodedBomb{
		{PlayerID: 2, BombID: 255, Row: 5, Column: 6, RowMin: 4, RowMax: 6, ColumnMin: 4, ColumnMax: 8},
		{PlayerID: 2, BombID: 13, Row: 5, Column: 6, RowMin: 4, RowMax: 6, ColumnMin: 4, ColumnMax: 8},
		{PlayerID: 7, BombID: 255, Row: 5, Column: 6, RowMin: 4, RowMax: 6, ColumnMin: 4, ColumnMax: 8},
	}}
	body, err := event.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	blast, err := json.Marshal(game.GameEvent{Schema: game.NotifyBombExplode, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	for color, want := range map[byte]uint32{0: 0, 1: 0xff4ccefc, 2: 0xfffa88b5} {
		state, err := reduceServerData(ServerDataState{}, facts, "begin", begin, 0, color)
		if err != nil {
			t.Fatal(err)
		}
		state, err = reduceServerData(state, facts, "event", blast, 1100, color)
		if err != nil {
			t.Fatal(err)
		}
		if color == 0 {
			if len(state.flames) != 0 || state.newFlames {
				t.Fatal("old recording changed")
			}
			continue
		}
		if len(state.flames) != 1 || !state.newFlames {
			t.Fatalf("owner or special bomb filter: %+v", state.flames)
		}
		replay, err := renderServerDataRaw(state, 2)
		if err != nil || !bytes.Contains(replay, binary.LittleEndian.AppendUint32(nil, want)) {
			t.Fatalf("opening palette %d not replayed: %v", color, err)
		}
		state, err = reduceServerData(state, facts, "event", blast, 2200, color)
		if err != nil || len(state.flames) != 1 || state.flames[0].Until != 2700 {
			t.Fatalf("old flame survived beyond 500 ms: %+v %v", state.flames, err)
		}
	}
}
