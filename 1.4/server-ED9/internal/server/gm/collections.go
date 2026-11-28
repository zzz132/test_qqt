package gm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// The runtime holds its admission gate, revokes and drains old sockets, then
// invokes the mutation while new bindings are still blocked.
func WithCollectionResetBoundary(boundary func(context.Context, uint32, func(context.Context) error) error) Option {
	return func(server *Server) error {
		if boundary == nil {
			return fmt.Errorf("GM collection reset boundary is nil")
		}
		server.collectionResetBoundary = boundary
		return nil
	}
}

func (server *Server) handleCollectionReset(writer http.ResponseWriter, request *http.Request, uin uint32) {
	if request.Method == http.MethodGet {
		records, err := server.store.ListCollectionResetHistory(request.Context(), uin)
		if err != nil {
			writeStoreError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"records": records})
		return
	}
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPost)
		return
	}
	if server.players == nil || server.accountOnline == nil || server.collectionResetBoundary == nil {
		writeError(writer, http.StatusServiceUnavailable, "强制清空连接管理未启用，暂不能清空")
		return
	}
	var input struct {
		ConfirmUIN uint32 `json:"confirm_uin"`
		CodexScope string `json:"codex_scope"`
	}
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	if input.ConfirmUIN != uin {
		writeError(writer, http.StatusBadRequest, "清空确认账号与目标账号不一致")
		return
	}
	if input.CodexScope == "" {
		input.CodexScope = "all"
	}
	audit := persistence.CollectionResetAudit{Actor: server.historyActor(), CodexScope: input.CodexScope}
	if err := audit.Validate(); err != nil {
		writeError(writer, http.StatusBadRequest, "图鉴清空范围必须是 S 级或全部")
		return
	}
	if _, err := server.store.Load(request.Context(), uin); err != nil {
		writeStoreError(writer, err)
		return
	}
	err := server.collectionResetBoundary(request.Context(), uin, func(ctx context.Context) error {
		return server.players.ResetPlayerCollections(ctx, uin, audit, server.accountOnline)
	})
	if err != nil {
		logCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		logErr := server.store.RecordCollectionResetFailure(logCtx, uin, audit, err)
		cancel()
		if logErr != nil {
			writeInternalError(writer, fmt.Errorf("清空失败 (%v)，失败日志保存失败: %w", err, logErr))
			return
		}
	}
	if errors.Is(err, application.ErrCollectionResetOnline) {
		writeError(writer, http.StatusConflict, "旧连接尚未退出，未执行清空，请重试")
		return
	}
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusOK, uin)
}
