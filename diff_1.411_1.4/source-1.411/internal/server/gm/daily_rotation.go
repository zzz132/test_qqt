package gm

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

func (server *Server) handleDailyRotation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if server.store == nil {
		writeError(w, http.StatusServiceUnavailable, "每日模式数据库未连接")
		return
	}
	if r.Method == http.MethodPut {
		var input struct {
			Day         string  `json:"day"`
			Competitive *uint32 `json:"competitive_mode"`
			Adventure   *uint32 `json:"adventure_route"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, "无效的明日模式设置")
			return
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			writeError(w, http.StatusBadRequest, "请只提交一份明日模式设置")
			return
		}
		if err := server.store.SetTomorrowDailyRotation(r.Context(), time.Now(), input.Day, input.Competitive, input.Adventure); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	state, err := server.store.DailyRotationAt(r.Context(), time.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取每日模式失败")
		return
	}
	writeJSON(w, http.StatusOK, state)
}
