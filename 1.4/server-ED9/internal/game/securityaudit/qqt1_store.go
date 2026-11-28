// Package securityaudit records bounded gameplay observations for human review.
// It has no account, moderation, settlement, or transport mutation capability.
package securityaudit

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

const MaxEvents = 50000

// Fixed precision keeps textual SQLite ordering correct at exact-second
// boundaries as well as for fractional timestamps.
const storedTimeFormat = "2006-01-02T15:04:05.000000000Z"

type Coverage struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

func Capabilities() []Coverage {
	return []Coverage{
		{"fast_kill", "秒怪／异常速通", "记录服务端开关卡耗时和快速死亡报告；不证明伤害来源"},
		{"damage", "伤害异常", "记录同一伤害报告的字段冲突；独立伤害真值仍待补全"},
		{"bombs", "无限泡／密集放泡", "记录短时密集放泡；不是完整泡泡实例／容量裁定"},
		{"speed", "加速／位移异常", "记录连续位置跳变；需排除网络积压、技能和传送"},
		{"wall", "历史静态格位置记录", "静态墙格判定已停用；历史记录不能区分正常竞技上墙、墙体变化与外挂，不作为TAB或穿墙作弊依据"},
	}
}

func ValidKind(kind string) bool {
	if kind == "adventure_rule" {
		return true
	}
	for _, item := range Capabilities() {
		if item.Kind == kind {
			return true
		}
	}
	return false
}

type Event struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	UIN      uint32    `json:"uin"`
	RoomID   uint16    `json:"room_id"`
	GameID   uint32    `json:"game_id"`
	StageID  uint32    `json:"stage_id"`
	MapID    uint32    `json:"map_id"`
	ActorID  uint16    `json:"actor_id"`
	Kind     string    `json:"kind"`
	Reason   string    `json:"reason"`
	Nickname string    `json:"nickname,omitempty"`
}

type AccountSummary struct {
	UIN      uint32 `json:"uin"`
	Kind     string `json:"kind"`
	Count    uint64 `json:"count"`
	LastAt   string `json:"last_at"`
	Nickname string `json:"nickname,omitempty"`
}

type Filter struct {
	UIN  uint32
	Kind string
	Page int
}
type Report struct {
	Enabled          bool             `json:"enabled"`
	AutomaticBan     bool             `json:"automatic_ban"`
	AdventureRules   []AdventureRule  `json:"adventure_rules"`
	Coverage         []Coverage       `json:"coverage"`
	Page             int              `json:"page"`
	PageSize         int              `json:"page_size"`
	Total            int              `json:"total"`
	Summary          []AccountSummary `json:"summary"`
	Events           []Event          `json:"events"`
	Dropped          uint64           `json:"dropped_observations"`
	WriteFailures    uint64           `json:"write_failures"`
	DroppedScopes    uint64           `json:"dropped_scopes"`
	RetentionDays    int              `json:"retention_days"`
	SummaryTruncated bool             `json:"summary_truncated"`
}

func EmptyReport() Report {
	return Report{Coverage: Capabilities(), AdventureRules: AdventureRules(), Page: 1, PageSize: 20, Summary: []AccountSummary{}, Events: []Event{}, RetentionDays: 7}
}

// Only the single writer touches this separate sidecar database. Network
// dispatchers enqueue without waiting for disk; overload is explicitly exposed.
type Recorder struct {
	db       *sql.DB
	queue    chan Event
	done     chan struct{}
	mu       sync.RWMutex
	closed   bool
	dropped  atomic.Uint64
	failures atomic.Uint64
}

