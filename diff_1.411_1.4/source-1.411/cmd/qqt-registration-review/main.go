// qqt-registration-review is a sidecar, not a replacement game server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"qqtang/internal/registrationreview"
)

var version = "development"

func main() { os.Exit(run()) }

func run() int {
	flags := flag.NewFlagSet("qqt-registration-review", flag.ContinueOnError)
	configPath := flags.String("config", "config.json", "configuration JSON path")
	apply := flags.Bool("apply", false, "approve members and delete confirmed nonmember pending requests")
	once := flags.Bool("once", false, "run one review cycle and exit")
	check := flags.Bool("check", false, "read-only GM, database and all group connection check, even without pending requests")
	showVersion := flags.Bool("version", false, "print build version")
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || (*check && *apply) {
		fmt.Fprintln(os.Stderr, "Unexpected positional arguments, or -check combined with -apply.")
		return 2
	}
	if *showVersion {
		fmt.Println("qqt-registration-review " + version)
		return 0
	}
	cfg, err := registrationreview.LoadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	unlock, err := acquireLock(cfg.DatabasePath + ".registration-review.lock")
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot acquire review lock: another instance is running, or database directory is not writable.")
		return 1
	}
	defer unlock()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	output, err := openAudit(cfg.LogPath, cfg.DatabasePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot open audit log; check log path and permissions.")
		return 1
	}
	defer output.Close()
	var logFailed bool
	record := func(value any) {
		data, err := json.Marshal(value)
		if err == nil {
			_, err = output.Write(append(data, '\n'))
		}
		if err != nil && !logFailed {
			fmt.Fprintln(os.Stderr, "Audit log write failed; stopping review.")
			logFailed = true
			cancel()
		}
	}
	reviewer, err := registrationreview.New(ctx, cfg, func(event registrationreview.Event) { record(event) })
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer reviewer.Close()
	mode := "preview"
	if *apply {
		mode = "apply"
	}
	fmt.Printf("QQTang registration reviewer: %s; interval=%ds; Ctrl+C stops.\n", mode, cfg.PollSeconds)
	if *check {
		if err := reviewer.Check(ctx); err != nil {
			record(registrationreview.Event{Time: time.Now().UTC().Format(time.RFC3339), Action: "check_failed", Reason: err.Error()})
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("GM/database checks and all group queries passed. No registrations changed.")
		if logFailed {
			return 1
		}
		return 0
	}
	for {
		stats, err := reviewer.RunOnce(ctx, *apply)
		summary := struct {
			Time   string                   `json:"time_utc"`
			Action string                   `json:"action"`
			Mode   string                   `json:"mode"`
			Stats  registrationreview.Stats `json:"stats"`
			Reason string                   `json:"reason,omitempty"`
		}{Time: time.Now().UTC().Format(time.RFC3339), Action: "cycle", Mode: mode, Stats: stats}
		if err != nil {
			summary.Reason = err.Error()
		}
		record(summary)
		if cfg.LogPath != "" {
			json.NewEncoder(os.Stdout).Encode(summary)
		}
		if logFailed {
			return 1
		}
		if *once {
			if err != nil {
				return 1
			}
			return 0
		}
		if ctx.Err() != nil {
			return 0
		}
		timer := time.NewTimer(time.Duration(cfg.PollSeconds) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0
		case <-timer.C:
		}
	}
}

const maxLogBytes int64 = 5 << 20

type auditWriter struct {
	path string
	file *os.File
	size int64
}

func openAudit(path, database string) (*auditWriter, error) {
	if path == "" {
		return &auditWriter{}, nil
	}
	if filepath.Clean(path) == filepath.Clean(database) {
		return nil, errors.New("log path is the database")
	}
	logInfo, logErr := os.Stat(path)
	dbInfo, dbErr := os.Stat(database)
	if logErr == nil && dbErr == nil && os.SameFile(logInfo, dbInfo) {
		return nil, errors.New("log path aliases database")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	w := &auditWriter{path: path}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *auditWriter) open() error {
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return errors.New("audit log is not a regular file")
	}
	w.file, w.size = file, info.Size()
	return nil
}

func (w *auditWriter) Write(data []byte) (int, error) {
	if w.path == "" {
		return os.Stdout.Write(data)
	}
	if w.size+int64(len(data)) > maxLogBytes {
		if err := w.file.Close(); err != nil {
			return 0, err
		}
		w.file = nil
		if err := removeIfExists(w.path + ".2"); err != nil {
			return 0, err
		}
		if err := renameIfExists(w.path+".1", w.path+".2"); err != nil {
			return 0, err
		}
		if err := os.Rename(w.path, w.path+".1"); err != nil {
			return 0, err
		}
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(data)
	w.size += int64(n)
	if n != len(data) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func (w *auditWriter) Close() error {
	if w.file != nil {
		return w.file.Close()
	}
	return nil
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func renameIfExists(oldPath, newPath string) error {
	err := os.Rename(oldPath, newPath)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
