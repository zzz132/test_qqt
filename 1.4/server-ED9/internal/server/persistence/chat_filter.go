package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"qqtang/internal/game/chatfilter"
)

const chatFilterTermsSchema = `CREATE TABLE IF NOT EXISTS chat_filter_terms (
	normalized_word TEXT PRIMARY KEY,
	word TEXT NOT NULL CHECK (length(word) BETWEEN 1 AND 64),
	created_at TEXT NOT NULL,
	created_by TEXT NOT NULL
)`
const chatFilterStateSchema = `CREATE TABLE IF NOT EXISTS chat_filter_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	revision INTEGER NOT NULL CHECK (revision > 0),
	migrated_at TEXT NOT NULL,
	legacy_path TEXT NOT NULL
)`

var ErrChatFilterRevision = errors.New("词库已被其他管理员修改，请重新加载后再删除；输入内容会保留")
var ErrChatFilterUninitialized = errors.New("数据库词库尚未初始化，请更新并重启服务端")

type ChatFilterTerm struct {
	Word      string `json:"word"`
	CreatedAt string `json:"created_at"`
	CreatedBy string `json:"created_by"`
}

type ChatFilterSnapshot struct {
	chatfilter.Dictionary
	Revision uint64           `json:"revision"`
	Storage  string           `json:"storage"`
	Entries  []ChatFilterTerm `json:"entries"`
}

type ChatFilterChange struct {
	ChatFilterSnapshot
	Added   int `json:"added"`
	Removed int `json:"removed"`
	Skipped int `json:"skipped"`
}

func chatFilterKey(word string) string { return strings.ToLower(strings.TrimSpace(word)) }

