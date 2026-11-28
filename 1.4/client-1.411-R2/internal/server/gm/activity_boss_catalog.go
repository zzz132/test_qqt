package gm

import (
	"net/http"
	"qqtang/internal/game/mapdata"
)

func (s *Server) handleActivityBossCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	type entry struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		HP   uint16 `json:"hp"`
	}
	out := []entry{}
	for _, b := range mapdata.CompetitiveBossCatalog() {
		out = append(out, entry{b.ID, b.Name, b.Entity.HP})
	}
	writeJSON(w, http.StatusOK, out)
}
