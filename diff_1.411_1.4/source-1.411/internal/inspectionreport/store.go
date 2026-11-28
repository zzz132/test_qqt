package inspectionreport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// The local queue is tiny and bounded: 32 events of at most 8 KiB.
	MaxQueued = 32
	// Backups are a corruption/legacy safety net, never a growing log.
	MaxBackups    = 3
	MaxStoreBytes = 2 << 20
	// A repeated equivalent failure is recorded once per window.
	DedupeWindow = 10 * time.Minute
	// The local failure journal is an independent NDJSON history: it is never
	// shortened by an acknowledgement, so the reason a check failed stays
	// inspectable on this machine. 3 rotated copies of 2 MiB.
	journalBytes   = 2 << 20
	journalBackups = 3
	// Events older than this are dropped instead of uploaded.
	EventExpiry = 7 * 24 * time.Hour
	MaxDedupe   = 256
	// Every local read is bounded; the queue can never exceed this size.
	maxQueueBytes      = MaxQueued*MaxEventBytes + 1024
	maxDedupeBytes     = 64 << 10
	maxInstallationLen = 128
	// A stale lock is reclaimed after this long so a killed process cannot
	// block every future flush.
	lockStale = 30 * time.Second
)

// Store is the on-disk queue plus the persistent dedupe index. It lives only
// inside the installation directory and performs no network or broad scans.
type Store struct {
	dir  string
	now  func() time.Time
	mu   sync.Mutex
	lock *os.File
}

