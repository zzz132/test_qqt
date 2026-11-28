package gm

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/authoreditemassets"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestGMAuthoredItemsGrantAndPersist(t *testing.T) {
	root := t.TempDir()
	if _, err := authoreditemassets.Install(root); err != nil {
		t.Fatal(err)
	}
	var entries []itemcatalog.Entry
	var grants []string
	for _, item := range authoreditems.List() {
		entries = append(entries, itemcatalog.Entry{ID: item.ID, Index: item.ResourceID, RegistryCategory: item.Category, Name: item.Name, Description: item.Description})
		quantity := 1
		if item.Category == "platform" {
			quantity = 7
		}
		grants = append(grants, fmt.Sprintf(`{"item_id":%d,"quantity":%d}`, item.ID, quantity))
	}
	catalog, err := equipment.NewCatalog(entries)
	if err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(root, "players.sqlite")
	store, err := persistence.OpenPlayerStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	profile := game.DefaultPlayerProfile()
	if err = store.Save(ctx, 1000001, profile); err != nil {
		store.Close()
		t.Fatal(err)
	}
	server, err := New(store, entries, catalog, root, func(uint32) game.PlayerProfile { return game.DefaultPlayerProfile() })
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	picker := httptest.NewRecorder()
	server.Handler().ServeHTTP(picker, httptest.NewRequest(http.MethodGet, "/gm/api/items?ids=32007,32008,32009,32010,32011,32012,32013", nil))
	var listed struct {
		Items []itemView `json:"items"`
	}
	if err := json.Unmarshal(picker.Body.Bytes(), &listed); err != nil || picker.Code != http.StatusOK || len(listed.Items) != 7 {
		t.Fatalf("authored reward picker: %d %s", picker.Code, picker.Body.String())
	}
	for _, item := range listed.Items {
		if !item.HasImage || !item.HasAppearance || !item.Equipment {
			t.Fatalf("picker lacks equipment image or appearance: %+v", item)
		}
		for _, expected := range authoreditems.List() {
			if expected.ID == item.ID && (item.Name != expected.Name || item.Description != expected.Description || item.Index != expected.ResourceID || item.RegistryCategory != expected.Category) {
				t.Fatalf("picker metadata differs from registered item: %+v, want %+v", item, expected)
			}
		}
	}
	for _, item := range authoreditems.List() {
		icon := httptest.NewRecorder()
		server.Handler().ServeHTTP(icon, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/gm/api/items/%d/image", item.ID), nil))
		if icon.Code != http.StatusOK || icon.Header().Get("Content-Type") != "image/png" {
			store.Close()
			t.Fatalf("item %d icon: %d %s", item.ID, icon.Code, icon.Body.String())
		}
		browserImage, err := png.Decode(bytes.NewReader(icon.Body.Bytes()))
		if item.ID == 32008 && err == nil {
			// Compare the actual GM HTTP preview against straight BGRA bytes
			// in the approved beta bubble, independently of the DIMG decoder.
			raw, readErr := os.ReadFile(filepath.Join(root, "res", "uiRes", "icon", "bomb", "bomb1004.img"))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if binary.LittleEndian.Uint32(raw[52:56]) != 8 {
				t.Fatal("beta icon must be BGRA")
			}
			w, h := int(binary.LittleEndian.Uint32(raw[56:60])), int(binary.LittleEndian.Uint32(raw[60:64]))
			translucent := 0
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					p := 68 + (y*w+x)*4
					want := color.NRGBA{R: raw[p+2], G: raw[p+1], B: raw[p], A: raw[p+3]}
					if want.A == 0 {
						continue
					}
					if want.A < 255 {
						translucent++
					}
					got := color.NRGBAModel.Convert(browserImage.At(x, y)).(color.NRGBA)
					if got != want {
						t.Fatalf("beta bubble GM pixel %d,%d = %+v, want authored %+v", x, y, got, want)
					}
				}
			}
			if translucent == 0 {
				t.Fatal("beta bubble fixture lost its translucent pixels")
			}
			cached := httptest.NewRecorder()
			server.Handler().ServeHTTP(cached, httptest.NewRequest(http.MethodGet, "/gm/api/items/32008/image", nil))
			if cached.Code != http.StatusOK || !bytes.Equal(cached.Body.Bytes(), icon.Body.Bytes()) {
				t.Fatal("cached beta bubble preview changed")
			}
		}
		if err != nil {
			store.Close()
			t.Fatal(err)
		}
		animation := httptest.NewRecorder()
		server.Handler().ServeHTTP(animation, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/gm/api/items/%d/image?appearance=1&animate=1", item.ID), nil))
		wantFrames := item.Frames
		switch item.Category {
		case "cap", "thadorn", "hair", "eye", "mouth", "fpack", "npack", "cladorn":
			// Catalog frames count all directions. The browser animates one
			// direction, matching the native standing-layer resource contract.
			stand, err := os.ReadFile(filepath.Join(root, "object", item.Category, fmt.Sprintf("%s%d_stand.img", item.Category, item.ResourceID)))
			if err != nil || len(stand) < 24 {
				t.Fatalf("item %d standing header: %v", item.ID, err)
			}
			total, directions := binary.LittleEndian.Uint32(stand[16:20]), binary.LittleEndian.Uint32(stand[20:24])
			if total != item.Frames || directions == 0 || total%directions != 0 {
				t.Fatalf("item %d catalog/resource frames=%d/%d directions=%d", item.ID, item.Frames, total, directions)
			}
			wantFrames = total / directions
		}
		if wantFrames == 1 {
			if _, err := png.Decode(bytes.NewReader(animation.Body.Bytes())); animation.Code != http.StatusOK || animation.Header().Get("Content-Type") != "image/png" || err != nil {
				t.Fatalf("item %d single-frame preview: status=%d err=%v", item.ID, animation.Code, err)
			}
			continue
		}
		decoded, err := gif.DecodeAll(bytes.NewReader(animation.Body.Bytes()))
		if animation.Code != http.StatusOK || err != nil || uint32(len(decoded.Image)) != wantFrames {
			store.Close()
			t.Fatalf("item %d animation: status=%d err=%v", item.ID, animation.Code, err)
		}
		if (item.ID == 32010 || item.ID == 32013) && (decoded.Config.Width != 46 || decoded.Config.Height != 57) {
			t.Fatalf("bubble %d GM preview = %dx%d, want the approved 46x57 canvas", item.ID, decoded.Config.Width, decoded.Config.Height)
		}
	}
	// The catalog now exceeds both a single GM request (100 kinds) and one
	// account's inventory capacity (500 kinds). Exercise every item through the
	// real API in bounded batches, with a separate recipient for each batch.
	for start := 0; start < len(grants); start += persistence.MaxRewardItems {
		uin := uint32(1000001 + start/persistence.MaxRewardItems)
		if start != 0 {
			if err := store.Save(ctx, uin, profile); err != nil {
				t.Fatal(err)
			}
		}
		end := min(start+persistence.MaxRewardItems, len(grants))
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/gm/api/rewards", strings.NewReader(fmt.Sprintf(`{"uins":[%d],"items":[%s]}`, uin, strings.Join(grants[start:end], ","))))
		server.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			store.Close()
			t.Fatalf("GM grant batch %d: %d %s", start/persistence.MaxRewardItems, response.Code, response.Body.String())
		}
	}
	changes := []equipment.Change{
		{RoleID: 1, Slot: equipment.SlotBackground, ItemID: 32007, Equipped: true},
		{RoleID: 1, Slot: equipment.SlotBubble, ItemID: 32008, Equipped: true},
		{RoleID: 1, Slot: equipment.SlotNamecard, ItemID: 32009, Equipped: true},
		{RoleID: 2, Slot: equipment.SlotBackground, ItemID: 32011, Equipped: true},
		{RoleID: 2, Slot: equipment.SlotBubble, ItemID: 32010, Equipped: true},
		{RoleID: 2, Slot: equipment.SlotNamecard, ItemID: 32012, Equipped: true},
		{RoleID: 3, Slot: equipment.SlotBubble, ItemID: 32013, Equipped: true},
	}
	if err := store.ApplyEquipmentChanges(ctx, 1000001, changes); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	store, err = persistence.OpenPlayerStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	assignments, err := store.LoadEquipment(ctx, 1000001)
	if err != nil || len(assignments) != len(changes) {
		t.Fatalf("authored equipment persistence: %+v %v", assignments, err)
	}
	var roomInventory []game.ItemInfo
	expectedRoles := make(map[uint16]byte)
	for _, change := range changes {
		roomInventory = append(roomInventory, game.NewPermanentItemInfo(change.ItemID, 1))
		expectedRoles[change.ItemID] = change.RoleID
	}
	projected := catalog.ProjectInventoryForRoom(roomInventory, assignments)
	for _, item := range projected {
		if item.ItemStatus != 1 || item.ItemRoleID != expectedRoles[item.ItemID] {
			t.Fatalf("room equipment projection: %+v", item)
		}
	}
	lobbyItems := catalog.ItemIDsForRole(assignments, 2)
	if len(lobbyItems) != 3 {
		t.Fatalf("satan set lobby equipment: %v", lobbyItems)
	}
	for _, id := range lobbyItems {
		if expectedRoles[uint16(id)] != 2 {
			t.Fatalf("satan set lobby projection contains another role: %v", lobbyItems)
		}
	}
	for index, item := range authoreditems.List() {
		uin := uint32(1000001 + index/persistence.MaxRewardItems)
		owned, found, err := store.InventoryItem(ctx, uin, uint16(item.ID))
		quantity := uint32(1)
		if item.Category == "platform" {
			quantity = 7
		}
		if err != nil || !found || uint32(owned.NumOfItem) != quantity || owned.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("item %d did not persist: %+v %v %v", item.ID, owned, found, err)
		}
		_, equippable := catalog.Lookup(uint16(item.ID))
		if equippable != (item.Category != "platform") {
			t.Fatalf("item %d equipment classification", item.ID)
		}
	}
}
