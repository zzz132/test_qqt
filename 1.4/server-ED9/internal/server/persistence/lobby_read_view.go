package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
	"runtime"
	"strings"
	"sync"
	"time"
)

// LobbyReadView owns a separate, bounded read-only pool. Its API deliberately
// excludes credential/inventory/business mutation operations.
type LobbyReadView struct {
	db       *sql.DB
	once     sync.Once
	closeErr error
}

func (v *LobbyReadView) LoadPublicProfile(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	p, e := loadProfileBase(ctx, v.db, uin)
	if e != nil {
		return game.PlayerProfile{}, e
	}
	p.Inventory = nil
	if e = p.Validate(); e != nil {
		return game.PlayerProfile{}, fmt.Errorf("validate persisted profile for UIN %d: %w", uin, e)
	}
	return p, nil
}
func (v *LobbyReadView) LoadEquipment(ctx context.Context, uin uint32) ([]equipment.Assignment, error) {
	return loadEquipmentFrom(ctx, v.db, uin)
}
func (v *LobbyReadView) EffectiveIdentity(ctx context.Context, uin uint32, stored uint32, now time.Time) (uint32, error) {
	return effectiveIdentityFrom(ctx, v.db, uin, stored, now)
}
func (v *LobbyReadView) Stats() sql.DBStats { return v.db.Stats() }
func (v *LobbyReadView) Close() error {
	if v == nil {
		return nil
	}
	v.once.Do(func() { v.closeErr = v.db.Close() })
	return v.closeErr
}
func (s *PlayerStore) LobbyReadView() *LobbyReadView {
	if s == nil {
		return nil
	}
	return s.lobbyRead.Load()
}
func readOnlyLobbyDSN(path string) (string, string, error) {
	if path == "" || path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") {
		return "", "", nil
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", "", e
	}
	abs, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return "", "", e
	}
	info, e := os.Stat(abs)
	if e != nil {
		return "", "", e
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("lobby read path is not a disk file")
	}
	if strings.HasPrefix(abs, `\\`) {
		return "", "", nil
	}
	uriPath := filepath.ToSlash(abs)
	if runtime.GOOS == "windows" {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	return u.String(), abs, nil
}

// EnableLobbyReadPool must run at construction, before requests. Disk pool
// failures are returned; memory/URI fixtures retain the original pool untouched.
func (s *PlayerStore) EnableLobbyReadPool(ctx context.Context, size int) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("player store unavailable")
	}
	if size != 2 && size != 4 {
		return fmt.Errorf("lobby pool size must be2 or4")
	}
	s.lobbyReadMu.Lock()
	defer s.lobbyReadMu.Unlock()
	if s.lobbyReadClosed {
		return fmt.Errorf("player store closed")
	}
	if s.lobbyRead.Load() != nil {
		return fmt.Errorf("lobby read pool already enabled")
	}
	dsn, path, e := readOnlyLobbyDSN(s.diskPath)
	if e != nil {
		return e
	}
	if dsn == "" {
		return nil
	}
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(size)
	db.SetMaxIdleConns(size)
	success := false
	connections := []*sql.Conn{}
	defer func() {
		for _, c := range connections {
			c.Close()
		}
		if !success {
			db.Close()
		}
	}()
	for i := 0; i < size; i++ {
		c, e := db.Conn(ctx)
		if e != nil {
			return e
		}
		connections = append(connections, c)
		var timeout, version int
		if e = c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); e != nil {
			return e
		}
		if timeout != 5000 {
			return fmt.Errorf("lobby read timeout not configured")
		}
		if e = c.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&version); e != nil {
			return e
		}
		rows, e := c.QueryContext(ctx, "PRAGMA database_list")
		if e != nil {
			return e
		}
		matched := false
		for rows.Next() {
			var seq int
			var name, file string
			if e = rows.Scan(&seq, &name, &file); e != nil {
				rows.Close()
				return e
			}
			if name == "main" {
				actual, err := filepath.EvalSymlinks(file)
				if err == nil && sameLobbyFile(actual, path) {
					matched = true
				}
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if !matched {
			return fmt.Errorf("lobby read pool database identity differs")
		}
	}
	s.lobbyRead.Store(&LobbyReadView{db: db})
	success = true
	return nil
}

func sameLobbyFile(a, b string) bool {
	x, e := os.Stat(a)
	if e != nil {
		return false
	}
	y, e := os.Stat(b)
	return e == nil && os.SameFile(x, y)
}
