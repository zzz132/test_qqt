package gm

import (
	"net/http"
	"strconv"
)

// This is a read-only review feed, not a penalty replay/admin mutation route.
// It shares configured HTTP-admin authentication with the evidence endpoint.
func (server *Server) handleMinimumVictoryPending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	if server.credentials == nil {
		writeError(w, http.StatusServiceUnavailable, "请先配置管理员认证")
		return
	}
	if server.store == nil {
		writeError(w, http.StatusServiceUnavailable, "待核证据暂不可用")
		return
	}
	var after int64
	if s := r.URL.Query().Get("after"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "提醒位置无效")
			return
		}
		after = n
	}
	limit := 50
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 100 {
			writeError(w, http.StatusBadRequest, "提醒数量无效")
			return
		}
		limit = n
	}
	proofs, err := server.store.PendingMinimumVictoryProofsAfter(r.Context(), after, limit)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "待核证据读取失败")
		return
	}
	stream, err := server.store.EnforcementEvidenceStreamID(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "待核来源读取失败")
		return
	}
	next := after
	for _, p := range proofs {
		next = p.Cursor
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, struct {
		Principal string `json:"principal"`
		Stream    string `json:"stream_id"`
		Action    string `json:"action"`
		After     int64  `json:"after"`
		Next      int64  `json:"next_cursor"`
		More      bool   `json:"has_more"`
		Proofs    any    `json:"proofs"`
	}{server.credentials.Username, stream, "pending_review_no_charge", after, next, len(proofs) == limit, proofs})
}
