package gm

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"qqtang/internal/server/persistence"
)

type rewardRequest struct {
	persistence.RewardGrant
	AllAccounts bool `json:"all_accounts"`
	AllOnline   bool `json:"all_online"`
	AllRecent7Days bool `json:"all_recent_7d"`
}

func (server *Server) handleRewards(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodPost)
		return
	}
	var input rewardRequest
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	grant := input.RewardGrant
	var validationErr error
	selectedScopes:=0
	for _, chosen:=range []bool{input.AllAccounts,input.AllOnline,input.AllRecent7Days} {if chosen {selectedScopes++}}
	if selectedScopes>1 {
		writeError(writer, http.StatusBadRequest, "全员、在线和近7天活跃范围不能同时选择")
		return
	}
	if selectedScopes != 0 {
		validationErr = grant.ValidateContents()
		if len(grant.UINs) != 0 {
			validationErr = fmt.Errorf("全员发放不能指定部分用户：%w", persistence.ErrInvalidReward)
		}
	} else {
		validationErr = grant.Validate()
	}
	if validationErr != nil {
		writeError(writer, http.StatusBadRequest, validationErr.Error())
		return
	}
	for _, item := range grant.Items {
		if _, known := server.knownItem(uint32(item.ItemID)); !known {
			writeError(writer, http.StatusBadRequest, "客户端物品目录中没有该 ID")
			return
		}
	}
	scope := "selected"
	if input.AllAccounts {
		scope = "all"
	} else if input.AllOnline {
		scope = "online"
	} else if input.AllRecent7Days {
		scope = "recent7d"
	}
	grant.Audit = &persistence.GMRewardAudit{Actor: server.historyActor(), Scope: scope}
	for _, item := range grant.Items {
		entry, _ := server.knownItem(uint32(item.ItemID))
		grant.Audit.Items = append(grant.Audit.Items, persistence.GMHistoryItem{RewardItem: item, Name: entry.Name})
	}
	recipients := grant.UINs
	var err error
	if input.AllAccounts {
		recipients, err = server.players.GrantRewardsToAll(request.Context(), grant)
	} else if input.AllOnline {
		seen := make(map[uint32]bool)
		recipients = nil
		if server.onlineUsers != nil {
			for _, user := range server.onlineUsers() {
				if user.UIN != 0 && !seen[user.UIN] {
					seen[user.UIN] = true
					recipients = append(recipients, user.UIN)
				}
			}
		}
		if len(recipients) == 0 {
			writeError(writer, http.StatusBadRequest, "当前没有在线用户")
			return
		}
		recipients, err = server.players.GrantRewardsToSnapshot(request.Context(), grant, recipients)
	} else if input.AllRecent7Days {
		// Rolling 168 hours of successfully authenticated section logins.
		// The snapshot is based on the server clock, not on client timestamps or
		// mutable profile.updated_utc. Offline users remain eligible.
		if server.store == nil {
			writeError(writer, http.StatusServiceUnavailable, "活跃账号记录不可用")
			return
		}
		recipients,err=server.store.ListLoggedInSince(request.Context(),time.Now().Add(-7*24*time.Hour))
		if err==nil && len(recipients)==0 {
			writeError(writer,http.StatusBadRequest,"最近7天没有已记录的成功登录账号；上线前的历史登录不能凭空补算")
			return
		}
		if err==nil {recipients,err=server.players.GrantRewardsToSnapshot(request.Context(),grant,recipients)}
	} else {
		err = server.players.GrantRewards(request.Context(), grant)
	}
	if err != nil {
		switch {
		case errors.Is(err, persistence.ErrInvalidReward):
			writeError(writer, http.StatusBadRequest, err.Error())
		case errors.Is(err, persistence.ErrRewardLimitReached):
			writeError(writer, http.StatusConflict, err.Error())
		default:
			writeStoreError(writer, err)
		}
		return
	}
	if server.profileReload != nil {
		for _, uin := range recipients {
			server.profileReload(uin)
		}
	}
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true, "recipient_count": len(recipients), "all_accounts": input.AllAccounts, "all_online": input.AllOnline, "all_recent_7d":input.AllRecent7Days})
}
