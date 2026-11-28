package contests

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"qqtang/internal/game/scenedata"
	"qqtang/internal/protocol/game"
)

func reduceServerData(previous, facts ServerDataState, kind string, payload []byte, elapsed uint32, color byte) (ServerDataState, error) {
	out := facts
	out.blastWave = color
	out.newFlames = false
	out.flames = nil
	for _, flame := range previous.flames {
		if elapsed < flame.Until {
			out.flames = append(out.flames, flame)
		}
	}
	out.Actors = append([]ServerDataActor(nil), previous.Actors...)
	out.Bubbles = append([]ServerDataBubble(nil), previous.Bubbles...)
	out.Geometry = previous.Geometry
	out.Damage = previous.Damage
	if kind == "begin" || kind == "stage" {
		var start game.GameBeginData
		if json.Unmarshal(payload, &start) != nil || start.MapID != facts.Battle.MapID || start.ItemSeed != facts.Battle.ItemSeed || start.SpawnSeed == 0 {
			return out, fmt.Errorf("data stage start identity invalid")
		}
		out.Actors, out.Bubbles, out.flames = nil, nil, nil
		out.Geometry = facts.Geometry
	}
	out.Geometry.Collision = append([]byte(nil), out.Geometry.Collision...)
	out.Geometry.Objects = append([]uint32(nil), out.Geometry.Objects...)
	g := out.Geometry
	if g.MapID != out.Battle.MapID || g.Width == 0 || g.Height == 0 || g.Width > 256 || g.Height > 256 || int(g.Width)*int(g.Height) > 3600 || len(g.Collision) != int(g.Width)*int(g.Height) || len(g.Objects) != len(g.Collision) || len(g.MapHash) != 32 {
		return out, fmt.Errorf("server data geometry missing")
	}
	actor := func(id uint16) *ServerDataActor {
		for i := range out.Actors {
			if out.Actors[i].ID == id {
				return &out.Actors[i]
			}
		}
		out.Actors = append(out.Actors, ServerDataActor{ID: id})
		return &out.Actors[len(out.Actors)-1]
	}
	for _, player := range out.Battle.Players {
		a := actor(player.Participant.PlayerID)
		a.Dead = !player.Alive
	}
	if kind == "event" {
		var event game.GameEvent
		if json.Unmarshal(payload, &event) != nil {
			return out, fmt.Errorf("invalid accepted data event")
		}
		switch event.Schema {
		case game.PlayerMoveSchema:
			movement, err := game.ParsePlayerMove(event.Body)
			if err != nil {
				return out, err
			}
			for _, entry := range movement.Entries {
				a := actor(entry.PlayerID)
				a.X, a.Y, a.Known = entry.Move.CurrentPosX, entry.Move.CurrentPosY, true
			}
		case game.PlayerUseBomb:
			bomb, err := game.ParsePlayerUseBombEvent(event)
			if err != nil {
				return out, err
			}
			if int(bomb.Row) >= int(g.Height) || int(bomb.Column) >= int(g.Width) {
				return out, fmt.Errorf("observed bubble outside map")
			}
			found := false
			for _, old := range out.Bubbles {
				found = found || old.PlayerID == bomb.PlayerID && old.ID == bomb.BombID
			}
			if !found {
				out.Bubbles = append(out.Bubbles, ServerDataBubble{ID: bomb.BombID, PlayerID: bomb.PlayerID, Row: bomb.Row, Column: bomb.Column, Power: bomb.Power})
			}
		case game.NotifyBombExplode:
			explosion, err := game.ParseBombExplodeEvent(event)
			if err != nil {
				return out, err
			}
			if color != 0 && len(out.Battle.Players) == 1 {
				owner := out.Battle.Players[0].Participant.PlayerID
				for _, bomb := range explosion.Bombs {
					if bomb.PlayerID != owner || bomb.BombID == 9 || bomb.BombID == 13 || bomb.BombID == 14 ||
						bomb.RowMin > bomb.Row || bomb.Row > bomb.RowMax || uint16(bomb.RowMax) >= g.Height ||
						bomb.ColumnMin > bomb.Column || bomb.Column > bomb.ColumnMax || uint16(bomb.ColumnMax) >= g.Width {
						continue
					}
					if len(out.flames) == 64 {
						out.flames = out.flames[1:]
					}
					out.flames = append(out.flames, serverDataFlame{Bomb: bomb, Until: elapsed + 500})
					out.newFlames = true
				}
			}
			kept := out.Bubbles[:0]
			for _, bubble := range out.Bubbles {
				removed := false
				for _, bomb := range explosion.Bombs {
					removed = removed || bubble.PlayerID == bomb.PlayerID && bubble.Row == bomb.Row && bubble.Column == bomb.Column
				}
				if !removed {
					kept = append(kept, bubble)
				}
			}
			out.Bubbles = kept
			for _, element := range explosion.MapElems {
				at := int(element.Row)*int(g.Width) + int(element.Column)
				if int(element.Row) >= int(g.Height) || int(element.Column) >= int(g.Width) {
					return out, fmt.Errorf("destroyed geometry outside map")
				}
				out.Geometry.Collision[at] = 0
				out.Geometry.Objects[at] = 0
			}
		}
	}
	if kind == "npc_death" || kind == "player_death" {
		var death game.PlayerDeathEvent
		if json.Unmarshal(payload, &death) != nil || death.PlayerID == 0 {
			return out, fmt.Errorf("data death identity invalid")
		}
		a := actor(death.PlayerID)
		a.X, a.Y, a.Known, a.Dead = death.PosX, death.PosY, true, true
	}
	if kind == "damage" {
		var hit struct {
			Damage uint32 `json:"damage"`
		}
		if json.Unmarshal(payload, &hit) != nil || hit.Damage == 0 || math.MaxUint64-out.Damage < uint64(hit.Damage) {
			return out, fmt.Errorf("invalid data damage")
		}
		out.Damage += uint64(hit.Damage)
	}
	if len(out.Actors) > 256 || len(out.Bubbles) > 128 {
		return out, fmt.Errorf("observed state exceeds bounded replay")
	}
	for _, a := range out.Actors {
		if a.ID == 0 || a.Known && (uint32(a.X) > uint32(g.Width)*40 || uint32(a.Y) > uint32(g.Height)*40) {
			return out, fmt.Errorf("observed actor outside geometry")
		}
	}
	sort.Slice(out.Actors, func(i, j int) bool { return out.Actors[i].ID < out.Actors[j].ID })
	sort.Slice(out.Bubbles, func(i, j int) bool {
		if out.Bubbles[i].PlayerID != out.Bubbles[j].PlayerID {
			return out.Bubbles[i].PlayerID < out.Bubbles[j].PlayerID
		}
		return out.Bubbles[i].ID < out.Bubbles[j].ID
	})
	return out, nil
}

