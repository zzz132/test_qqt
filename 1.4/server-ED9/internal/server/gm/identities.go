package gm

import (
	"context"
	"errors"
	"net/http"

	"qqtang/internal/server/persistence"
)

func (server *Server) handleIdentityBatch(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodPost)
		return
	}
	var input struct {
		UINs     []uint32 `json:"uins"`
		Identity *uint32  `json:"identity"`
	}
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	if input.Identity == nil {
		writeError(writer, http.StatusBadRequest, "请选择目标身份")
		return
	}
	batch := persistence.IdentityBatch{UINs: input.UINs, Identity: *input.Identity}
	if err := server.players.SetIdentities(request.Context(), batch); err != nil {
		switch {
		case errors.Is(err, persistence.ErrInvalidIdentityBatch):
			writeError(writer, http.StatusBadRequest, err.Error())
		default:
			writeStoreError(writer, err)
		}
		return
	}
	server.reloadManagedIdentities(request.Context(), batch.UINs...)
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true, "account_count": len(batch.UINs), "identity": batch.Identity})
}

// A captain transfer also changes the previous holder, not just the selected
// account. Refresh all managed staff so no online privilege survives demotion.
func (server *Server) reloadManagedIdentities(ctx context.Context, targets ...uint32) {
	if server.profileReload == nil {
		return
	}
	uins, err := server.store.StaffPolicyAccounts(ctx)
	if err != nil {
		uins = nil
	}
	seen := make(map[uint32]bool)
	for _, uin := range append(uins, targets...) {
		if !seen[uin] {
			seen[uin] = true
			server.profileReload(uin)
		}
	}
}
