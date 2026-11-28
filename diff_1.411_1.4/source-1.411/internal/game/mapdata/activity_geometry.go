package mapdata

import (
	"os"
	"path/filepath"
)

// PVE geometry uses the same native tile format. Read only the two collision
// layers; PVE-specific tails must not be parsed as competitive item tables.
func (c *Catalog) ActivityGeometry(mapID uint32) (CompetitiveBattlefield, []CompetitiveCell, bool) {
	if m, ok := c.CompetitiveMap(mapID); ok {
		return m.Battlefield, m.AirborneCells, true
	}
	m, ok := c.Map(mapID)
	if !ok || c.clientRoot == "" {
		return CompetitiveBattlefield{}, nil, false
	}
	data, err := os.ReadFile(filepath.Join(c.clientRoot, "map", m.FileName))
	if err != nil {
		return CompetitiveBattlefield{}, nil, false
	}
	field, err := parseCompetitiveBattlefield(c.activityElements, data)
	if err != nil {
		return CompetitiveBattlefield{}, nil, false
	}
	// Adventure native maps may be 40x40. They use ground objects, not
	// the competitive bird's fixed 15x13 dispatch bounds.
	cells := []CompetitiveCell{}
	for row := 0; row < int(field.Height); row++ {
		for col := 0; col < int(field.Width); col++ {
			cell, ok := field.Cell(row, col)
			if ok && cell.Collision == CompetitiveCellOpen && !cell.MapElementOccupied {
				cells = append(cells, CompetitiveCell{Row: byte(row), Col: byte(col)})
			}
		}
	}
	return field, cells, true
}
