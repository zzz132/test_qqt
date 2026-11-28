package gm

import (
	"errors"
	"fmt"
	"net/http"

	"qqtang/internal/server/persistence"
)

// UpdateRegistrationReward changes only this template under the settings lock;
// a concurrently saved XP/registration setting is not overwritten by a stale
// HTTP-handler snapshot. The persisted value is published only after a save.
func (store *SettingsStore) UpdateRegistrationReward(reward persistence.RegistrationRewardTemplate) error {
	if store == nil {
		return fmt.Errorf("GM settings store is nil")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	settings := store.settings
	settings.RegistrationReward = reward.Clone()
	return store.updateLocked(settings)
}

func (server *Server) handleRegistrationReward(writer http.ResponseWriter, request *http.Request) {
	if server.settings == nil {
		writeInternalError(writer, fmt.Errorf("GM settings store is unavailable"))
		return
	}
	switch request.Method {
	case http.MethodGet:
		writeJSON(writer, http.StatusOK, server.settings.Snapshot().RegistrationReward)
	case http.MethodPut:
		var reward persistence.RegistrationRewardTemplate
		if !decodeJSONBody(writer, request, &reward) {
			return
		}
		if err := reward.Validate(); err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		for _, item := range reward.Items {
			if _, known := server.itemByID[uint32(item.ItemID)]; !known {
				writeError(writer, http.StatusBadRequest, "客户端物品目录中没有该 ID")
				return
			}
		}
		if err := server.settings.UpdateRegistrationReward(reward); err != nil {
			if errors.Is(err, ErrInvalidSettings) {
				writeError(writer, http.StatusBadRequest, err.Error())
			} else {
				writeInternalError(writer, err)
			}
			return
		}
		writeJSON(writer, http.StatusOK, server.settings.Snapshot().RegistrationReward)
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut)
	}
}