func hashHex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// Open prepares <root>/runtime/inspection-report without creating anything
// outside the installation directory. Existing reparse points (junctions or
// symlinks) are refused so a redirected path can never upload external files.
func Open(root string) (*Store, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("empty root")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	for _, existing := range []string{filepath.Join(absolute, "runtime"), filepath.Join(absolute, "runtime", "inspection-report")} {
		if err := rejectReparsePoint(existing); err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(absolute, "runtime", "inspection-report")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := rejectReparsePoint(dir); err != nil {
		return nil, err
	}
	return &Store{dir: dir, now: time.Now}, nil
}

// rejectReparsePoint refuses paths that are symlinks or Windows reparse
// points. A missing path is fine: nothing has been created yet.
func rejectReparsePoint(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if isReparsePoint(info) {
		return errors.New("inspection store path is a reparse point")
	}
	return nil
}

// readLimited reads at most maximum+1 bytes so no unbounded file is ever
// loaded into memory.
func readLimited(path string, maximum int64) ([]byte, error) {
	if err := rejectReparsePoint(path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maximum {
		return nil, errors.New("inspection store file too large")
	}
	return data, nil
}

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// InstallationID returns the random identifier of this installation. It is
// created once inside the installation directory and never derives from a
// machine, account or network identity.
func (s *Store) InstallationID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Several guard/probe processes can report the first failure together.
	// Use the same cross-process lock as queue updates when creating the id.
	unlock, err := s.lockStore()
	if err != nil {
		return "", err
	}
	defer unlock()
	return s.installationIDLocked()
}

func (s *Store) installationIDLocked() (string, error) {
	path := s.path("installation-id")
	if data, err := readLimited(path, maxInstallationLen); err == nil {
		value := strings.TrimSpace(string(data))
		if hexPattern.MatchString(value) {
			return value, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	value, err := NewInstallationID()
	if err != nil {
		return "", err
	}
	if err := writeAtomic(path, []byte(value+"\n")); err != nil {
		return "", err
	}
	return value, nil
}

func (s *Store) lockStore() (func(), error) {
	path := s.path("store.lock")
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = file.WriteString(itoa(s.clock().Unix()))
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil && s.clock().Sub(info.ModTime()) > lockStale {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("store busy")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type dedupeEntry struct {
	Key     string `json:"key"`
	EventID string `json:"event_id"`
	First   string `json:"first_utc"`
}

type dedupeState struct {
	Schema int           `json:"schema"`
	Items  []dedupeEntry `json:"items"`
}

func (s *Store) loadDedupe() dedupeState {
	var state dedupeState
	data, err := readLimited(s.path("state.json"), maxDedupeBytes)
	if err == nil && json.Unmarshal(data, &state) == nil && state.Schema == 1 {
		return state
	}
	return dedupeState{Schema: 1}
}

func (s *Store) saveDedupe(state dedupeState) error {
	cutoff := s.clock().Add(-EventExpiry)
	filtered := state.Items[:0]
	for _, item := range state.Items {
		first, err := time.Parse(time.RFC3339, item.First)
		if err != nil || first.Before(cutoff) {
			continue
		}
		filtered = append(filtered, item)
	}
	if len(filtered) > MaxDedupe {
		filtered = filtered[len(filtered)-MaxDedupe:]
	}
	state.Items = filtered
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeAtomic(s.path("state.json"), append(data, '\n'))
}

// Record adds one event to the bounded queue unless an equivalent failure was
// already recorded within DedupeWindow. The boolean reports whether the event
// was queued; errors never change the caller's inspection verdict.
func (s *Store) Record(event Event) (bool, error) {
	event = Normalize(event)
	if event.InstallationID == "" {
		installation, err := s.InstallationID()
		if err != nil {
			return false, err
		}
		event.InstallationID = installation
	}
	if _, err := Encode(event); err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := s.lockStore()
	if err != nil {
		return false, err
	}
	defer unlock()

	state := s.loadDedupe()
	key := Fingerprint(event)
	now := s.clock()
	for _, item := range state.Items {
		if item.Key != key {
			continue
		}
		first, parseErr := time.Parse(time.RFC3339, item.First)
		if parseErr == nil && now.Sub(first) < DedupeWindow {
			return false, nil
		}
	}
	// The journal keeps a durable local trace for every newly recorded
	// failure, even after the upload queue is acknowledged and cleared.
	if err := s.appendJournal(event); err != nil {
		return false, err
	}
	state.Items = append(state.Items, dedupeEntry{Key: key, EventID: event.EventID, First: now.UTC().Format(time.RFC3339)})

	pending, err := s.loadQueue()
	if err != nil {
		return false, err
	}
	pending = append(pending, event)
	if len(pending) > MaxQueued {
		pending = pending[len(pending)-MaxQueued:]
	}
	if err := s.saveQueue(pending); err != nil {
		return false, err
	}
	if err := s.saveDedupe(state); err != nil {
		return false, err
	}
	return true, nil
}

// Pending returns the validated, unexpired queue in insertion order.
func (s *Store) Pending() ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadQueue()
}

func (s *Store) loadQueue() ([]Event, error) {
	data, err := readLimited(s.path("queue.jsonl"), maxQueueBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cutoff := s.clock().Add(-EventExpiry)
	entries := make([]Event, 0, MaxQueued)
	seen := make(map[string]struct{}, MaxQueued)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > MaxEventBytes {
			continue
		}
		var event Event
		if json.Unmarshal([]byte(line), &event) != nil || Validate(event) != nil {
			continue
		}
		if _, duplicate := seen[event.EventID]; duplicate {
			continue
		}
		stamp, err := time.Parse(time.RFC3339, event.UTC)
		if err != nil || stamp.Before(cutoff) {
			continue
		}
		seen[event.EventID] = struct{}{}
		entries = append(entries, event)
	}
	if len(entries) > MaxQueued {
		entries = entries[len(entries)-MaxQueued:]
	}
	return entries, nil
}

func (s *Store) saveQueue(entries []Event) error {
	var builder strings.Builder
	for _, entry := range entries {
		data, err := Encode(entry)
		if err != nil {
			continue
		}
		builder.Write(data)
		builder.WriteByte('\n')
	}
	return writeAtomic(s.path("queue.jsonl"), []byte(builder.String()))
}

// Ack removes successfully uploaded events and keeps the rest for a later
// start. It is only called after the receiver acknowledged the exact event id.
func (s *Store) Ack(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	drop := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		drop[id] = struct{}{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := s.lockStore()
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := s.loadQueue()
	if err != nil {
		return err
	}
	kept := entries[:0]
	for _, entry := range entries {
		if _, ok := drop[entry.EventID]; ok {
			continue
		}
		kept = append(kept, entry)
	}
	return s.saveQueue(kept)
}

func writeAtomic(path string, data []byte) error {
	if err := rejectReparsePoint(path); err != nil {
		return err
	}
	if err := rotateIfOversized(path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".inspection-*")
	if err != nil {
		return err
	}
	name := temporary.Name()
	defer os.Remove(name)
	if _, err = temporary.Write(data); err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(path)
		return os.Rename(name, path)
	}
	return nil
}

// appendJournal writes one NDJSON line to the bounded local history. Only
// newly recorded (non-deduplicated) events reach the journal.
func (s *Store) appendJournal(event Event) error {
	data, err := Encode(event)
	if err != nil {
		return err
	}
	line := append(data, byte(10))
	path := s.path("journal.ndjson")
	if err := rejectReparsePoint(path); err != nil {
		return err
	}
	if info, statErr := os.Lstat(path); statErr == nil && info.Size()+int64(len(line)) > journalBytes {
		rotateBounded(path, journalBackups)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err = file.Write(line); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// rotateBounded shifts path -> path.1 -> ... keeping at most backups copies.
func rotateBounded(path string, backups int) {
	_ = os.Remove(path + "." + itoa(int64(backups)))
	for index := backups - 1; index >= 1; index-- {
		from := path + "." + itoa(int64(index))
		to := path + "." + itoa(int64(index+1))
		if _, err := os.Lstat(from); err == nil {
			_ = os.Rename(from, to)
		}
	}
	_ = os.Rename(path, path+".1")
}

// rotateIfOversized keeps at most MaxBackups copies of MaxStoreBytes each.
func rotateIfOversized(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() <= MaxStoreBytes {
		return nil
	}
	_ = os.Remove(path + "." + itoa(int64(MaxBackups)))
	for index := MaxBackups - 1; index >= 1; index-- {
		from := path + "." + itoa(int64(index))
		to := path + "." + itoa(int64(index+1))
		if _, statErr := os.Stat(from); statErr == nil {
			_ = os.Rename(from, to)
		}
	}
	return os.Rename(path, path+".1")
}
