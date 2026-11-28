package mapdata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemdelivery"
)

// The opt-in root must be an existing paired-package resource tree. This test
// never runs or modifies a client/server process and is skipped without input.
func TestWorkbookPairedResourceMapCapacity(t *testing.T) {
	root := os.Getenv("QQT_WORKBOOK_CLIENT_ROOT")
	if root == "" {
		t.Skip("paired resource input not provided")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	type source struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}
	type row struct {
		MapID          uint32 `json:"map_id"`
		File           string `json:"file"`
		SHA256         string `json:"sha256"`
		Family         string `json:"family"`
		NativeRule     uint32 `json:"native_rule"`
		HiddenCapacity int    `json:"hidden_capacity"`
		BossCandidates int    `json:"boss_candidates"`
		WorkbookCell   string `json:"workbook_cell"`
		MaximumPending int    `json:"maximum_observed_pending"`
		Plans          int    `json:"plans"`
	}
	report := struct {
		Root           string   `json:"root"`
		Files          []source `json:"source_files"`
		Maps           []row    `json:"maps"`
		Plans          int      `json:"plans"`
		RuntimeEnabled bool     `json:"runtime_enabled"`
	}{Root: root}
	for _, name := range []string{"map/mapDesc.py", "object/mapElem/mapElem.py", "config/Continue.ini"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(data)
		report.Files = append(report.Files, source{path, hex.EncodeToString(hash[:])})
	}
	scoped := 0
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, ok := catalog.CompetitiveMapMetadata(id)
		if !ok {
			t.Fatal("catalog lost map metadata")
		}
		cell, _ := itemdelivery.WorkbookRanges(itemdelivery.Map{ID: id, Family: entry.Family, NativeRule: entry.NativeRule})
		if cell == "" && len(entry.BossCandidates) == 0 {
			continue
		}
		if cell != "" {
			scoped++
		}
		path := filepath.Join(root, "map", entry.FileName)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(data)
		record := row{MapID: id, File: entry.FileName, SHA256: hex.EncodeToString(hash[:]), Family: entry.Family, NativeRule: entry.NativeRule, HiddenCapacity: len(entry.HiddenItemCells), BossCandidates: len(entry.BossCandidates), WorkbookCell: cell}
		seen := map[CompetitiveCell]bool{}
		for _, position := range entry.HiddenItemCells {
			if position.Row >= 13 || position.Col >= 15 || seen[position] {
				t.Fatalf("map %d invalid/duplicate hidden position %+v", id, position)
			}
			seen[position] = true
		}
		for seed := uint32(1); seed <= 128; seed++ {
			for _, boss := range []bool{false, true} {
				if !boss && cell == "" || boss && len(entry.BossCandidates) == 0 {
					continue
				}
				options := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1, BossActive: boss}
				plan, err := entry.PlanWorkbookItems(options)
				if err != nil {
					t.Fatalf("map %d seed %d boss=%v: %v", id, seed, boss, err)
				}
				if plan.HiddenCapacity != len(entry.HiddenItemCells) || plan.MapHash != entry.MapHash || plan.Validate() != nil {
					t.Fatal("plan lost real map identity/capacity")
				}
				if len(plan.Pending) > record.MaximumPending {
					record.MaximumPending = len(plan.Pending)
				}
				record.Plans++
				report.Plans++
			}
		}
		report.Maps = append(report.Maps, record)
	}
	if scoped != 53 {
		t.Fatalf("real workbook scope %d, expected 53", scoped)
	}
	if path := os.Getenv("QQT_WORKBOOK_REPORT_PATH"); path != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, append(data, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("Parsed %d real workbook maps plus eligible Boss-only maps; %d plans. Runtime activation remains disabled.", scoped, report.Plans)
}

func TestWorkbookPlannerRejectsUnrequestedFakeMaps(t *testing.T) {
	for _, entry := range []CompetitiveMap{{ID: 999, Family: "pig", NativeRule: 1}, {ID: 1030, Family: "match", NativeRule: 4}, {ID: 4003, Family: "match", NativeRule: 4}, {ID: 212, Family: "town", NativeRule: 2}} {
		if _, err := entry.PlanWorkbookItems(CompetitiveWallItemRollOptions{ItemSeed: 1, ParticipantCount: 2, LargestTeamSize: 1}); err == nil {
			t.Fatalf("fake/out-of-scope map %d accepted", entry.ID)
		}
	}
}
