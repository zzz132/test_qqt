package gm

import (
	"net/http"
	"strconv"
)

func (server *Server) historyActor() string {
	if server.credentials != nil {
		return server.credentials.Username
	}
	return "未启用认证"
}

func (server *Server) handleBroadcastHistory(writer http.ResponseWriter, request *http.Request) {
	server.handleHistory(writer, request, "broadcast")
}

func (server *Server) handleRewardHistory(writer http.ResponseWriter, request *http.Request) {
	server.handleHistory(writer, request, "rewards")
}

func (server *Server) handleHistory(writer http.ResponseWriter, request *http.Request, kind string) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	query := request.URL.Query()
	if rawID := query.Get("id"); rawID != "" {
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || id < 1 {
			writeError(writer, http.StatusBadRequest, "无效的记录 ID")
			return
		}
		record, err := server.store.GMHistory(request.Context(), kind, id)
		if err != nil {
			writeStoreError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, record)
		return
	}
	page, size := 1, 20
	for key, target := range map[string]*int{"page": &page, "page_size": &size} {
		if value := query.Get(key); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 || parsed > 1000000 || (key == "page_size" && parsed > 100) {
				writeError(writer, http.StatusBadRequest, "无效的分页参数")
				return
			}
			*target = parsed
		}
	}
	result, err := server.store.ListGMHistory(request.Context(), kind, page, size)
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, result)
}
