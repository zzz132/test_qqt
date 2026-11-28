// qqt-inspection-collector is an independent HTTPS receiver for the bounded
// inspection-failure events described by internal/inspectionreport. It runs on
// its own port and process, is never started by the game, and has no control,
// query or log-browsing endpoint. A stored report is anonymous diagnostics; it
// is not evidence of cheating and must never be used as an automatic penalty.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"qqtang/internal/inspectionreport"
)

const collectorVersion = "inspection-collector-20261117"

// Hard storage bounds: at most 4096 stored reports of at most 8 KiB (32 MiB)
// and nothing older than seven days. Pruning runs at most once a minute and
// whenever the store approaches its limit. When the store is full the
// collector refuses the report instead of acknowledging it, so the client keeps
// it queued and the evidence is not silently lost.
const (
	maxStoredEvents = 4096
	storedEventTTL  = 7 * 24 * time.Hour
	pruneInterval   = time.Minute
)

var errStoreFull = errors.New("inspection report store full")

type config struct {
	dataRoot  string
	logger    *log.Logger
	limits    limits
	store     *eventStore
	now       func() time.Time
	logWriter io.Closer
}

type limits struct {
	perIP          rateLimiter
	perInstall     rateLimiter
	global         rateLimiter
	ipMaximum      int
	installMaximum int
	globalMaximum  int
}

func main() {
	listen := flag.String("listen", "0.0.0.0:18118", "HTTPS listen address for the diagnostic receiver")
	cert := flag.String("cert", "", "TLS certificate chain (PEM)")
	key := flag.String("key", "", "TLS private key (PEM)")
	dataRoot := flag.String("data-root", "", "directory for persisted reports and bounded logs")
	flag.Parse()
	if *cert == "" || *key == "" || *dataRoot == "" {
		log.Print("collector requires -cert, -key and -data-root")
		os.Exit(2)
	}
	if err := os.MkdirAll(*dataRoot, 0o700); err != nil {
		log.Printf("collector data root: %v", err)
		os.Exit(2)
	}
	writer, err := newRotatingWriter(filepath.Join(*dataRoot, "collector.log"), 8<<20, 4)
	if err != nil {
		log.Printf("collector log: %v", err)
		os.Exit(2)
	}
	defer writer.Close()
	logger := log.New(writer, "", log.LstdFlags|log.LUTC)
	cfg, err := newConfig(*dataRoot, logger, writer)
	if err != nil {
		logger.Printf("collector store: %v", err)
		os.Exit(2)
	}
	server := &http.Server{
		Handler:           newMux(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8 << 10,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		ErrorLog:          log.New(writer, "http ", log.LstdFlags|log.LUTC),
	}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		logger.Printf("collector listen: %v", err)
		os.Exit(2)
	}
	limited := &limitedListener{Listener: listener, slots: make(chan struct{}, 64)}
	logger.Printf("collector listening addr=%s version=%s", *listen, collectorVersion)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if err := server.ServeTLS(limited, *cert, *key); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Printf("collector stopped: %v", err)
		os.Exit(1)
	}
}

func newConfig(dataRoot string, logger *log.Logger, writer io.Closer) (*config, error) {
	events := filepath.Join(dataRoot, "events")
	if err := os.MkdirAll(events, 0o700); err != nil {
		return nil, err
	}
	return &config{
		dataRoot:  dataRoot,
		logger:    logger,
		store:     &eventStore{dir: events, limit: maxStoredEvents, ttl: storedEventTTL, now: time.Now},
		now:       time.Now,
		logWriter: writer,
		limits: limits{
			perIP:          newRateLimiter(4096),
			perInstall:     newRateLimiter(4096),
			global:         newRateLimiter(1),
			ipMaximum:      30,
			installMaximum: 20,
			globalMaximum:  240,
		},
	}, nil
}

func newMux(cfg *config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", cfg.handleHealth)
	mux.HandleFunc("/v1/inspection-reports", cfg.handleReport)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]any{"accepted": false})
	})
	return mux
}

func (c *config) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"accepted": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"health": "ok", "version": collectorVersion})
}

func (c *config) handleReport(w http.ResponseWriter, r *http.Request) {
	started := c.now()
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		c.logger.Printf("request method=%s status=405 bytes=0", r.Method)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"accepted": false})
		return
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if contentType != "application/json" {
		c.logger.Printf("request method=POST status=415 bytes=0")
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"accepted": false})
		return
	}
	ip := clientIP(r)
	if !c.limits.perIP.allow(ip, c.limits.ipMaximum, c.now()) || !c.limits.global.allow("global", c.limits.globalMaximum, c.now()) {
		c.logger.Printf("request ip_rate_limited status=429 bytes=0")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"accepted": false})
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, inspectionreport.MaxEventBytes))
	if err != nil {
		c.logger.Printf("request method=POST status=413 bytes=0")
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"accepted": false})
		return
	}
	var event inspectionreport.Event
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil {
		c.logger.Printf("request method=POST status=400 reason=decode bytes=%d", len(body))
		writeJSON(w, http.StatusBadRequest, map[string]any{"accepted": false})
		return
	}
	if err := decoder.Decode(new(struct{})); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"accepted": false})
		return
	}
	if err := inspectionreport.Validate(event); err != nil {
		c.logger.Printf("request method=POST status=400 reason=schema bytes=%d", len(body))
		writeJSON(w, http.StatusBadRequest, map[string]any{"accepted": false})
		return
	}
	if !c.limits.perInstall.allow(event.InstallationID, c.limits.installMaximum, c.now()) {
		c.logger.Printf("request install_rate_limited status=429 bytes=%d", len(body))
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"accepted": false})
		return
	}
	if err := c.store.save(event); err != nil {
		if errors.Is(err, errStoreFull) {
			c.logger.Printf("request method=POST status=503 reason=store_full bytes=%d", len(body))
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"accepted": false})
			return
		}
		c.logger.Printf("request method=POST status=500 reason=persist bytes=%d", len(body))
		writeJSON(w, http.StatusInternalServerError, map[string]any{"accepted": false})
		return
	}
	c.logger.Printf("request method=POST status=200 stage=%s bytes=%d elapsed_ms=%d", event.Stage, len(body), c.now().Sub(started).Milliseconds())
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "event_id": event.EventID})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "invalid"
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// eventStore persists one bounded file per acknowledged event. Re-posting the
// same event id is idempotent and still acknowledged; nothing is acknowledged
// before the file is flushed and renamed.
type eventStore struct {
	dir       string
	limit     int
	ttl       time.Duration
	now       func() time.Time
	lastPrune time.Time
	mu        sync.Mutex
}

