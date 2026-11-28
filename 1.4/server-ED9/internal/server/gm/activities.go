package gm

import (
	"encoding/json"
	"io"
	"net/http"
	"qqtang/internal/game/activities"
	"strconv"
)

func (server *Server) handleActivities(w http.ResponseWriter, r *http.Request) {
	server.handleActivityConfigs(w, r, false)
}
func (server *Server) handleLotteries(w http.ResponseWriter, r *http.Request) {
	server.handleActivityConfigs(w, r, true)
}
func (server *Server) handleLotteryTemplate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	switch r.URL.Query().Get("kind") {
	case activities.BubbleLotteryKind:
		writeJSON(w, http.StatusOK, activities.BubbleLotteryTemplate())
		return
	case activities.WingLotteryKind:
		writeJSON(w, http.StatusOK, activities.WingLotteryDraft())
		return
	case "", "lottery":
	default:
		writeError(w, http.StatusBadRequest, "无效的抽奖类型")
		return
	}
	for _, cfg := range activities.DefaultConfigs() {
		if cfg.ID == activities.LuckyStarID {
			writeJSON(w, http.StatusOK, cfg)
			return
		}
	}
	writeError(w, http.StatusNotFound, "默认奖池不可用")
}

func (server *Server) handleCardLotterySwitch(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	if !activities.IsCardLottery(kind) {
		writeError(w, http.StatusBadRequest, "请选择抽奖卡类型")
		return
	}
	if server.store == nil {
		writeError(w, http.StatusServiceUnavailable, "活动数据库未连接")
		return
	}
	type switchState struct {
		Enabled *bool `json:"enabled"`
	}
	switch r.Method {
	case http.MethodGet:
		enabled, err := server.store.CardLotteryEnabled(r.Context(), kind)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, switchState{Enabled: &enabled})
	case http.MethodPut:
		var body switchState
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.Enabled == nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, http.StatusBadRequest, "请提交有效的总开关状态")
			return
		}
		if err := server.store.SetCardLotteryEnabled(r.Context(), kind, *body.Enabled); err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, body)
	default:
		writeMethodNotAllowed(w, http.MethodGet, http.MethodPut)
	}
}

func (server *Server) handleActivityConfigs(w http.ResponseWriter, r *http.Request, lotteryOnly bool) {
	lotteryKind := "lottery"
	if lotteryOnly {
		kind := r.URL.Query().Get("kind")
		if activities.IsCardLottery(kind) {
			lotteryKind = kind
		} else if kind != "" && kind != "lottery" {
			writeError(w, http.StatusBadRequest, "无效的抽奖类型")
			return
		}
	}
	if server.store == nil {
		writeError(w, 503, "活动数据库未连接")
		return
	}
	switch r.Method {
	case http.MethodGet:
		configs, err := server.store.ListActivityConfigs(r.Context())
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if lotteryOnly {
			filtered := []activities.Config{}
			for _, c := range configs {
				if c.Kind == lotteryKind {
					if c.Lottery != nil && !activities.IsCardLottery(c.Kind) {
						for i := range c.Lottery.Prizes {
							c.Lottery.Prizes[i].Grade = c.Lottery.Prizes[i].DisplayGrade()
						}
					}
					filtered = append(filtered, c)
				}
			}
			configs = filtered
		}
		writeJSON(w, 200, configs)
	case http.MethodPut:
		var cfg activities.Config
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			writeError(w, 400, "无效的活动配置："+err.Error())
			return
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			writeError(w, 400, "请只提交一份活动配置")
			return
		}
		if lotteryOnly && (cfg.Kind != lotteryKind || cfg.Lottery == nil || cfg.Login != nil || cfg.Buy != nil || cfg.Convert != nil || cfg.Adventure != nil || cfg.BossDrops != nil || len(cfg.Offers) > 0 || len(cfg.DropSources) > 0 || len(cfg.CleanupItemIDs) > 0) {
			writeError(w, 400, "抽奖活动只配置奖池与抽奖规则，请在特殊活动中配置签到、兑换和掉落")
			return
		}
		if lotteryOnly {
			existing, err := server.store.GetActivityConfig(r.Context(), cfg.ID)
			if err == nil && existing.Kind != lotteryKind {
				writeError(w, 400, "这个编号已用于其他活动，请使用独立编号")
				return
			}
		}
		actor, _, _ := r.BasicAuth()
		if actor == "" {
			actor = server.historyActor()
		}
		if err := server.validateActivityItems(cfg); err != nil {
			writeError(w, 400, err.Error())
			return
		}
		saved, err := server.store.SaveActivityConfig(r.Context(), cfg, actor)
		if err != nil {
			writeError(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, saved)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func (server *Server) handleActivityHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	if server.store == nil {
		writeError(w, 503, "活动数据库未连接")
		return
	}
	id := r.URL.Query().Get("id")
	if !activities.ValidID(id) {
		writeError(w, 400, "请选择活动")
		return
	}
	history, err := server.store.ListActivityConfigHistory(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, 200, history)
}
func (server *Server) handleActivityTransactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(405)
		return
	}
	if server.store == nil {
		writeError(w, 503, "活动数据库未连接")
		return
	}
	var uin uint64
	var err error
	if s := r.URL.Query().Get("uin"); s != "" {
		uin, err = strconv.ParseUint(s, 10, 32)
		if err != nil || uin == 0 {
			writeError(w, 400, "账号无效")
			return
		}
	}
	id := r.URL.Query().Get("id")
	if id != "" && !activities.ValidID(id) {
		writeError(w, 400, "活动编号无效")
		return
	}
	rows, err := server.store.ListActivityTransactions(r.Context(), uint32(uin), id, 200)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, 200, rows)
}

func (s *Server) handleActivityAdventureTemplate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(struct {
		Routes   []activities.AdventureRouteInfo `json:"routes"`
		Template *activities.AdventureRule       `json:"template"`
	}{activities.AdventureRoutes(), activities.DefaultAdventureRule()})
}
