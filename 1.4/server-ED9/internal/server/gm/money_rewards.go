package gm

import (
	"errors"
	"fmt"
	"net/http"
	"qqtang/internal/game/moneyreward"
	"time"
)

type MoneyRewardVersion struct {
	Version uint64             `json:"version"`
	SavedAt time.Time          `json:"saved_at"`
	Config  moneyreward.Config `json:"config"`
}

func cloneMoneySettings(s Settings) Settings {
	if s.MoneyRewards != nil {
		c := s.MoneyRewards.Clone()
		s.MoneyRewards = &c
	}
	s.MoneyRewardHistory = append([]MoneyRewardVersion(nil), s.MoneyRewardHistory...)
	for i := range s.MoneyRewardHistory {
		s.MoneyRewardHistory[i].Config = s.MoneyRewardHistory[i].Config.Clone()
	}
	return s
}
func (s *SettingsStore) UpdateMoneyRewards(c moneyreward.Config, version uint64) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := cloneMoneySettings(s.settings)
	if version != uint64(len(n.MoneyRewardHistory)) {
		return fmt.Errorf("%w: 配置已被其他管理员修改，请刷新后再保存", ErrInvalidSettings)
	}
	if len(n.MoneyRewardHistory) == 0 {
		n.MoneyRewardHistory = append(n.MoneyRewardHistory, MoneyRewardVersion{Version: 0, Config: n.MoneyRewards.Clone()})
	}
	c = c.Clone()
	// An older GM client cannot change the archived payout configuration.
	c.Routes = n.MoneyRewards.Routes
	c.GroundRoutes = n.MoneyRewards.GroundRoutes
	n.MoneyRewards = &c
	n.MoneyRewardHistory = append(n.MoneyRewardHistory, MoneyRewardVersion{Version: uint64(len(n.MoneyRewardHistory)), SavedAt: time.Now().UTC(), Config: c})
	return s.updateLocked(n)
}
func (server *Server) handleMoneyRewards(w http.ResponseWriter, r *http.Request) {
	if server.settings == nil {
		writeInternalError(w, fmt.Errorf("settings unavailable"))
		return
	}
	switch r.Method {
	case http.MethodPut:
		var input struct {
			Config  moneyreward.Config `json:"config"`
			Version uint64             `json:"version"`
		}
		if !decodeJSONBody(w, r, &input) {
			return
		}
		if err := server.settings.UpdateMoneyRewards(input.Config, input.Version); err != nil {
			if errors.Is(err, ErrInvalidSettings) {
				writeError(w, http.StatusBadRequest, err.Error())
			} else {
				writeInternalError(w, err)
			}
			return
		}
	case http.MethodGet:
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
		return
	}
	s := server.settings.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"config": s.MoneyRewards, "history": s.MoneyRewardHistory, "version": len(s.MoneyRewardHistory)})
}
