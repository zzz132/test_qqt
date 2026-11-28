package gm

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"qqtang/internal/game/securityaudit"
)

func WithSecurityObservations(provider func(context.Context, securityaudit.Filter) (securityaudit.Report, error)) Option {
	return func(server *Server) error { server.securityObservations = provider; return nil }
}

func (server *Server) handleSecurityObservations(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	filter := securityaudit.Filter{Kind: request.URL.Query().Get("kind"), Page: 1}
	if filter.Kind != "" && !securityaudit.ValidKind(filter.Kind) {
		writeError(writer, http.StatusBadRequest, "未知防护分类")
		return
	}
	if text := request.URL.Query().Get("uin"); text != "" {
		uin, err := strconv.ParseUint(text, 10, 32)
		if err != nil || uin == 0 {
			writeError(writer, http.StatusBadRequest, "请输入有效QQ号")
			return
		}
		filter.UIN = uint32(uin)
	}
	if text := request.URL.Query().Get("page"); text != "" {
		page, err := strconv.Atoi(text)
		if err != nil || page < 1 || page > 2501 {
			writeError(writer, http.StatusBadRequest, "页码无效")
			return
		}
		filter.Page = page
	}
	result := securityaudit.EmptyReport()
	if server.securityObservations != nil {
		ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
		defer cancel()
		var err error
		result, err = server.securityObservations(ctx, filter)
		if err != nil {
			writeError(writer, http.StatusServiceUnavailable, "防护记录暂时读取失败，请重试")
			return
		}
	}
	if server.store != nil {
		uins := make([]uint32, 0, len(result.Events)+len(result.Summary))
		for _, entry := range result.Events {
			uins = append(uins, entry.UIN)
		}
		for _, entry := range result.Summary {
			uins = append(uins, entry.UIN)
		}
		labels, err := server.store.LoadPlayerLabels(request.Context(), uins)
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		for i := range result.Events {
			result.Events[i].Nickname = labels[result.Events[i].UIN].Nickname
		}
		for i := range result.Summary {
			result.Summary[i].Nickname = labels[result.Summary[i].UIN].Nickname
		}
	}
	writeJSON(writer, http.StatusOK, result)
}