func Open(path string) (*Recorder, error) {
	if path == "" {
		return nil, fmt.Errorf("empty security observation database path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=2000;
CREATE TABLE IF NOT EXISTS security_observations (
 id TEXT PRIMARY KEY, at TEXT NOT NULL, uin INTEGER NOT NULL, room INTEGER NOT NULL,
 game INTEGER NOT NULL, stage INTEGER NOT NULL, map INTEGER NOT NULL, actor INTEGER NOT NULL,
 kind TEXT NOT NULL, reason TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS security_observations_time ON security_observations(at DESC,id);
CREATE INDEX IF NOT EXISTS security_observations_account ON security_observations(uin,kind,at DESC);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	r := &Recorder{db: db, queue: make(chan Event, 256), done: make(chan struct{})}
	go r.writeLoop()
	return r, nil
}

func (r *Recorder) Record(event Event) bool {
	if r == nil {
		return false
	}
	_, err := hex.DecodeString(event.ID)
	if err != nil || len(event.ID) != 64 || event.UIN == 0 || event.GameID == 0 || event.StageID == 0 || event.At.IsZero() || !ValidKind(event.Kind) || len(event.Reason) > 1600 {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return false
	}
	select {
	case r.queue <- event:
		return true
	default:
		r.dropped.Add(1)
		return false
	}
}

func (r *Recorder) writeLoop() {
	defer close(r.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	batch := make([]Event, 0, 128)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tx, err := r.db.BeginTx(ctx, nil)
		if err == nil {
			for _, e := range batch {
				_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO security_observations VALUES(?,?,?,?,?,?,?,?,?,?)`, e.ID, e.At.UTC().Format(storedTimeFormat), e.UIN, e.RoomID, e.GameID, e.StageID, e.MapID, e.ActorID, e.Kind, e.Reason)
				if err != nil {
					break
				}
			}
			if err == nil {
				_, err = tx.ExecContext(ctx, `DELETE FROM security_observations WHERE at < ?`, time.Now().Add(-7*24*time.Hour).UTC().Format(storedTimeFormat))
			}
			if err == nil {
				_, err = tx.ExecContext(ctx, `DELETE FROM security_observations WHERE id IN (SELECT id FROM security_observations ORDER BY at DESC,id DESC LIMIT -1 OFFSET ?)`, MaxEvents)
			}
			if err == nil {
				err = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		if err != nil {
			r.failures.Add(1)
			r.dropped.Add(uint64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case e, ok := <-r.queue:
			if !ok {
				flush()
				return
			}
			batch = append(batch, e)
			if len(batch) == cap(batch) {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (r *Recorder) Query(ctx context.Context, f Filter) (Report, error) {
	result := EmptyReport()
	if r == nil {
		return result, nil
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Page > 2501 {
		return result, fmt.Errorf("page out of range")
	}
	if f.Kind != "" && !ValidKind(f.Kind) {
		return result, fmt.Errorf("unknown observation category")
	}
	result.Enabled = true
	result.Page = f.Page
	result.Dropped = r.dropped.Load()
	result.WriteFailures = r.failures.Load()
	where := "at >= ?"
	args := []any{time.Now().Add(-7 * 24 * time.Hour).UTC().Format(storedTimeFormat)}
	if f.UIN != 0 {
		where += " AND uin=?"
		args = append(args, f.UIN)
	}
	if f.Kind != "" {
		where += " AND kind=?"
		args = append(args, f.Kind)
	}
	if err := r.db.QueryRowContext(ctx, "SELECT count(*) FROM security_observations WHERE "+where, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := r.db.QueryContext(ctx, "SELECT uin,kind,count(*),max(at) FROM security_observations WHERE "+where+" GROUP BY uin,kind ORDER BY max(at) DESC,uin,kind LIMIT 201", args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var e AccountSummary
		if err = rows.Scan(&e.UIN, &e.Kind, &e.Count, &e.LastAt); err != nil {
			break
		}
		result.Summary = append(result.Summary, e)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return result, err
	}
	if len(result.Summary) > 200 {
		result.Summary = result.Summary[:200]
		result.SummaryTruncated = true
	}
	pageArgs := append(append([]any{}, args...), 20, (f.Page-1)*20)
	rows, err = r.db.QueryContext(ctx, "SELECT id,at,uin,room,game,stage,map,actor,kind,reason FROM security_observations WHERE "+where+" ORDER BY at DESC,id DESC LIMIT ? OFFSET ?", pageArgs...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var e Event
		var at string
		if err = rows.Scan(&e.ID, &at, &e.UIN, &e.RoomID, &e.GameID, &e.StageID, &e.MapID, &e.ActorID, &e.Kind, &e.Reason); err != nil {
			break
		}
		e.At, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			break
		}
		result.Events = append(result.Events, e)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	return result, err
}

func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		<-r.done
		return nil
	}
	r.closed = true
	close(r.queue)
	r.mu.Unlock()
	<-r.done
	return r.db.Close()
}
