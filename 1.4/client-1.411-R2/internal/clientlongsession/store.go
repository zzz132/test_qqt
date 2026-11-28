package clientlongsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const maxRecordBytes = 24 << 10
const logSegmentBytes = 6 << 20
const logSegmentCount = 4

// Store owns a newly-created session directory. Rotation removes only its own
// exact numbered files. Four 6MiB segments plus metadata and <=4MiB UI input
// leave room below the 32MiB session budget.
type Store struct {
	Dir                              string
	file                             *os.File
	segment, size, maxSegment, count int
	Written, Removed                 int64
}

func NewStore(dir string, now time.Time) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{Dir: dir, maxSegment: logSegmentBytes, count: logSegmentCount}
	return s, s.rotate()
}

func (s *Store) rotate() error {
	if s.file != nil {
		if err := s.file.Close(); err != nil {
			return err
		}
	}
	index := s.segment % s.count
	name := filepath.Join(s.Dir, fmt.Sprintf("trace-%d.jsonl", index))
	if fi, err := os.Lstat(name); err == nil {
		if !fi.Mode().IsRegular() {
			return errors.New("unexpected non-regular diagnostic log")
		}
		if err = os.Remove(name); err != nil {
			return err
		}
		s.Removed += fi.Size()
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	s.file = f
	s.size = 0
	s.segment++
	return nil
}

func (s *Store) Write(record Record) error {
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(b)+1 > maxRecordBytes {
		return errors.New("record exceeds diagnostic size bound")
	}
	b = append(b, '\n')
	if s.size+len(b) > s.maxSegment {
		if err = s.rotate(); err != nil {
			return err
		}
	}
	n, err := s.file.Write(b)
	s.size += n
	s.Written += int64(n)
	return err
}

func (s *Store) Metadata(name string, value any) error {
	if name != "session.json" && name != "summary.json" {
		return errors.New("invalid metadata file")
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > 512<<10 {
		return errors.New("metadata exceeds diagnostic size bound")
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	ce := f.Close()
	if err != nil {
		return err
	}
	return ce
}

func (s *Store) Close() error {
	if s.file != nil {
		return s.file.Close()
	}
	return nil
}
