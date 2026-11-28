package gm

import (
	"net/http"
	"time"

	"qqtang/internal/protocol/game"
)

// handleNewbieRoles is a read-only audit view for the weekly appointments and
// the current leaderboard. It never accepts a role, point or salary value.
func (server *Server) handleNewbieRoles(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	if server.store == nil {
		writeError(writer, http.StatusServiceUnavailable, "萌新职务服务未启用")
		return
	}
	week := request.URL.Query().Get("week")
	if week == "" {
		week = game.NewbieWeekKey(time.Now())
	}
	if _, err := game.ParseNewbieWeekKey(week); err != nil {
		writeError(writer, http.StatusBadRequest, "周起始日期必须是北京时间周一（YYYY-MM-DD）")
		return
	}
	roles, err := server.store.NewbieRoles(request.Context())
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	leaderboard, err := server.store.NewbieLeaderboard(request.Context(), week, 50)
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"week":        week,
		"roles":       roles,
		"leaderboard": leaderboard,
		"time_zone":   "Asia/Shanghai",
	})
}
