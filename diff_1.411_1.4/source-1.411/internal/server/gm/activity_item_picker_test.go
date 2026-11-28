package gm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/authoreditemassets"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
	"strings"
	"testing"
)

func TestActivityItemPickerCatalogImagesAndPagination(t *testing.T) {
	root := t.TempDir()
	if _, err := authoreditemassets.Install(root); err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	entries := []itemcatalog.Entry{}
	for id := uint32(1); id <= 130; id++ {
		entries = append(entries, itemcatalog.Entry{ID: id, Name: fmt.Sprintf("道具%d", id), Kind: "account-item"})
	}
	for _, i := range authoreditems.List() {
		entries = append(entries, itemcatalog.Entry{ID: i.ID, Index: i.ResourceID, RegistryCategory: i.Category, Name: i.Name, Kind: "material"})
	}
	// A large ID with the same low 16 bits must not masquerade as a material.
	entries = append(entries, itemcatalog.Entry{ID: 32005 + 65536, Name: "高位编号", Kind: "account-item"})
	catalog, _ := equipment.NewCatalog(nil)
	server, err := New(store, entries, catalog, root, func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	read := func(query string) struct {
		Items []itemView `json:"items"`
		Total int        `json:"total"`
	} {
		w := request("/gm/api/items?" + query)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var data struct {
			Items []itemView `json:"items"`
			Total int        `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	seen := map[uint32]bool{}
	for offset := 0; offset < len(entries); offset += 24 {
		data := read(fmt.Sprintf("limit=24&offset=%d", offset))
		if data.Total != len(entries) {
			t.Fatal(data.Total)
		}
		for _, i := range data.Items {
			if seen[i.ID] {
				t.Fatal("duplicate", i.ID)
			}
			seen[i.ID] = true
		}
	}
	if len(seen) != len(entries) {
		t.Fatal("catalog truncated", len(seen))
	}
	exact := read("ids=1,11,1,32005,999999&limit=100")
	if len(exact.Items) != 3 || exact.Items[0].ID != 1 || exact.Items[1].ID != 11 || exact.Items[2].ID != 32005 {
		t.Fatal(exact)
	}
	if !exact.Items[2].HasImage || !exact.Items[2].ActivityMaterial {
		t.Fatal(exact.Items[2])
	}
	materials := read("activity_materials=1")
	if len(materials.Items) != 3 || materials.Items[2].ID != uint32(activities.StarfleeceStarID) || !materials.Items[2].HasImage {
		t.Fatal(materials)
	}
	for _, i := range materials.Items {
		if !i.ActivityMaterial || i.ID > 65535 {
			t.Fatal(i)
		}
	}
	if got := read("q=" + url.QueryEscape("万圣节糖果")); got.Total != 1 || got.Items[0].ID != 32005 {
		t.Fatal(got)
	}
	image := request("/gm/api/items/32005/image")
	if image.Code != 200 {
		t.Fatal(image.Code)
	}
	if _, err := png.Decode(bytes.NewReader(image.Body.Bytes())); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"ids=0", "ids=a", "ids=1,", "ids=4294967296", "ids=" + strings.Repeat("1,", 100) + "1", "activity_materials=2"} {
		if w := request("/gm/api/items?" + query); w.Code != 400 {
			t.Fatal(query, w.Code)
		}
	}
	for _, page := range []string{"activities", "lucky-star"} {
		w := request("/gm/" + page + ".html")
		for _, part := range []string{"activity-editor.js", "activity-navigation.js", "activityNavigation", "activityCreate", "activityDetail", "configFields"} {
			if !strings.Contains(w.Body.String(), part) {
				t.Fatal(page, part)
			}
		}
	}
}
