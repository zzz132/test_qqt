package gm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"qqtang/internal/game/chatfilter"
	"qqtang/internal/server/persistence"
)

// Share the live filter rather than replacing its pointer: existing sessions
// and persistence name checks must see the exact dictionary the GM saved.
func WithChatFilter(filter *chatfilter.Filter) Option {
	return func(server *Server) error {
		server.chatFilter = filter
		if server.store != nil && filter != nil {
			return server.store.InitializeChatFilter(context.Background(), filter, "", false)
		}
		return nil
	}
}

func (server *Server) handleChatFilter(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodPost && request.Method != http.MethodDelete {
		writer.Header().Set("Allow", "GET, POST, DELETE")
		writeError(writer, http.StatusMethodNotAllowed, "词库已改为数据库逐条管理，请刷新 GM 页面后新增或删除；不再接受整份覆盖")
		return
	}
	if server.chatFilter == nil || server.store == nil {
		writeError(writer, http.StatusServiceUnavailable, "敏感词管理未连接到数据库词库")
		return
	}
	if request.Method != http.MethodGet {
		// Accept only term mutations: fixed categories cannot be overwritten.
		var dictionary *struct {
			Terms    []string `json:"terms"`
			Revision *uint64  `json:"revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 2<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&dictionary); err != nil {
			writeError(writer, http.StatusBadRequest, "敏感词格式错误: "+err.Error())
			return
		}
		if dictionary == nil {
			writeError(writer, http.StatusBadRequest, "敏感词不能为空对象值 null")
			return
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			writeError(writer, http.StatusBadRequest, "仅允许一个敏感词对象")
			return
		}
		actor := server.historyActor()
		if username, _, ok := request.BasicAuth(); ok {
			actor = username
		}
		result, err := server.store.ChangeChatFilter(request.Context(), request.Method == http.MethodDelete, dictionary.Terms, dictionary.Revision, actor)
		if err != nil {
			server.writeChatFilterError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, result)
		return
	}
	snapshot, err := server.store.ChatFilterSnapshot(request.Context())
	if err != nil {
		server.writeChatFilterError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, snapshot)
}

func (server *Server) writeChatFilterError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, chatfilter.ErrInvalidDictionary):
		writeError(writer, http.StatusBadRequest, err.Error())
	case errors.Is(err, persistence.ErrChatFilterRevision):
		writeError(writer, http.StatusConflict, err.Error())
	case errors.Is(err, persistence.ErrChatFilterUninitialized):
		writeError(writer, http.StatusServiceUnavailable, err.Error())
	default:
		writeInternalError(writer, err)
	}
}