func (s *eventStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// pruneLocked removes expired reports and abandoned temporary files, then
// enforces the file-count bound. It runs at most once a minute unless the store
// is close to its limit.
func (s *eventStore) pruneLocked(now time.Time, force bool) error {
	if !force && !s.lastPrune.IsZero() && now.Sub(s.lastPrune) < pruneInterval {
		return nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	count := 0
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		if entry.IsDir() {
			continue
		}
		if info.ModTime().Before(now.Add(-s.ttl)) || (strings.HasPrefix(entry.Name(), ".event-") && info.ModTime().Before(now.Add(-time.Hour))) {
			_ = os.Remove(filepath.Join(s.dir, entry.Name()))
			continue
		}
		if strings.HasSuffix(entry.Name(), ".json") {
			count++
		}
	}
	s.lastPrune = now
	if count >= s.limit {
		return errStoreFull
	}
	return nil
}

func (s *eventStore) save(event inspectionreport.Event) error {
	data, err := inspectionreport.Encode(event)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	name := filepath.Join(s.dir, inspectionreport.SanitizeCode(event.EventID, "")+".json")
	if _, err := os.Stat(name); err == nil {
		// Idempotent duplicate: the evidence already exists on disk.
		return nil
	}
	// Near the limit the prune runs immediately so expired reports are
	// reclaimed before refusing new evidence.
	if err := s.pruneLocked(now, true); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(s.dir, ".event-*")
	if err != nil {
		return err
	}
	tempName := temporary.Name()
	defer os.Remove(tempName)
	if _, err = temporary.Write(append(data, '\n')); err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tempName, name); err != nil {
		return err
	}
	return nil
}

// rateLimiter is a bounded sliding-window counter. Keys are IP addresses and
// installation ids only; entries are pruned and capped so state cannot grow
// without limit.
type rateLimiter struct {
	mu      sync.Mutex
	maximum int
	buckets map[string]*bucket
}

type bucket struct {
	start time.Time
	count int
}

func newRateLimiter(maximum int) rateLimiter {
	return rateLimiter{maximum: maximum, buckets: make(map[string]*bucket)}
}

func (l *rateLimiter) allow(key string, maximum int, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry, ok := l.buckets[key]; ok && now.Sub(entry.start) < time.Minute {
		if entry.count >= maximum {
			return false
		}
		entry.count++
		return true
	}
	// Bound the table strictly: prune expired buckets, then evict until a
	// slot is free before inserting the new key.
	if len(l.buckets) >= l.maximumCount() {
		cutoff := now.Add(-time.Minute)
		for candidate, entry := range l.buckets {
			if entry.start.Before(cutoff) {
				delete(l.buckets, candidate)
			}
		}
		for len(l.buckets) >= l.maximumCount() {
			for candidate := range l.buckets {
				delete(l.buckets, candidate)
				break
			}
		}
	}
	l.buckets[key] = &bucket{start: now, count: 1}
	return true
}

func (l *rateLimiter) maximumCount() int {
	if l.maximum <= 0 {
		return 1
	}
	return l.maximum
}

// rotatingWriter bounds collector logging to 4 files of at most 8 MiB. Callers
// log only metadata, never request bodies.
type rotatingWriter struct {
	path    string
	max     int64
	backups int
	mu      sync.Mutex
	file    *os.File
	size    int64
}

func newRotatingWriter(path string, max int64, backups int) (*rotatingWriter, error) {
	writer := &rotatingWriter{path: path, max: max, backups: backups}
	if err := writer.open(); err != nil {
		return nil, err
	}
	return writer, nil
}

func (w *rotatingWriter) open() error {
	if err := os.MkdirAll(filepath.Dir(w.path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	w.file, w.size = file, info.Size()
	return nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size+int64(len(p)) > w.max {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// rotate reports failure instead of leaving a nil file behind: a logging write
// must never panic the collector.
func (w *rotatingWriter) rotate() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	for index := w.backups - 1; index >= 1; index-- {
		_ = os.Remove(w.path + "." + itoa(index+1))
		_ = os.Rename(w.path+"."+itoa(index), w.path+"."+itoa(index+1))
	}
	renameErr := os.Rename(w.path, w.path+".1")
	if renameErr != nil && !errors.Is(renameErr, os.ErrNotExist) {
		// Keep the writer usable for later writes, but surface the failure.
		if err := w.open(); err != nil {
			return err
		}
		return renameErr
	}
	return w.open()
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[index:])
}

// limitedListener caps concurrent connections so a single client cannot
// exhaust the collector.
type limitedListener struct {
	net.Listener
	slots chan struct{}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}
	connection, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: connection, release: func() { <-l.slots }}, nil
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
