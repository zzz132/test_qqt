package capture

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
)

var ErrLimitReached = errors.New("capture size limit reached")

type Writer struct {
	mu     sync.Mutex
	file   *os.File
	buffer *bufio.Writer
	bytes  int64
	limit  int64
}

func Open(path string) (*Writer, error) {
	return OpenLimited(path, 0)
}

// OpenLimited preserves at most maxBytes of capture data in this file. A zero
// limit retains the original unlimited behavior for explicit test captures.
func OpenLimited(path string, maxBytes int64) (*Writer, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open capture %s: %w", path, err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("stat capture %s: %w", path, err)
	}
	return &Writer{file: file, buffer: bufio.NewWriter(file), bytes: info.Size(), limit: maxBytes}, nil
}

func (w *Writer) Write(record Record) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return fmt.Errorf("capture writer is closed")
	}
	if w.limit > 0 && w.bytes >= w.limit {
		return ErrLimitReached
	}
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode capture: %w", err)
	}
	if w.limit > 0 && w.bytes+int64(len(data))+1 > w.limit {
		return ErrLimitReached
	}
	if _, err := w.buffer.Write(data); err != nil {
		return fmt.Errorf("write capture: %w", err)
	}
	if err := w.buffer.WriteByte('\n'); err != nil {
		return fmt.Errorf("write capture newline: %w", err)
	}
	if err := w.buffer.Flush(); err != nil {
		return fmt.Errorf("flush capture: %w", err)
	}
	w.bytes += int64(len(data)) + 1
	return nil
}

func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	flushErr := w.buffer.Flush()
	closeErr := w.file.Close()
	w.file = nil
	if flushErr != nil {
		return flushErr
	}
	return closeErr
}
