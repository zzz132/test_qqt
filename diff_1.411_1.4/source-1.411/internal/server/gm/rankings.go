package gm

import (
	"net/http"
	"strconv"
	"time"

	"qqtang/internal/server/persistence"
)

func (server *Server) handleRankings(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	limit := 100
	if value := request.URL.Query().Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 500 {
			writeError(writer, http.StatusBadRequest, "limit 必须是 1–500")
			return
		}
		limit = parsed
	}
	rankings, err := server.store.PlayerRankings(request.Context(), time.Now(), limit)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	hidden, err := server.store.PermanentBannedUINs(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	visible := func(entries []persistence.PlayerRankingEntry) []persistence.PlayerRankingEntry {
		result := make([]persistence.PlayerRankingEntry, 0, len(entries))
		for _, entry := range entries {
			if _, banned := hidden[entry.UIN]; !banned {
				result = append(result, entry)
			}
		}
		return result
	}
	rankings.Adventure = visible(rankings.Adventure)
	rankings.YesterdayPoints = visible(rankings.YesterdayPoints)
	rankings.YesterdayCourage = visible(rankings.YesterdayCourage)
	for i := range rankings.Hourly {
		rankings.Hourly[i].Points = visible(rankings.Hourly[i].Points)
		rankings.Hourly[i].Courage = visible(rankings.Hourly[i].Courage)
	}
	writeJSON(writer, http.StatusOK, rankings)
}
