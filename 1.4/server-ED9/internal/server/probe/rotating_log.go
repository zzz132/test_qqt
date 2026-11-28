package probe

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// rotatingLogFile batches disk writes without delaying diagnostics indefinitely.
// The active file and backups have a fixed ceiling, including buffered bytes.
type rotatingLogFile struct {
	mu             sync.Mutex
	path           string
	file           *os.File
	buffer         *bufio.Writer
	size           int64
	maxSize        int64
	backups        int
	stop           chan struct{}
	flushErr       error
	closed         bool
	retryAt        time.Time
	rotating       bool
	rotationStep   int
	repairTail     bool
	diagnostics    io.Writer
	lastDiagnostic time.Time
}

func openRotatingLogFile(path string, maxSize int64, backups int) (*rotatingLogFile, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	// Upgrades may start with a multi-gigabyte append-only log. Retain its
	// newest complete records rather than moving the whole file into a backup.
	if info.Size() > maxSize {
		if err := trimLogTail(file, info.Size(), maxSize); err != nil {
			file.Close()
			return nil, fmt.Errorf("trim oversized log: %w", err)
		}
	} else if err := truncatePartialLogRecord(file, info.Size()); err != nil {
		// A prior process may have stopped after writing only part of a row.
		file.Close()
		return nil, fmt.Errorf("repair startup log tail: %w", err)
	}
	info, err = file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		file.Close()
		return nil, err
	}
	writer := &rotatingLogFile{
		path: path, file: file, buffer: bufio.NewWriterSize(file, 64*1024),
		size: info.Size(), maxSize: maxSize, backups: backups, stop: make(chan struct{}), diagnostics: os.Stderr,
	}
	go writer.flushPeriodically()
	return writer, nil
}

func (w *rotatingLogFile) flushPeriodically() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-ticker.C:
			w.mu.Lock()
			if !w.closed && w.recoverLocked() == nil {
				if err := w.buffer.Flush(); err != nil {
					w.repairTail = true
					w.failLocked(err)
				}
			}
			w.mu.Unlock()
		}
	}
}

func trimLogTail(file *os.File, size, maxSize int64) error {
	// Scan the bounded tail in chunks so even a 1 GiB configured limit does
	// not require a 1 GiB allocation during startup.
	buffer := make([]byte, 32*1024)
	start := size - maxSize
	foundStart := false
	for offset := start; offset < size; {
		count := int(min(int64(len(buffer)), size-offset))
		if _, err := file.ReadAt(buffer[:count], offset); err != nil {
			return err
		}
		if index := bytes.IndexByte(buffer[:count], '\n'); index >= 0 {
			start = offset + int64(index) + 1
			foundStart = true
			break
		}
		offset += int64(count)
	}
	if !foundStart {
		start = size
	}
	end := start
	for offset := size; offset > start; {
		count := int(min(int64(len(buffer)), offset-start))
		offset -= int64(count)
		if _, err := file.ReadAt(buffer[:count], offset); err != nil {
			return err
		}
		if index := bytes.LastIndexByte(buffer[:count], '\n'); index >= 0 {
			end = offset + int64(index) + 1
			break
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.CopyN(file, io.NewSectionReader(file, start, end-start), end-start); err != nil {
		return err
	}
	if err := file.Truncate(end - start); err != nil {
		return err
	}
	return file.Sync()
}

func (w *rotatingLogFile) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if err := w.recoverLocked(); err != nil {
		return 0, err
	}
	if int64(len(data)) > w.maxSize {
		return 0, fmt.Errorf("log record exceeds %d-byte file limit", w.maxSize)
	}
	if w.size+int64(len(data)) > w.maxSize {
		if err := w.rotate(); err != nil {
			w.failLocked(err)
			return 0, err
		}
	}
	n, err := w.buffer.Write(data)
	w.size += int64(n)
	if err != nil {
		w.repairTail = true
		w.failLocked(err)
	}
	return n, err
}

func (w *rotatingLogFile) rotate() error {
	if err := w.buffer.Flush(); err != nil {
		w.repairTail = true
		return err
	}
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return err
	}
	w.rotating, w.rotationStep = true, w.backups
	return w.continueRotationLocked()
}

