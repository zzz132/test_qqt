package disconnectdiag

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrBudget is returned when the next record would exceed the session's log
// budget. The caller must end observation explicitly, not silently drop data.
var ErrBudget = errors.New("诊断记录容量已达上限")

// Store owns exactly one new session directory beneath the verified install
// root. It only creates its own four files and never removes or overwrites
// anything that existed before the session.
type Store struct {
	root      *os.Root
	outputRel string
	outputAbs string
	events    *os.File
	budget    int64
	logCap    int64
	written   int64
}

func openStore(cfg *Config, now time.Time) (*Store, error) {
	if cfg.root == nil {
		return nil, errors.New("store: install root is not open")
	}
	if _, err := cfg.root.Lstat(cfg.OutputRel); err == nil {
		return nil, errors.New("输出目录已存在，拒绝覆盖")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	parent := filepath.Dir(cfg.OutputRel)
	if parent != "." && parent != "" {
		if err := cfg.root.MkdirAll(parent, 0700); err != nil {
			return nil, fmt.Errorf("创建输出父目录: %w", err)
		}
	}
	if err := cfg.root.Mkdir(cfg.OutputRel, 0700); err != nil {
		return nil, fmt.Errorf("创建输出目录: %w", err)
	}
	dir, err := cfg.root.Open(cfg.OutputRel)
	if err != nil {
		return nil, err
	}
	final, ok := finalPathOfFile(dir)
	_ = dir.Close()
	if !ok || !stringsEqualFoldPath(final, cfg.Output) {
		return nil, errors.New("输出目录句柄最终路径与预期不一致")
	}
	reserve := cfg.BudgetBytes / 8
	if reserve < 8<<10 {
		reserve = 8 << 10
	}
	if reserve > 256<<10 {
		reserve = 256 << 10
	}
	if reserve > cfg.BudgetBytes/2 {
		reserve = cfg.BudgetBytes / 2
	}
	s := &Store{root: cfg.root, outputRel: cfg.OutputRel, outputAbs: cfg.Output, budget: cfg.BudgetBytes, logCap: cfg.BudgetBytes - reserve}
	f, err := s.create("events.jsonl", 0)
	if err != nil {
		return nil, err
	}
	s.events = f
	return s, nil
}

func (s *Store) create(name string, mode os.FileMode) (*os.File, error) {
	if !validStoreName(name) {
		return nil, errors.New("invalid diagnostic file name")
	}
	f, err := s.root.OpenFile(filepath.Join(s.outputRel, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return nil, err
	}
	final, ok := finalPathOfFile(f)
	if !ok || !within(s.outputAbs, final) {
		_ = f.Close()
		return nil, errors.New("诊断文件句柄逃逸自有输出目录")
	}
	return f, nil
}

func validStoreName(name string) bool {
	switch name {
	case "events.jsonl", "session.json", "summary.json", "摘要.txt":
		return true
	}
	return false
}

// Event appends one JSON line. It returns ErrBudget before writing a record
// that would exceed the log portion of the disk budget.
func (s *Store) Event(record Record) error {
	if s.events == nil {
		return errors.New("diagnostic event log is closed")
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if s.written+int64(len(data)) > s.logCap {
		return ErrBudget
	}
	n, err := s.events.Write(data)
	s.written += int64(n)
	return err
}

func (s *Store) WriteJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFile(name, append(data, '\n'))
}

func (s *Store) WriteText(name, text string) error {
	return s.writeFile(name, []byte(text))
}

func (s *Store) writeFile(name string, data []byte) error {
	if s.written+int64(len(data)) > s.budget {
		return ErrBudget
	}
	f, err := s.create(name, 0600)
	if err != nil {
		return err
	}
	n, err := f.Write(data)
	if err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	s.written += int64(n)
	return nil
}

func (s *Store) Written() int64 { return s.written }

func (s *Store) Close() error {
	if s.events == nil {
		return nil
	}
	err := s.events.Close()
	s.events = nil
	return err
}

func (s *Store) nowUTC(now time.Time) string { return now.UTC().Format(time.RFC3339Nano) }

func stringsEqualFoldPath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb))
}
