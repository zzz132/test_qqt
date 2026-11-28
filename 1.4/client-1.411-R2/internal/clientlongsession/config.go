// Package clientlongsession implements an opt-in, bounded, read-only observer.
// It never starts a client, sends game traffic, requests a dump, or changes GC.
package clientlongsession

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	MaxSessionBytes  = 32 << 20
	MaxInternalBytes = 4 << 20
	MaxProcesses     = 16
	MaxIdentities    = 16
	ReadAccess       = uint32(0x0400 | 0x0010) // QUERY_INFORMATION | VM_READ only.
)

type Config struct {
	Root, Output              string
	Duration, Interval        time.Duration
	NativeCounter             bool
	InternalDir, SessionToken string
	MarkFile, StopFile        string
	Executable                string // Resolved exact target, populated by Validate.
}

func (c *Config) Validate() error {
	if c.Root == "" {
		return errors.New("--root must explicitly name the client installation")
	}
	if c.Duration == 0 {
		c.Duration = 4 * time.Hour
	}
	if c.Interval == 0 {
		c.Interval = 5 * time.Second
	}
	if c.Duration <= 0 || c.Duration > 12*time.Hour {
		return errors.New("duration must be positive and at most 12h")
	}
	if c.Interval < 5*time.Second || c.Interval > time.Minute {
		return errors.New("interval must be between 5s and 1m")
	}
	root, err := canonical(c.Root)
	if err != nil {
		return fmt.Errorf("root: %w", err)
	}
	c.Root = root
	c.Executable, err = canonical(filepath.Join(root, "runtime", "client-patched", "Client.exe"))
	if err != nil {
		return fmt.Errorf("exact runtime/client-patched/Client.exe must exist: %w", err)
	}
	if fi, err := os.Stat(c.Executable); err != nil || !fi.Mode().IsRegular() {
		return errors.New("client target must be a regular file")
	}
	if c.Output == "" {
		c.Output = filepath.Join(root, "诊断工具", "长局记录", "session-"+time.Now().UTC().Format("20060102T150405.000000000Z"))
	}
	c.Output, err = canonicalFuture(c.Output)
	if err != nil {
		return fmt.Errorf("output: %w", err)
	}
	protected := filepath.Dir(c.Executable)
	if within(protected, c.Output) {
		return errors.New("diagnostic output must be outside runtime/client-patched")
	}
	if own, err := os.Executable(); err == nil {
		if own, err = canonical(own); err == nil && within(protected, own) {
			return errors.New("put the observer EXE outside runtime/client-patched")
		}
	}
	if c.InternalDir != "" || c.SessionToken != "" {
		if c.InternalDir == "" || !validToken(c.SessionToken) {
			return errors.New("internal-dir and a 32-character hexadecimal session-token are required together")
		}
		c.InternalDir, err = canonicalFuture(c.InternalDir)
		if err != nil {
			return fmt.Errorf("internal-dir: %w", err)
		}
		if within(protected, c.InternalDir) {
			return errors.New("internal-dir must be outside runtime/client-patched")
		}
		if !within(c.Output, c.InternalDir) {
			return errors.New("internal-dir must be inside this new session directory")
		}
	}
	if c.MarkFile == "" {
		c.MarkFile = filepath.Join(c.Output, "mark.flag")
	}
	if c.StopFile == "" {
		c.StopFile = filepath.Join(c.Output, "stop.flag")
	}
	return nil
}

func validToken(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func canonical(s string) (string, error) {
	a, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	a, err = filepath.EvalSymlinks(a)
	if err != nil {
		return "", err
	}
	return filepath.Clean(a), nil
}

// Resolve even not-yet-created output components against existing junctions.
func canonicalFuture(s string) (string, error) {
	a, err := filepath.Abs(s)
	if err != nil {
		return "", err
	}
	var suffix []string
	for {
		if _, err = os.Lstat(a); err == nil {
			break
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(a)
		if parent == a {
			return "", err
		}
		suffix = append(suffix, filepath.Base(a))
		a = parent
	}
	a, err = canonical(a)
	if err != nil {
		return "", err
	}
	for i := len(suffix) - 1; i >= 0; i-- {
		a = filepath.Join(a, suffix[i])
	}
	return a, nil
}

func within(root, path string) bool {
	r, p := strings.ToLower(filepath.Clean(root)), strings.ToLower(filepath.Clean(path))
	return r == p || strings.HasPrefix(p, r+string(os.PathSeparator))
}

func matchesExecutable(expected, actual string) bool {
	p, err := canonical(actual)
	return err == nil && strings.EqualFold(expected, p)
}
