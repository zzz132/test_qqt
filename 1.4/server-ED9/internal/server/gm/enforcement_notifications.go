package gm

import (
	"net/http"
	"strconv"
)

func (server *Server) handleEnforcementNotifications(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	// The usual middleware validates Basic auth. Unlike optional local debug
	// endpoints, enforcement details are never public when credentials are nil.
	if server.credentials == nil {
		writeError(writer, http.StatusServiceUnavailable, "请先配置管理员认证")
		return
	}
	if server.store == nil {
		writeError(writer, http.StatusServiceUnavailable, "处罚证据暂不可用")
		return
	}
	var after int64
	if text := request.URL.Query().Get("after"); text != "" {
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil || value < 0 {
			writeError(writer, http.StatusBadRequest, "提醒位置无效")
			return
		}
		after = value
	}
	limit := 50
	if text := request.URL.Query().Get("limit"); text != "" {
		value, err := strconv.Atoi(text)
		if err != nil || value < 1 || value > 100 {
			writeError(writer, http.StatusBadRequest, "提醒数量无效")
			return
		}
		limit = value
	}
	entries, err := server.store.EnforcementEvidenceAfter(request.Context(), after, limit)
	if err != nil {
		writeError(writer, http.StatusServiceUnavailable, "处罚证据读取失败，请稍后重试")
		return
	}
	stream, err := server.store.EnforcementEvidenceStreamID(request.Context())
	if err != nil {
		writeError(writer, http.StatusServiceUnavailable, "提醒来源读取失败，请稍后重试")
		return
	}
	next := after
	for _, entry := range entries {
		next = entry.Cursor
	}
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, struct {
		Principal string `json:"principal"`
		Stream    string `json:"stream_id"`
		After     int64  `json:"after"`
		Next      int64  `json:"next_cursor"`
		More      bool   `json:"has_more"`
		Events    any    `json:"events"`
	}{server.credentials.Username, stream, after, next, len(entries) == limit, entries})
}
