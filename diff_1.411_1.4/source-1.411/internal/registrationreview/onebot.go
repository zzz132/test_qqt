package registrationreview

import (
	"context"
	"errors"
	"time"
)

type groupInfo struct {
	ID          wireID `json:"group_id"`
	MemberCount int    `json:"member_count"`
}

type groupMember struct {
	GroupID wireID `json:"group_id"`
	UserID  wireID `json:"user_id"`
}

type snapshot struct {
	members  map[uint64]bool
	observed time.Time
}

func (r *Reviewer) botOnline(ctx context.Context, bot botRuntime) bool {
	var state struct {
		Online bool `json:"online"`
		Good   bool `json:"good"`
	}
	return r.botCall(ctx, bot, "get_status", nil, &state) == nil && state.Online && state.Good
}

func (r *Reviewer) groupSnapshot(ctx context.Context, bot botRuntime, group uint64) (snapshot, error) {
	params := map[string]any{"group_id": group, "no_cache": true}
	var before, after groupInfo
	if r.botCall(ctx, bot, "get_group_info", params, &before) != nil || uint64(before.ID) != group || before.MemberCount <= 0 || before.MemberCount > 100000 {
		return snapshot{}, errors.New("group_info_unavailable")
	}
	var members []groupMember
	if r.botCall(ctx, bot, "get_group_member_list", params, &members) != nil || members == nil {
		return snapshot{}, errors.New("member_list_unavailable")
	}
	unique := make(map[uint64]bool, len(members))
	for _, member := range members {
		id := uint64(member.UserID)
		if uint64(member.GroupID) != group || id == 0 || unique[id] {
			return snapshot{}, errors.New("member_list_invalid")
		}
		unique[id] = true
	}
	if r.botCall(ctx, bot, "get_group_info", params, &after) != nil || uint64(after.ID) != group || after.MemberCount != before.MemberCount || after.MemberCount != len(unique) || !unique[bot.qq] {
		return snapshot{}, errors.New("member_list_incomplete_or_changed")
	}
	return snapshot{members: unique, observed: r.now()}, nil
}

func (r *Reviewer) collectSnapshots(ctx context.Context) map[uint64]snapshot {
	result := make(map[uint64]snapshot)
	for _, bot := range r.bots {
		if ctx.Err() != nil {
			break
		}
		if !r.botOnline(ctx, bot) {
			r.emit(Event{Action: "bot_unknown", Bot: bot.cfg.Name, Reason: "bot_offline_or_status_failed"})
			continue
		}
		var login struct {
			UserID wireID `json:"user_id"`
		}
		if r.botCall(ctx, bot, "get_login_info", nil, &login) != nil || uint64(login.UserID) != bot.qq {
			r.emit(Event{Action: "bot_unknown", Bot: bot.cfg.Name, Reason: "query_qq_mismatch_or_login_failed"})
			continue
		}
		var groups []groupInfo
		if r.botCall(ctx, bot, "get_group_list", nil, &groups) != nil || groups == nil {
			r.emit(Event{Action: "bot_unknown", Bot: bot.cfg.Name, Reason: "group_list_failed"})
			continue
		}
		available := make(map[uint64]bool)
		valid := true
		for _, group := range groups {
			id := uint64(group.ID)
			if id == 0 || available[id] {
				valid = false
				break
			}
			available[id] = true
		}
		if !valid {
			r.emit(Event{Action: "bot_unknown", Bot: bot.cfg.Name, Reason: "invalid_group_list"})
			continue
		}
		candidate := make(map[uint64]snapshot)
		for _, group := range r.groups {
			if _, complete := result[group]; complete || !available[group] {
				continue
			}
			snap, err := r.groupSnapshot(ctx, bot, group)
			if err != nil {
				r.emit(Event{Action: "group_unknown", Bot: bot.cfg.Name, Group: group, Reason: err.Error()})
				continue
			}
			candidate[group] = snap
		}
		// Drop even successfully cached responses if the bot disconnected mid-read.
		if !r.botOnline(ctx, bot) {
			r.emit(Event{Action: "bot_unknown", Bot: bot.cfg.Name, Reason: "bot_disconnected_during_query"})
			continue
		}
		for group, snap := range candidate {
			result[group] = snap
		}
	}
	for _, group := range r.groups {
		if _, ok := result[group]; !ok {
			r.emit(Event{Action: "group_unknown", Group: group, Reason: "no_complete_online_provider"})
		}
	}
	return result
}

func (r *Reviewer) decision(uin uint32, snapshots map[uint64]snapshot) (decision string, group uint64) {
	allKnown := true
	for _, id := range r.groups {
		snap, ok := snapshots[id]
		age := r.now().Sub(snap.observed)
		if !ok || age < 0 || age > 60*time.Second {
			allKnown = false
			continue
		}
		if snap.members[uint64(uin)] {
			return "approve", id
		}
	}
	if allKnown {
		return "delete", 0
	}
	return "retain", 0
}
