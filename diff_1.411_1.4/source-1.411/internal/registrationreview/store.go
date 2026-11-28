package registrationreview

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

func openStore(ctx context.Context, path string) (*sql.DB, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("database file does not exist or is not a regular file")
	}
	// Escape path delimiters including ? and #, while preserving URI mode=rw.
	dsn := "file:" + url.PathEscape(filepath.ToSlash(path)) + "?mode=rw&_pragma=busy_timeout(2000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, errors.New("cannot open existing database")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	for _, query := range []string{
		`SELECT uin,status,created_utc FROM registration_requests LIMIT 0`,
		`SELECT uin FROM local_players LIMIT 0`,
	} {
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			db.Close()
			return nil, errors.New("database schema is not the supported QQTang registration schema")
		}
		rows.Close()
	}
	return db, nil
}

func (r *Reviewer) pendingMatches(ctx context.Context, p Pending) (bool, error) {
	var matches bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM registration_requests
		WHERE uin=? AND status='pending' AND created_utc=?
		AND NOT EXISTS (SELECT 1 FROM local_players WHERE uin=?)
	)`, p.UIN, p.CreatedUTC, p.UIN).Scan(&matches)
	if err != nil {
		return false, errors.New("database pending-state read failed")
	}
	return matches, nil
}

func (r *Reviewer) deletePending(ctx context.Context, p Pending) (bool, error) {
	// One statement is atomic even when the game server approves concurrently.
	result, err := r.db.ExecContext(ctx, `DELETE FROM registration_requests
		WHERE uin=? AND status='pending' AND created_utc=?
		AND NOT EXISTS(SELECT 1 FROM local_players WHERE uin=?)`, p.UIN, p.CreatedUTC, p.UIN)
	if err != nil {
		return false, errors.New("database conditional pending deletion failed")
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, errors.New("cannot confirm conditional deletion")
	}
	return count == 1, nil
}
