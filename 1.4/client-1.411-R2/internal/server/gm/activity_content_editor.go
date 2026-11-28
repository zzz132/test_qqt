package gm

import (
	"fmt"
	"net/http"
	"qqtang/internal/game/activitycontent"
	"qqtang/internal/game/itemcatalog"
	"strconv"
)

func (s *Server) handleContentEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	if s.activityContent == nil {
		writeError(w, 503, "资源存储未配置")
		return
	}
	var input struct {
		Version string                  `json:"version"`
		Catalog activitycontent.Catalog `json:"catalog"`
	}
	if !decodeJSONBody(w, r, &input) {
		return
	}
	release, e := s.activityContent.EditDraft(input.Version, input.Catalog, s.historyActor(), func(id uint16) bool { _, ok := s.itemByID[uint32(id)]; return ok })
	if e != nil {
		writeError(w, 400, e.Error())
		return
	}
	writeJSON(w, 201, release)
}
func (s *Server) handleContentPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	if s.activityContent == nil {
		writeError(w, 503, "资源存储未配置")
		return
	}
	v := r.URL.Query()
	release, e := s.activityContent.Release(v.Get("version"))
	if e != nil {
		writeError(w, 404, "版本不存在")
		return
	}
	id, _ := strconv.ParseUint(v.Get("item"), 10, 32)
	var x activitycontent.Item
	for _, i := range release.Catalog.Items {
		if i.ID == uint32(id) {
			x = i
			break
		}
	}
	if x.ID == 0 {
		writeError(w, 404, "物品不存在")
		return
	}
	paths := activitycontent.ResourcePaths(x)
	p := paths[1]
	if v.Get("mode") == "appearance" {
		p = paths[0]
	}
	if x.Pet != nil && v.Get("mode") == "pet" {
		stage, _ := strconv.Atoi(v.Get("stage"))
		if stage < 0 || stage > 2 {
			writeError(w, 400, "成长阶段无效")
			return
		}
		action := v.Get("action")
		if action != "stand" && action != "walk" {
			writeError(w, 400, "动作无效")
			return
		}
		p = fmt.Sprintf("object/pet/pet%d_%s.img", x.Models()[stage], action)
	}
	b, e := s.activityContent.ReadFile(release.Manifest.Version, p)
	if e != nil {
		writeError(w, 404, "资源不存在")
		return
	}
	valid := false
	for _, f := range release.Manifest.Files {
		if f.Path == p && int64(len(b)) == f.Size && activitycontent.Hash(b) == f.SHA256 {
			valid = true
			break
		}
	}
	if !valid {
		writeError(w, 409, "资源校验失败，请重新上传")
		return
	}
	preview, e := itemcatalog.DIMGToPreview(b)
	if e != nil {
		writeError(w, 400, e.Error())
		return
	}
	w.Header().Set("Content-Type", preview.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(preview.Data)
}
