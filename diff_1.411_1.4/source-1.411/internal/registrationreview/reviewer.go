package registrationreview

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

type Pending struct {
	UIN        uint32 `json:"uin"`
	CreatedUTC string `json:"created_utc"`
}

type Event struct {
	Time   string `json:"time_utc"`
	Action string `json:"action"`
	UIN    uint32 `json:"uin,omitempty"`
	Group  uint64 `json:"group,omitempty"`
	Bot    string `json:"bot,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type Stats struct {
	Pending          int `json:"pending"`
	Approved         int `json:"approved"`
	Deleted          int `json:"deleted"`
	Retained         int `json:"retained"`
	Skipped          int `json:"skipped"`
	PreviewApprovals int `json:"preview_approvals"`
	PreviewDeletions int `json:"preview_deletions"`
}

type botRuntime struct {
	cfg   BotConfig
	qq    uint64
	token string
}

type Reviewer struct {
	cfg        Config
	db         *sql.DB
	client     *http.Client
	gmUser     string
	gmPassword string
	bots       []botRuntime
	groups     []uint64
	events     func(Event)
	now        func() time.Time
}

func New(ctx context.Context, cfg Config, events func(Event)) (*Reviewer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	r := &Reviewer{cfg: cfg, client: newHTTPClient(cfg.HTTPTimeoutSeconds), events: events, now: time.Now}
	r.gmUser, r.gmPassword = os.Getenv(cfg.GMUsernameEnv), os.Getenv(cfg.GMPasswordEnv)
	if r.gmUser == "" || r.gmPassword == "" || strings.Contains(r.gmUser, ":") || len(r.gmUser)+len(r.gmPassword) > 2500 {
		return nil, errors.New("GM credential environment variables are missing or invalid")
	}
	for _, bot := range cfg.Bots {
		token := os.Getenv(bot.TokenEnv)
		if token == "" || len(token) > 4096 || strings.ContainsAny(token, "\r\n\x00") {
			return nil, errors.New("OneBot token environment variable is missing or invalid")
		}
		qq, _ := parseID(bot.ExpectedQQ)
		r.bots = append(r.bots, botRuntime{cfg: bot, qq: qq, token: token})
	}
	for _, group := range cfg.Groups {
		id, _ := parseID(group)
		r.groups = append(r.groups, id)
	}
	db, err := openStore(ctx, cfg.DatabasePath)
	if err != nil {
		return nil, err
	}
	r.db = db
	return r, nil
}

func (r *Reviewer) Close() error {
	r.client.CloseIdleConnections()
	return r.db.Close()
}

func (r *Reviewer) emit(event Event) {
	if r.events != nil {
		event.Time = r.now().UTC().Format(time.RFC3339Nano)
		r.events(event)
	}
}

func (r *Reviewer) pending(ctx context.Context) ([]Pending, error) {
	status, data, err := r.request(ctx, http.MethodGet, strings.TrimSuffix(r.cfg.GMBaseURL, "/")+"/gm/api/registrations", nil, "", true)
	if err != nil || status != http.StatusOK {
		return nil, errors.New("GM pending request failed; no registration changes made")
	}
	var response struct {
		Requests *[]Pending `json:"requests"`
	}
	// The real server returns [] (or null in older builds), never omits requests.
	var shape map[string]jsonPresence
	if decodeJSON(data, &shape) != nil || shape["requests"] == nil || decodeJSON(data, &response) != nil {
		return nil, errors.New("invalid GM registration response")
	}
	if response.Requests == nil {
		return nil, nil
	}
	seen := make(map[uint32]bool)
	for _, request := range *response.Requests {
		if request.UIN == 0 || seen[request.UIN] {
			return nil, errors.New("invalid or duplicate GM registration ID")
		}
		if _, err := time.Parse(time.RFC3339Nano, request.CreatedUTC); err != nil {
			return nil, errors.New("invalid GM registration timestamp")
		}
		seen[request.UIN] = true
	}
	return *response.Requests, nil
}

// jsonPresence distinguishes a missing field from a present JSON null.
type jsonPresence []byte

func (value *jsonPresence) UnmarshalJSON(data []byte) error {
	*value = append((*value)[:0], data...)
	return nil
}

func (r *Reviewer) approve(ctx context.Context, p Pending) (bool, error) {
	status, data, err := r.request(ctx, http.MethodPost, fmt.Sprintf("%s/gm/api/registrations/%d/approve", strings.TrimSuffix(r.cfg.GMBaseURL, "/"), p.UIN), nil, "", true)
	if err != nil {
		return false, errors.New("GM approval transport failed")
	}
	if status == http.StatusConflict {
		return false, nil
	}
	var result struct {
		OK bool `json:"ok"`
	}
	if status != http.StatusOK || decodeJSON(data, &result) != nil || !result.OK {
		return false, errors.New("GM approval failed")
	}
	return true, nil
}

func (r *Reviewer) Check(ctx context.Context) error {
	requests, err := r.pending(ctx)
	if err != nil {
		return err
	}
	for _, p := range requests {
		matched, err := r.pendingMatches(ctx, p)
		if err != nil || !matched {
			return errors.New("GM request and configured live database do not match; recheck database_path")
		}
	}
	snapshots := r.collectSnapshots(ctx)
	if len(snapshots) != len(r.groups) {
		return errors.New("not every allowed group has a complete online query provider")
	}
	r.emit(Event{Action: "check_ok", Reason: "gm_database_and_all_groups_readable"})
	return nil
}

func (r *Reviewer) RunOnce(ctx context.Context, apply bool) (Stats, error) {
	var stats Stats
	requests, err := r.pending(ctx)
	if err != nil {
		return stats, err
	}
	stats.Pending = len(requests)
	if len(requests) == 0 {
		return stats, nil
	}
	// All snapshots are local to this cycle. Failures never reuse old negatives.
	snapshots := r.collectSnapshots(ctx)
	for _, p := range requests {
		if err := ctx.Err(); err != nil {
			return stats, errors.New("review cancelled")
		}
		matched, err := r.pendingMatches(ctx, p)
		if err != nil {
			return stats, err
		}
		if !matched {
			stats.Skipped++
			r.emit(Event{Action: "skip", UIN: p.UIN, Reason: "request_changed_account_exists_or_database_mismatch"})
			continue
		}
		decision, group := r.decision(p.UIN, snapshots)
		if decision == "retain" {
			stats.Retained++
			r.emit(Event{Action: "retain", UIN: p.UIN, Reason: "at_least_one_group_unknown_or_snapshot_expired"})
			continue
		}
		if !apply {
			if decision == "approve" {
				stats.PreviewApprovals++
			} else {
				stats.PreviewDeletions++
			}
			r.emit(Event{Action: "preview_" + decision, UIN: p.UIN, Group: group})
			continue
		}
		var changed bool
		if decision == "approve" {
			changed, err = r.approve(ctx, p)
		} else {
			changed, err = r.deletePending(ctx, p)
		}
		if err != nil {
			stats.Retained++
			r.emit(Event{Action: "retain", UIN: p.UIN, Reason: err.Error()})
			continue
		}
		if !changed {
			stats.Skipped++
			r.emit(Event{Action: "skip", UIN: p.UIN, Reason: "request_already_handled_or_changed"})
		} else if decision == "approve" {
			stats.Approved++
			r.emit(Event{Action: "approved", UIN: p.UIN, Group: group, Reason: "member_of_allowed_group"})
		} else {
			stats.Deleted++
			r.emit(Event{Action: "deleted", UIN: p.UIN, Reason: "absent_from_all_complete_group_snapshots"})
		}
	}
	return stats, nil
}