// Encode only supported QSC2 geometry, not a guessed original scene. Walls
// come from the actual map; actors appear only after observed coordinates.
func renderServerData(state ServerDataState, sequence uint32) ([]byte, error) {
	raw, err := renderServerDataRaw(state, sequence)
	if err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	writer := zlib.NewWriter(&encoded)
	if _, err := writer.Write(raw); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func renderServerDataRaw(state ServerDataState, sequence uint32) ([]byte, error) {
	commands := [][]byte{}
	clear := make([]byte, 66)
	binary.LittleEndian.PutUint16(clear[2:], 16)
	binary.LittleEndian.PutUint32(clear[16:], 0xff111b24)
	binary.LittleEndian.PutUint16(clear[24:], 800)
	binary.LittleEndian.PutUint16(clear[26:], 600)
	commands = append(commands, clear)
	rect := func(x, y, w, h float32, color uint32) {
		c := make([]byte, 66)
		c[0], c[1] = 1, 4
		binary.LittleEndian.PutUint16(c[2:], 16)
		c[4], c[5], c[6], c[7], c[9] = 2, 1, 8, 8, 108
		c[10], c[11], c[12], c[13], c[14], c[15] = 2, 0, 0, 2, 0, 0
		binary.LittleEndian.PutUint16(c[24:], 800)
		binary.LittleEndian.PutUint16(c[26:], 600)
		binary.LittleEndian.PutUint16(c[64:], 6)
		for _, p := range [][2]float32{{x, y}, {x + w, y}, {x, y + h}, {x, y + h}, {x + w, y}, {x + w, y + h}} {
			for _, v := range []float32{p[0], p[1], 0, 0, 0} {
				c = binary.LittleEndian.AppendUint32(c, math.Float32bits(v))
			}
			c = binary.LittleEndian.AppendUint32(c, color)
		}
		commands = append(commands, c)
	}
	g := state.Geometry
	cell := float32(36)
	if g.Width > 20 || g.Height > 15 {
		cell = 18
	}
	if horizontal := float32(760 / int(g.Width)); horizontal < cell {
		cell = horizontal
	}
	if vertical := float32(490 / int(g.Height)); vertical < cell {
		cell = vertical
	}
	for row := 0; row < int(g.Height); row++ {
		for col := 0; col < int(g.Width); {
			collision := g.Collision[row*int(g.Width)+col]
			end := col + 1
			for end < int(g.Width) && g.Collision[row*int(g.Width)+end] == collision {
				end++
			}
			color := uint32(0xff243c45)
			if collision == 1 {
				color = 0xff9e774b
			}
			if collision == 2 {
				color = 0xff697982
			}
			rect(20+float32(col)*cell, 32+float32(row)*cell, float32(end-col)*cell-1, cell-1, color)
			col = end
		}
	}
	flameColor := uint32(0xff4ccefc)
	if state.blastWave == 2 {
		flameColor = 0xfffa88b5
	}
	for _, flame := range state.flames {
		b := flame.Bomb
		rect(20+float32(b.ColumnMin)*cell, 32+float32(b.Row)*cell+cell/3,
			(float32(b.ColumnMax)-float32(b.ColumnMin)+1)*cell, cell/3, flameColor)
		rect(20+float32(b.Column)*cell+cell/3, 32+float32(b.RowMin)*cell,
			cell/3, (float32(b.RowMax)-float32(b.RowMin)+1)*cell, flameColor)
	}
	for _, b := range state.Bubbles {
		rect(20+float32(b.Column)*cell+cell/4, 32+float32(b.Row)*cell+cell/4, cell/2, cell/2, 0xff66b7ff)
	}
	for _, a := range state.Actors {
		if !a.Known {
			continue
		}
		color := uint32(0xff66ecab)
		if a.Dead {
			color = 0xfff15f66
		}
		rect(20+float32(a.X)/40*cell-4, 32+float32(a.Y)/40*cell-4, 8, 8, color)
	}
	// The timeline and NPC progress are facts, not inferred animations.
	expected := state.Battle.ExpectedNPCDeaths
	if expected > 0 {
		rect(20, 550, 540*float32(state.Battle.NPCDeaths)/float32(expected), 8, 0xff68c7c1)
	}
	label := []byte(fmt.Sprintf("server-data-v1;map=%d;npc=%d/%d;damage=%d;unknown-native-animation", state.Battle.MapID, state.Battle.NPCDeaths, expected, state.Damage))
	raw := append([]byte("QSC2"), make([]byte, 16)...)
	binary.LittleEndian.PutUint32(raw[4:], sequence)
	binary.LittleEndian.PutUint16(raw[8:], 800)
	binary.LittleEndian.PutUint16(raw[10:], 600)
	binary.LittleEndian.PutUint16(raw[12:], uint16(len(commands)))
	binary.LittleEndian.PutUint16(raw[14:], uint16(len(label)))
	for _, c := range commands {
		raw = append(raw, c...)
	}
	raw = append(raw, label...)
	if _, _, err := scenedata.ValidateFrame(raw); err != nil {
		return nil, err
	}
	return raw, nil
}