// Remember completed rename steps so retries do not repeatedly discard backups.
func (w *rotatingLogFile) continueRotationLocked() error {
	if w.rotationStep == w.backups {
		if err := os.Remove(fmt.Sprintf("%s.%d", w.path, w.backups)); err != nil && !os.IsNotExist(err) {
			return err
		}
		w.rotationStep--
	}
	for w.rotationStep >= 0 {
		index := w.rotationStep
		from := fmt.Sprintf("%s.%d", w.path, index)
		if index == 0 {
			from = w.path
		}
		to := fmt.Sprintf("%s.%d", w.path, index+1)
		if err := os.Rename(from, to); err != nil && !os.IsNotExist(err) {
			return err
		}
		w.rotationStep--
	}
	if err := w.reopenLocked(); err != nil {
		return err
	}
	w.rotating = false
	return nil
}

func (w *rotatingLogFile) reopenLocked() error {
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err == nil && w.repairTail {
		err = truncatePartialLogRecord(file, info.Size())
	}
	if err == nil {
		info, err = file.Stat()
	}
	if err == nil && info.Size() > w.maxSize {
		err = trimLogTail(file, info.Size(), w.maxSize)
	}
	if err == nil {
		info, err = file.Stat()
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekEnd)
	}
	if err != nil {
		file.Close()
		return err
	}
	w.file, w.size, w.repairTail = file, info.Size(), false
	w.buffer.Reset(file)
	return nil
}

// A failed buffered write may leave a partial last line. Keep all complete rows.
func truncatePartialLogRecord(file *os.File, size int64) error {
	buffer := make([]byte, 32*1024)
	for offset := size; offset > 0; {
		count := int(min(int64(len(buffer)), offset))
		offset -= int64(count)
		if _, err := file.ReadAt(buffer[:count], offset); err != nil {
			return err
		}
		if index := bytes.LastIndexByte(buffer[:count], '\n'); index >= 0 {
			end := offset + int64(index) + 1
			if end == size {
				return nil
			}
			return file.Truncate(end)
		}
	}
	return file.Truncate(0)
}

func (w *rotatingLogFile) diagnosticLocked(event string, err error) {
	if w.diagnostics == nil {
		return
	}
	entry := struct {
		Time  time.Time `json:"time"`
		Event string    `json:"event"`
		Path  string    `json:"path"`
		Error string    `json:"error_context,omitempty"`
	}{Time: time.Now().UTC(), Event: event, Path: w.path}
	if err != nil {
		entry.Error = err.Error()
	}
	_ = json.NewEncoder(w.diagnostics).Encode(entry)
}

func (w *rotatingLogFile) failLocked(err error) {
	w.flushErr, w.retryAt = err, time.Now().Add(time.Second)
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	// A failed flush may lose its uncommitted tail, as on process exit. Reset
	// bufio's sticky error so a later reopen can accept complete records again.
	w.buffer.Reset(io.Discard)
	if w.lastDiagnostic.IsZero() || time.Since(w.lastDiagnostic) >= 30*time.Second {
		w.lastDiagnostic = time.Now()
		w.diagnosticLocked("server_log_write_failed", err)
	}
}

func (w *rotatingLogFile) recoverLocked() error {
	if w.flushErr == nil {
		return nil
	}
	if time.Now().Before(w.retryAt) {
		return w.flushErr
	}
	var err error
	if w.rotating {
		err = w.continueRotationLocked()
	} else {
		err = w.reopenLocked()
	}
	if err != nil {
		w.failLocked(err)
		return err
	}
	w.flushErr = nil
	w.retryAt, w.lastDiagnostic = time.Time{}, time.Time{}
	w.diagnosticLocked("server_log_write_recovered", nil)
	return nil
}

func (w *rotatingLogFile) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.flushErr
	}
	w.closed = true
	close(w.stop)
	err := w.flushErr
	if w.file != nil {
		err = errors.Join(err, w.buffer.Flush(), w.file.Close())
	}
	w.file = nil
	w.flushErr = err
	return err
}
