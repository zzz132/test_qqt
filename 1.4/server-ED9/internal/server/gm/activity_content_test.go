package gm

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"qqtang/internal/game/activitycontent"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"testing"
)

func contentFixture(t *testing.T) []byte {
	t.Helper()
	image := new(bytes.Buffer)
	image.WriteString("QQF\x1aDIMG")
	for _, n := range []uint32{65537, 24, 1, 1, 0, 0, 1, 1, 0, 0, 0, 8, 1, 1, 8} {
		binary.Write(image, binary.LittleEndian, n)
	}
	image.Write([]byte{50, 100, 150, 255})
	c := activitycontent.Catalog{Schema: 1, Items: []activitycontent.Item{{ID: 33000, Category: "platform", Name: "活动材料", Description: "测试材料"}, {ID: 33001, Category: "bg", Name: "活动背景", Description: "测试背景"}}}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	data, _ := json.Marshal(c)
	w, _ := z.Create("catalog.json")
	w.Write(data)
	for _, x := range c.Items {
		for _, p := range activitycontent.ResourcePaths(x) {
			w, _ := z.Create(p)
			w.Write(image.Bytes())
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func TestActivityContentHTTPDraftPublishDownloadAndPreview(t *testing.T) {
	credentials, err := NewCredentials("gm", "content-test")
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := equipment.NewCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{credentials: credentials, equipmentCatalog: catalog}
	if err = WithActivityContentRoot(t.TempDir())(server); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	call := func(method, path string, body []byte, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		if auth {
			r.SetBasicAuth("gm", "content-test")
		}
		if path == "/gm/api/activity-content" && method == "POST" {
			r.Header.Set("Content-Type", "application/zip")
		} else {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	pack := contentFixture(t)
	if got := call("POST", "/gm/api/activity-content", pack, false); got.Code != 401 {
		t.Fatalf("unauth upload %d", got.Code)
	}
	if got := call("GET", "/content/activities/current.json", nil, false); got.Code != 204 {
		t.Fatalf("empty public %d", got.Code)
	}
	got := call("POST", "/gm/api/activity-content", pack, true)
	if got.Code != 201 {
		t.Fatalf("upload %d %s", got.Code, got.Body)
	}
	var release activitycontent.Release
	if err = json.Unmarshal(got.Body.Bytes(), &release); err != nil {
		t.Fatal(err)
	}
	path := "/content/activities/" + release.Manifest.Version + "/object/item/item33000_stand.img"
	if got = call("GET", path, nil, false); got.Code != 404 {
		t.Fatalf("draft leaked %d", got.Code)
	}
	if _, ok := server.knownItem(33000); ok {
		t.Fatal("draft registered")
	}
	request, _ := json.Marshal(map[string]string{"version": release.Manifest.Version})
	if got = call("POST", "/gm/api/activity-content/publish", request, false); got.Code != 401 {
		t.Fatal("unauth publish")
	}
	if got = call("POST", "/gm/api/activity-content/publish", request, true); got.Code != 200 {
		t.Fatalf("publish %d %s", got.Code, got.Body)
	}
	if got = call("GET", path, nil, false); got.Code != 200 || !bytes.HasPrefix(got.Body.Bytes(), []byte("QQF\x1aDIMG")) {
		t.Fatalf("scene alias %d", got.Code)
	}
	for _, p := range []string{"/content/activities/current.json", path} {
		if got = call("POST", p, nil, false); got.Code != 405 {
			t.Fatalf("public write %d", got.Code)
		}
	}
	if got = call("GET", "/gm/api/items/33001/image", nil, false); got.Code != 401 {
		t.Fatal("preview auth bypass")
	}
	for _, suffix := range []string{"", "?appearance=1", "?appearance=1&animate=1"} {
		got = call("GET", "/gm/api/items/33001/image"+suffix, nil, true)
		if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("preview %d %s", got.Code, got.Body)
		}
		if _, err = png.Decode(bytes.NewReader(got.Body.Bytes())); err != nil {
			t.Fatal(err)
		}
	}
	item, ok := server.knownItem(33001)
	if !ok {
		t.Fatal("published item missing")
	}
	if v := server.itemView(item, 7); !v.HasImage || !v.HasAppearance || v.ImageSource != "published-activity" {
		t.Fatalf("bad view %+v", v)
	}
	if got = call("GET", "/gm/api/activity-content", nil, true); got.Code != 200 || !bytes.Contains(got.Body.Bytes(), []byte(release.Manifest.Version)) {
		t.Fatal("history missing")
	}
}

func TestContentPublishRequiresOfflineAndDraftEditor(t *testing.T) {
	s := &Server{}
	if e := WithActivityContentRoot(t.TempDir())(s); e != nil {
		t.Fatal(e)
	}
	r, e := s.activityContent.Upload(contentFixture(t), "test", nil)
	if e != nil {
		t.Fatal(e)
	}
	call := func(fn http.HandlerFunc, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		w := httptest.NewRecorder()
		fn(w, req)
		return w
	}
	c := r.Catalog
	c.Items[0].Name = "编辑后的材料"
	w := call(s.handleContentEdit, map[string]any{"version": r.Manifest.Version, "catalog": c})
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	old, _ := s.activityContent.Release(r.Manifest.Version)
	if old.Catalog.Items[0].Name == c.Items[0].Name {
		t.Fatal("draft history overwritten")
	}
	s.onlineUsers = func() []OnlineUser { return []OnlineUser{{}} }
	w = call(s.handleActivityContentPublish, map[string]string{"version": r.Manifest.Version})
	if w.Code != 409 || s.activityContent.Current() != nil {
		t.Fatal("published with online players", w.Code)
	}
	s.onlineUsers = func() []OnlineUser { return nil }
	w = call(s.handleActivityContentPublish, map[string]string{"version": r.Manifest.Version})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	req := httptest.NewRequest("GET", "/?version="+r.Manifest.Version+"&item=33001&mode=appearance", nil)
	preview := httptest.NewRecorder()
	s.handleContentPreview(preview, req)
	if preview.Code != 200 || preview.Header().Get("Content-Type") != "image/png" {
		t.Fatal(preview.Code, preview.Body.String())
	}
}

func TestContentExternalCatalogAndAllPreviewRoutes(t *testing.T) {
	path := os.Getenv("QQT_CONTENT_TEST_PACK")
	if path == "" {
		t.Skip("requires cross-language PNG fixture")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	ec, _ := equipment.NewCatalog(nil)
	s := &Server{itemByID: map[uint32]itemcatalog.Entry{}, equipmentCatalog: ec, clientRoot: t.TempDir()}
	if e = WithActivityContentRoot(t.TempDir())(s); e != nil {
		t.Fatal(e)
	}
	r, e := s.activityContent.Upload(raw, "fixture", nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.activityContent.Publish(r.Manifest.Version); e != nil {
		t.Fatal(e)
	}
	handler := s.Handler()
	for _, x := range r.Catalog.Items {
		if _, ok := s.knownItem(x.ID); !ok {
			t.Fatal("not in reward selector", x.ID)
		}
		urls := []string{fmt.Sprintf("/gm/api/items/%d/image", x.ID), fmt.Sprintf("/gm/api/activity-content/preview?version=%s&item=%d&mode=appearance", r.Manifest.Version, x.ID)}
		if x.Pet != nil {
			for _, model := range x.Models() {
				urls = append(urls, fmt.Sprintf("/gm/api/pet-models/%d/image", model))
			}
		}
		for _, url := range urls {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", url, w.Code, w.Body.String())
			}
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/gm/api/pets", nil))
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"pet_type_id":33024`)) {
		t.Fatal(w.Code, w.Body.String())
	}
}
