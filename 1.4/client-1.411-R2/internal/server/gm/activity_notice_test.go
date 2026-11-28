package gm

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/activitypresentation"
	"qqtang/internal/server/persistence"
	"testing"
)

func TestActivityNoticeDraftPublishHistoryAndRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s := &Server{store: store}
	c, err := store.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	originalPrice := c.Lottery.Price
	d := &activities.NoticeDocument{Title: "圣诞欢乐星", Blocks: []activities.NoticeBlock{{Kind: "body", Text: "单抽【单抽价格】糖币。"}, {Kind: "rules", Module: "pity"}}}
	request := func(action string, revision uint64, doc *activities.NoticeDocument) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]any{"id": c.ID, "revision": revision, "action": action, "document": doc})
		r := httptest.NewRequest("POST", "/gm/api/activities/notice", bytes.NewReader(b))
		r.SetBasicAuth("notice-tester", "unused")
		w := httptest.NewRecorder()
		s.handleActivityNotice(w, r)
		return w
	}
	w := request("draft", c.Revision, d)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var draft activities.Config
	json.Unmarshal(w.Body.Bytes(), &draft)
	if draft.Notice != nil || draft.NoticeDraft == nil || draft.Lottery.Price != originalPrice {
		t.Fatal("draft changed published rules")
	}
	w = request("publish", c.Revision, d)
	if w.Code != 409 {
		t.Fatal("stale publish accepted", w.Code)
	}
	w = request("publish", draft.Revision, d)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var published activities.Config
	json.Unmarshal(w.Body.Bytes(), &published)
	if published.Notice.Title != d.Title || published.Lottery.Price != originalPrice {
		t.Fatal(published)
	}
	d.Title = "下一版草稿"
	w = request("draft", published.Revision, d)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var later activities.Config
	json.Unmarshal(w.Body.Bytes(), &later)
	if later.Notice.Title != "圣诞欢乐星" {
		t.Fatal("editing draft replaced live notice")
	}
	history, err := store.ListActivityConfigHistory(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) < 4 || history[1].Config.Notice.Title != "圣诞欢乐星" || history[2].Config.Notice != nil {
		t.Fatal("history was overwritten")
	}
	// Reopening the database must retain both independent snapshots.
	other, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	reopened, err := other.GetActivityConfig(t.Context(), c.ID)
	if err != nil || reopened.Notice.Title != "圣诞欢乐星" || reopened.NoticeDraft.Title != "下一版草稿" {
		t.Fatal("notice not durable", err)
	}
	w = request("default", later.Revision, nil)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var reset activities.Config
	json.Unmarshal(w.Body.Bytes(), &reset)
	if reset.Notice != nil || reset.NoticeDraft != nil {
		t.Fatal("reset failed")
	}
}
func TestActivityNoticePreviewUsesSharedRenderer(t *testing.T) {
	c := activities.DefaultConfigs()[1]
	d := &activities.NoticeDocument{Title: "活动公告", Blocks: []activities.NoticeBlock{{Kind: "body", Text: "每抽【单抽价格】糖币"}, {Kind: "rules", Module: "time"}}}
	s := &Server{}
	want, err := activitypresentation.Render(c, d, s.noticeItemName)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"config": c, "document": d})
	w := httptest.NewRecorder()
	s.handleActivityNoticePreview(w, httptest.NewRequest("POST", "/gm/api/activities/notice-preview", bytes.NewReader(b)))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var got activitypresentation.Document
	json.Unmarshal(w.Body.Bytes(), &got)
	a, _ := json.Marshal(want)
	z, _ := json.Marshal(got)
	if !bytes.Equal(a, z) {
		t.Fatal("GM preview diverges from native source")
	}
}
