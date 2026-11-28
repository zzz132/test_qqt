package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"qqtang/internal/protocol/game"
)

// LobbyRankKey is the durable, display-only ordering projection. It never
// loads inventory, relationships, equipment or temporary identity. Callers
// supply the current live PlayerID separately and keep their own session's
// Point/Degree authoritative, just as the full-profile list path does.
type LobbyRankKey struct {
	Point  uint32
	Degree uint16
}

func (store *PlayerStore) LoadLobbyRankKeys(ctx context.Context, uins []uint32) (map[uint32]LobbyRankKey, error) {
	if store == nil || store.db == nil {
		return nil, fmt.Errorf("lobby ranking store unavailable")
	}
	return loadLobbyRankKeys(ctx, store.db, uins)
}

func (view *LobbyReadView) LoadLobbyRankKeys(ctx context.Context, uins []uint32) (map[uint32]LobbyRankKey, error) {
	if view == nil || view.db == nil {
		return nil, fmt.Errorf("lobby ranking read view unavailable")
	}
	return loadLobbyRankKeys(ctx, view.db, uins)
}

func loadLobbyRankKeys(ctx context.Context, db lobbyPageQueryer, uins []uint32) (map[uint32]LobbyRankKey, error) {
	keys := make(map[uint32]LobbyRankKey, len(uins))
	unique := make([]uint32, 0, len(uins))
	seen := make(map[uint32]bool, len(uins))
	for _, uin := range uins {
		if uin == 0 {
			return nil, fmt.Errorf("lobby ranking UIN must be non-zero")
		}
		if !seen[uin] {
			seen[uin] = true
			unique = append(unique, uin)
		}
	}
	// Stay below even SQLite's older 999-variable limit. A 300-player room
	// requires one query, not two per-player queries for the two sort fields.
	const batchSize = 512
	for start := 0; start < len(unique); start += batchSize {
		end := min(start+batchSize, len(unique))
		args := make([]any, end-start)
		for index, uin := range unique[start:end] {
			args[index] = uin
		}
		query := `SELECT uin, json_type(profile_json),
			json_type(profile_json, '$.game_info'),
			json_type(profile_json, '$.game_info.points'), json_extract(profile_json, '$.game_info.points'),
			json_type(profile_json, '$.game_info.degree'), json_extract(profile_json, '$.game_info.degree')
			FROM local_players WHERE uin IN (` + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + `)`
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("load lobby ranking keys: %w", err)
		}
		err = scanLobbyRankKeys(rows, keys)
		closeErr := rows.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close lobby ranking rows: %w", closeErr)
		}
	}
	for _, uin := range unique {
		if _, exists := keys[uin]; !exists {
			return nil, fmt.Errorf("load lobby ranking UIN %d: %w", uin, sql.ErrNoRows)
		}
	}
	return keys, nil
}

func scanLobbyRankKeys(rows *sql.Rows, keys map[uint32]LobbyRankKey) error {
	for rows.Next() {
		var uin uint32
		var rootKind string
		var infoKind, pointKind, degreeKind sql.NullString
		var pointValue, degreeValue any
		if err := rows.Scan(&uin, &rootKind, &infoKind, &pointKind, &pointValue, &degreeKind, &degreeValue); err != nil {
			return fmt.Errorf("scan lobby ranking key: %w", err)
		}
		if rootKind != "object" || infoKind.Valid && infoKind.String != "object" && infoKind.String != "null" {
			return fmt.Errorf("invalid lobby ranking profile shape for UIN %d", uin)
		}
		point, err := lobbyRankNumber(pointKind, pointValue, game.MaxPlayerExperience)
		if err != nil {
			return fmt.Errorf("lobby ranking points for UIN %d: %w", uin, err)
		}
		degree, err := lobbyRankNumber(degreeKind, degreeValue, game.MaxPlayerLevel)
		if err != nil {
			return fmt.Errorf("lobby ranking degree for UIN %d: %w", uin, err)
		}
		keys[uin] = LobbyRankKey{Point: uint32(point), Degree: uint16(degree)}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read lobby ranking keys: %w", err)
	}
	return nil
}

func lobbyRankNumber(kind sql.NullString, value any, maximum int64) (int64, error) {
	// encoding/json leaves missing/null uint fields at their zero value. Do
	// not CAST strings, bools or fractional JSON into a seemingly valid rank.
	if !kind.Valid || kind.String == "null" {
		return 0, nil
	}
	number, integer := value.(int64)
	if kind.String != "integer" || !integer || number < 0 || number > maximum {
		return 0, fmt.Errorf("expected an integer in 0..%d", maximum)
	}
	return number, nil
}
