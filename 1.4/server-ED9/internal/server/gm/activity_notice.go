package gm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/activitypresentation"
)

func (s *Server) noticeItemName(id uint16) string {
	if item, ok := s.knownItem(uint32(id)); ok {
		return item.Name
	}
	return fmt.Sprintf("物品%d", id)
}
func (s *Server) validateActivityNotice(c activities.Config) error {
	if err := c.ValidateNotices(); err != nil {
		return err
	}
	if c.Notice != nil {
		_, err := activitypresentation.Render(c, c.Notice, s.noticeItemName)
		return err
	}
	return nil
}
func noticeDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, 400, "公告请求无效："+err.Error())
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(w, 400, "请只提交一份公告请求")
		return false
	}
	return true
}
func (s *Server) handleActivityNoticePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	var req struct {
		Config   activities.Config          `json:"config"`
		Document *activities.NoticeDocument `json:"document"`
	}
	if !noticeDecode(w, r, &req) {
		return
	}
	if !activities.ValidID(req.Config.ID) {
		writeError(w, 400, "请选择活动")
		return
	}
	cfg := req.Config
	cfg.Notice = req.Document
	cfg.NoticeDraft = nil
	d, err := activitypresentation.Render(cfg, req.Document, s.noticeItemName)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, d)
}
func (s *Server) handleActivityNotice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	if s.store == nil {
		writeError(w, 503, "活动数据库未连接")
		return
	}
	var req struct {
		ID       string                     `json:"id"`
		Revision uint64                     `json:"revision"`
		Action   string                     `json:"action"`
		Document *activities.NoticeDocument `json:"document"`
	}
	if !noticeDecode(w, r, &req) {
		return
	}
	if !activities.ValidID(req.ID) {
		writeError(w, 400, "请选择活动")
		return
	}
	cfg, err := s.store.GetActivityConfig(r.Context(), req.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if cfg.Revision != req.Revision {
		writeError(w, 409, "活动配置已更新，请刷新后重新预览")
		return
	}
	switch req.Action {
	case "draft":
		if req.Document == nil {
			writeError(w, 400, "草稿不能为空")
			return
		}
		cfg.NoticeDraft = req.Document
	case "publish":
		if req.Document == nil {
			writeError(w, 400, "发布内容不能为空")
			return
		}
		if _, err = activitypresentation.Render(cfg, req.Document, s.noticeItemName); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		cfg.Notice = req.Document
		cfg.NoticeDraft = req.Document
	case "default":
		cfg.Notice = nil
		cfg.NoticeDraft = nil
	default:
		writeError(w, 400, "未知公告操作")
		return
	}
	if err = s.validateActivityNotice(cfg); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	actor := s.historyActor()
	if user, _, ok := r.BasicAuth(); ok && user != "" {
		actor = user
	}
	saved, err := s.store.SaveActivityConfig(r.Context(), cfg, actor)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, saved)
}
