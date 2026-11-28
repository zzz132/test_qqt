// Package practice prepares offline competitive games with the server's rules.
package practice

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	"qqtang/internal/game/mapdata"
)

const Version uint32 = 1

// WriteRecipe is the bounded little-endian interface consumed by qqtfeatures.
// It contains item quantities and objective coordinates. Item positions remain
// owned by the native map generator, exactly as in an online game.
func WriteRecipe(w io.Writer, entry mapdata.CompetitiveMap, seed uint32) error {
	if seed == 0 || entry.ID == 0 || len(entry.FileName) >= 64 ||
		strings.ContainsAny(entry.FileName, "/\\\x00\"") || !strings.HasSuffix(entry.FileName, ".map") {
		return fmt.Errorf("invalid practice map or seed")
	}
	if _, ok := mapdata.LookupCompetitiveRuleByNativeID(entry.NativeRule); !ok {
		return fmt.Errorf("unsupported practice rule %d", entry.NativeRule)
	}
	roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
		ItemSeed: seed, ParticipantCount: 1, LargestTeamSize: 1, BossActive: false,
	})
	if err != nil {
		return err
	}
	// Rule 8 reuses the recipe quantity table for its staged ground pool.
	// The paired native adapter writes it to GAME_BEGIN.Items, not NewItems.
	if entry.NativeRule == 8 {
		roll.FinalItems = roll.PendingItems
	}
	if len(roll.FinalItems) > 100 || len(entry.ObjectiveCells) > 8 {
		return fmt.Errorf("practice recipe exceeds native capacity")
	}
	baseSize := 152 + 6*len(roll.FinalItems) + 4*len(entry.ObjectiveCells)
	size := baseSize
	if entry.NativeRule == 4 || entry.NativeRule == 5 {
		if len(roll.PendingItems) > 32 {
			return fmt.Errorf("practice delayed table exceeds native capacity")
		}
		size += 6 + 6*len(roll.PendingItems)
	}
	buf := make([]byte, size)
	copy(buf, "QPR1")
	for index, value := range []uint32{Version, entry.ID, entry.NativeRule, seed} {
		binary.LittleEndian.PutUint32(buf[4+4*index:], value)
	}
	copy(buf[20:52], entry.MapHash[:])
	digest := mapdata.DefaultCompetitiveMapRulesDigest()
	copy(buf[52:84], digest[:])
	copy(buf[84:148], entry.FileName)
	binary.LittleEndian.PutUint16(buf[148:], uint16(len(roll.FinalItems)))
	binary.LittleEndian.PutUint16(buf[150:], uint16(len(entry.ObjectiveCells)))
	offset := 152
	special := false
	for _, item := range roll.FinalItems {
		if item.SceneID >= 150 && item.SceneID < 166 {
			special = true
		} else if special {
			return fmt.Errorf("ordinary item follows objective item")
		}
		if item.SceneID == 0 || item.Quantity <= 0 {
			return fmt.Errorf("invalid practice item")
		}
		binary.LittleEndian.PutUint32(buf[offset:], item.SceneID)
		binary.LittleEndian.PutUint16(buf[offset+4:], uint16(item.Quantity))
		offset += 6
	}
	for _, cell := range entry.ObjectiveCells {
		binary.LittleEndian.PutUint16(buf[offset:], uint16(cell.Row))
		binary.LittleEndian.PutUint16(buf[offset+2:], uint16(cell.Col))
		offset += 4
	}
	if entry.NativeRule == 4 || entry.NativeRule == 5 {
		copy(buf[offset:], "QPD1")
		binary.LittleEndian.PutUint16(buf[offset+4:], uint16(len(roll.PendingItems)))
		offset += 6
		for _, item := range roll.PendingItems {
			binary.LittleEndian.PutUint32(buf[offset:], item.SceneID)
			binary.LittleEndian.PutUint16(buf[offset+4:], uint16(item.Quantity))
			offset += 6
		}
	}
	n, err := w.Write(buf)
	if err == nil && n != len(buf) {
		err = io.ErrShortWrite
	}
	return err
}
