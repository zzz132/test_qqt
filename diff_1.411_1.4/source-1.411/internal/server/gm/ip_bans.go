package gm

import (
	"fmt"
	"net/http"
	"time"

	"qqtang/internal/server/persistence"
)

// WithBanEnforcement supplies the live game-server boundary. Persistence is
// committed first; the hook then clears grants and closes matching sessions.
func WithBanEnforcement(account func(uint32) int, ip func(persistence.IPBan) int) Option {
	return func(server *Server) error {
		if account == nil || ip == nil {
			return fmt.Errorf("GM ban enforcement hooks are required")
		}
		server.accountBanChanged, server.ipBanChanged = account, ip
		return nil
	}
}

func gmActor(request *http.Request) string {
	if username, _, ok := request.BasicAuth(); ok {
		return username
	}
	return "local-gm"
}

func (server *Server) handleIPBans(writer http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		entries, err := server.store.ActiveIPBans(request.Context(), time.Now())
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"entries": entries})
	case http.MethodPut:
		var body struct {
			IP        string `json:"ip"`
			Permanent bool   `json:"permanent"`
			Days      int    `json:"days"`
			Reason    string `json:"reason"`
		}
		if !decodeJSONBody(writer, request, &body) {
			return
		}
		ip, err := persistence.NormalizeBanIP(body.IP)
		if err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		if !body.Permanent && (body.Days < 1 || body.Days > penaltyMaximumBanDays) {
			writeError(writer, http.StatusBadRequest, "封 IP 时长必须是 1–3650 天，或勾选永久")
			return
		}
		if !validPenaltyReason(body.Reason) {
			writeError(writer, http.StatusBadRequest, "封禁原因最多 200 字")
			return
		}
		now := time.Now()
		ban := persistence.IPBan{IP: ip, Permanent: body.Permanent, Reason: body.Reason}
		if !ban.Permanent {
			ban.Until = now.AddDate(0, 0, body.Days).Unix()
		}
		// Keep commit order identical to runtime-cache order across parallel GM
		// requests; otherwise a late PUT hook could re-block an already lifted IP.
		server.ipBanMu.Lock()
		defer server.ipBanMu.Unlock()
		ban, err = server.store.SetIPBan(request.Context(), ban, gmActor(request), now)
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		kicked := 0
		if server.ipBanChanged != nil {
			kicked = server.ipBanChanged(ban)
		}
		writeJSON(writer, http.StatusOK, map[string]any{"ok": true, "entry": ban, "kicked": kicked})
	case http.MethodDelete:
		var body struct {
			IP string `json:"ip"`
		}
		if !decodeJSONBody(writer, request, &body) {
			return
		}
		if _, err := persistence.NormalizeBanIP(body.IP); err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		server.ipBanMu.Lock()
		defer server.ipBanMu.Unlock()
		ip, err := server.store.LiftIPBan(request.Context(), body.IP, gmActor(request), time.Now())
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		if server.ipBanChanged != nil {
			server.ipBanChanged(persistence.IPBan{IP: ip})
		}
		writeJSON(writer, http.StatusOK, map[string]any{"ok": true})
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut, http.MethodDelete)
	}
}