// InitializeChatFilter imports the old file exactly once. An existing state
// row, including an intentionally empty dictionary, never consults that file.
// Called before game listeners accept traffic. The original file is retained.
func (store *PlayerStore) InitializeChatFilter(ctx context.Context, filter *chatfilter.Filter, legacyPath string, strict bool) error {
	store.chatFilterMu.Lock()
	defer store.chatFilterMu.Unlock()
	if filter == nil {
		filter = store.chatFilter
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revision uint64
	err = tx.QueryRowContext(ctx, `SELECT revision FROM chat_filter_state WHERE id=1`).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		legacy := filter
		if legacyPath != "" {
			if strict {
				legacy, err = chatfilter.Load(legacyPath)
			} else {
				legacy, err = chatfilter.LoadOrDefault(legacyPath)
			}
			if err != nil {
				return fmt.Errorf("迁移旧敏感词库失败（未完成迁移，原文件保留）: %w", err)
			}
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		for _, word := range legacy.Snapshot().Custom {
			if _, err = tx.ExecContext(ctx, `INSERT INTO chat_filter_terms(normalized_word,word,created_at,created_by) VALUES(?,?,?,?)`, chatFilterKey(word), word, now, "migration:legacy-json"); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO chat_filter_state(id,revision,migrated_at,legacy_path) VALUES(1,1,?,?)`, now, legacyPath); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	_, next, err := readChatFilterTx(ctx, tx)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	filter.Publish(next)
	store.chatFilter = filter
	return nil
}

func readChatFilterTx(ctx context.Context, tx *sql.Tx) (snapshot ChatFilterSnapshot, next *chatfilter.Filter, err error) {
	if err = tx.QueryRowContext(ctx, `SELECT revision FROM chat_filter_state WHERE id=1`).Scan(&snapshot.Revision); errors.Is(err, sql.ErrNoRows) {
		return snapshot, nil, ErrChatFilterUninitialized
	} else if err != nil {
		return snapshot, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT word,created_at,created_by FROM chat_filter_terms ORDER BY rowid`)
	if err != nil {
		return snapshot, nil, err
	}
	var words []string
	entries := []ChatFilterTerm{}
	for rows.Next() {
		var entry ChatFilterTerm
		if err = rows.Scan(&entry.Word, &entry.CreatedAt, &entry.CreatedBy); err != nil {
			rows.Close()
			return snapshot, nil, err
		}
		entries = append(entries, entry)
		words = append(words, entry.Word)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return snapshot, nil, err
	}
	next, err = chatfilter.New(chatfilter.Dictionary{Custom: words})
	if err != nil {
		return snapshot, nil, err
	}
	snapshot.Dictionary = next.Snapshot()
	snapshot.Storage = "sqlite"
	snapshot.Entries = []ChatFilterTerm{}
	custom := make(map[string]bool, len(snapshot.Custom))
	for _, word := range snapshot.Custom {
		custom[chatFilterKey(word)] = true
	}
	// A future built-in vocabulary can absorb custom words without showing
	// duplicate fixed entries as editable terms.
	for _, entry := range entries {
		if custom[chatFilterKey(entry.Word)] {
			snapshot.Entries = append(snapshot.Entries, entry)
		}
	}
	return snapshot, next, nil
}

func (store *PlayerStore) ChatFilterSnapshot(ctx context.Context) (snapshot ChatFilterSnapshot, err error) {
	store.chatFilterMu.Lock()
	defer store.chatFilterMu.Unlock()
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot, err
	}
	defer tx.Rollback()
	snapshot, _, err = readChatFilterTx(ctx, tx)
	if err != nil {
		return snapshot, err
	}
	return snapshot, tx.Commit()
}

// ChangeChatFilter is incremental: additions read the latest DB set, while
// deletion requires the version displayed by the operator. No full-list PUT.
func (store *PlayerStore) ChangeChatFilter(ctx context.Context, remove bool, words []string, revision *uint64, actor string) (result ChatFilterChange, err error) {
	store.chatFilterMu.Lock()
	defer store.chatFilterMu.Unlock()
	if len(words) == 0 || len(words) > 5000 {
		return result, fmt.Errorf("%w: 每次请提交 1～5000 个词条", chatfilter.ErrInvalidDictionary)
	}
	input, err := chatfilter.New(chatfilter.Dictionary{Custom: words})
	if err != nil {
		return result, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	before, _, err := readChatFilterTx(ctx, tx)
	if err != nil {
		return result, err
	}
	if remove && (revision == nil || *revision != before.Revision) {
		return result, ErrChatFilterRevision
	}
	candidate := append([]string{}, before.Custom...)
	if remove {
		keys := map[string]bool{}
		for _, word := range input.Snapshot().Custom {
			keys[chatFilterKey(word)] = true
		}
		candidate = []string{}
		for _, word := range before.Custom {
			if !keys[chatFilterKey(word)] {
				candidate = append(candidate, word)
			}
		}
	} else {
		candidate = append(candidate, input.Snapshot().Custom...)
	}
	next, err := chatfilter.New(chatfilter.Dictionary{Custom: candidate})
	if err != nil {
		return result, err
	}
	oldKeys, newKeys := map[string]bool{}, map[string]bool{}
	for _, word := range before.Custom {
		oldKeys[chatFilterKey(word)] = true
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, word := range next.Snapshot().Custom {
		key := chatFilterKey(word)
		newKeys[key] = true
		if !oldKeys[key] {
			if _, err = tx.ExecContext(ctx, `INSERT INTO chat_filter_terms(normalized_word,word,created_at,created_by) VALUES(?,?,?,?)`, key, word, now, actor); err != nil {
				return result, err
			}
			result.Added++
		}
	}
	for key := range oldKeys {
		if !newKeys[key] {
			if _, err = tx.ExecContext(ctx, `DELETE FROM chat_filter_terms WHERE normalized_word=?`, key); err != nil {
				return result, err
			}
			result.Removed++
		}
	}
	if result.Added+result.Removed > 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE chat_filter_state SET revision=revision+1 WHERE id=1`); err != nil {
			return result, err
		}
	}
	result.ChatFilterSnapshot, _, err = readChatFilterTx(ctx, tx)
	if err != nil {
		return result, err
	}
	result.Skipped = len(words) - result.Added - result.Removed
	if err = tx.Commit(); err != nil {
		return result, err
	}
	store.chatFilter.Publish(next)
	return result, nil
}
