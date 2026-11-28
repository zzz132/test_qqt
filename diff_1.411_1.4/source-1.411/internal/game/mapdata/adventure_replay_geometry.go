package mapdata

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
)

// AdventureReplayGeometry reads the installed map's actual native collision
// grid for a labelled data reconstruction. It does not simulate PVE NPC AI.
func AdventureReplayGeometry(root string, stage AdventureMap) (CompetitiveBattlefield, error) {
	if stage.ID == 0 || filepath.Base(stage.FileName) != stage.FileName || stage.FileName == "" {
		return CompetitiveBattlefield{}, fmt.Errorf("invalid replay map identity")
	}
	data, err := os.ReadFile(filepath.Join(root, "map", stage.FileName))
	if err != nil {
		return CompetitiveBattlefield{}, err
	}
	if fmt.Sprintf("%X", md5.Sum(data)) != string(stage.MapHash[:]) {
		return CompetitiveBattlefield{}, fmt.Errorf("replay map changed after bootstrap")
	}
	elements, err := loadCompetitiveMapElements(filepath.Join(root, "object", "mapElem", "mapElem.py"))
	if err != nil {
		return CompetitiveBattlefield{}, err
	}
	return parseCompetitiveBattlefield(elements, data)
}
