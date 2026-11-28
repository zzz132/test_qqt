package clientlongsession

import (
	"bufio"
	"crypto/subtle"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const UIColumns = "seq\telapsed_ms\tcallback_count\tinterval_count\tinterval_sum_us\tinterval_max_us\tinterval_mean_us\th_le8ms\th_le16ms\th_le33ms\th_le50ms\th_le100ms\th_le250ms\th_le1000ms\th_gt1000ms\tdraw_errors\tobserver_errors\tphase\tphase_changes\tgame_entries\tgame_exits\tstate\tstate_changes\tround_changes\tevent_rows_len\tevent_stage_rows_len\tteam_pending_len\tfriend_pending_len\tgc_status\tgc_objects\tgc_samples\tgc_cost_us\tgc_total_cost_us\tsample_cost_us\tsample_max_cost_us\twrite_cost_us\twrite_max_cost_us\tclock_kind\tstop_reason\thook_kind"

type InternalSample struct {
	Status    string           `json:"status"`
	UIStartMS *int64           `json:"ui_start_unix_ms"`
	AgeMS     *int64           `json:"sample_age_ms"`
	Values    map[string]int64 `json:"values"`
}
type uiFile struct {
	Path  string
	Info  os.FileInfo
	PID   uint32
	Start int64
}
type uiCached struct {
	Seq, Elapsed, Start int64
	At                  time.Time
	MTime               time.Time
	Values              map[string]int64
}
type internalReader struct {
	Dir, Token string
	Files      []uiFile
	Status     string
	Bytes      int64
	cache      map[Identity]uiCached
}

func newInternalReader(dir, token string) *internalReader {
	return &internalReader{Dir: dir, Token: token, cache: make(map[Identity]uiCached)}
}

func (r *internalReader) Refresh() {
	r.Files = nil
	r.Bytes = 0
	r.Status = "unavailable"
	if r.Dir == "" {
		r.Status = "disabled"
		return
	}
	d, err := os.Open(r.Dir)
	if err != nil {
		return
	}
	entries, err := d.ReadDir(65)
	d.Close()
	if err != nil && err != io.EOF {
		return
	}
	if len(entries) > 64 {
		r.Status = "source_file_limit"
		return
	}
	for _, e := range entries {
		name := e.Name()
		pid, start, ok := uiFilename(name)
		if !ok {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			r.Status = "source_not_regular"
			r.Files = nil
			return
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() < 0 {
			r.Status = "source_unavailable"
			r.Files = nil
			return
		}
		r.Bytes += info.Size()
		if info.Size() > 2<<20 || r.Bytes > MaxInternalBytes {
			r.Status = "source_size_limit"
			r.Files = nil
			return
		}
		r.Files = append(r.Files, uiFile{filepath.Join(r.Dir, name), info, pid, start})
		if len(r.Files) > 32 {
			r.Status = "source_file_limit"
			r.Files = nil
			return
		}
	}
	r.Status = "ready"
}

func uiFilename(name string) (uint32, int64, bool) {
	if !strings.HasPrefix(name, "ui-") || !strings.HasSuffix(name, ".tsv") {
		return 0, 0, false
	}
	p := strings.Split(strings.TrimSuffix(strings.TrimPrefix(name, "ui-"), ".tsv"), "-")
	if len(p) != 2 && !(len(p) == 3 && p[2] == "2") {
		return 0, 0, false
	}
	pid, e := strconv.ParseUint(p[0], 10, 32)
	start, e2 := strconv.ParseInt(p[1], 10, 64)
	return uint32(pid), start, e == nil && e2 == nil && pid > 0 && start > 0
}

func birthUnixMS(ft uint64) int64 { return int64(ft/10000) - 11644473600000 }

func validateUIHeader(header, columns string, id Identity, start int64, token string, mtime, now time.Time) bool {
	p := strings.Split(strings.TrimSuffix(header, "\n"), "\t")
	if len(p) != 5 || p[0] != "#qqt-long-session-ui" || p[1] != "1" || columns != UIColumns+"\n" {
		return false
	}
	pid, e := strconv.ParseUint(p[2], 10, 32)
	stamp, e2 := strconv.ParseInt(p[4], 10, 64)
	return e == nil && e2 == nil && uint32(pid) == id.PID && stamp == start && stamp >= birthUnixMS(id.Created) && stamp <= now.UnixMilli()+5000 && mtime.UnixMilli() >= birthUnixMS(id.Created) && subtle.ConstantTimeCompare([]byte(p[3]), []byte(token)) == 1
}

func parseUIRow(line string) (map[string]int64, bool) {
	if len(line) > 2048 {
		return nil, false
	}
	parts := strings.Split(line, "\t")
	names := strings.Split(UIColumns, "\t")
	if len(parts) != len(names) {
		return nil, false
	}
	out := make(map[string]int64, len(names))
	for i, s := range parts {
		if s == "" || len(s) > 19 {
			return nil, false
		}
		for j, c := range s {
			if c == '-' && j == 0 {
				continue
			}
			if c < '0' || c > '9' {
				return nil, false
			}
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < -1 {
			return nil, false
		}
		out[names[i]] = n
	}
	if out["seq"] < 0 || out["elapsed_ms"] < 0 || out["phase"] > 7 || out["state"] > 4 || out["gc_status"] > 4 || out["clock_kind"] < 1 || out["clock_kind"] > 3 || out["stop_reason"] > 5 || out["hook_kind"] < 1 || out["hook_kind"] > 3 {
		return nil, false
	}
	return out, true
}

func (r *internalReader) Sample(id Identity, now time.Time) InternalSample {
	result := InternalSample{Status: r.Status}
	if r.Status != "ready" {
		return result
	}
	result.Status = "unavailable"
	readBytes := int64(0)
	validatedHeader, invalidRow, invalidHeader := false, false, false
	for _, entry := range r.Files {
		if entry.PID != id.PID || entry.Start < birthUnixMS(id.Created) {
			continue
		}
		if readBytes >= 16<<10 {
			result.Status = "read_budget"
			break
		}
		resolved, err := canonical(entry.Path)
		if err != nil || !within(r.Dir, resolved) {
			continue
		}
		f, err := os.Open(entry.Path)
		if err != nil {
			continue
		}
		fi, err := f.Stat()
		if err != nil || !os.SameFile(entry.Info, fi) || fi.Size() > 2<<20 || fi.Size() < 0 {
			f.Close()
			continue
		}
		reader := bufio.NewReader(io.LimitReader(f, 4096))
		header, e1 := reader.ReadString('\n')
		columns, e2 := reader.ReadString('\n')
		readBytes += int64(len(header) + len(columns))
		if e1 != nil || e2 != nil || !validateUIHeader(header, columns, id, entry.Start, r.Token, fi.ModTime(), now) {
			invalidHeader = true
			f.Close()
			continue
		}
		validatedHeader = true
		dataStart := int64(len(header) + len(columns))
		at := dataStart
		if fi.Size()-at > 4096 {
			at = fi.Size() - 4096
		}
		if _, err = f.Seek(at, io.SeekStart); err != nil {
			f.Close()
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, 4096))
		f.Close()
		readBytes += int64(len(b))
		if err != nil {
			continue
		}
		if at > dataStart {
			if i := strings.IndexByte(string(b), '\n'); i >= 0 {
				b = b[i+1:]
			} else {
				continue
			}
		}
		lines := strings.Split(string(b), "\n")
		lines = lines[:len(lines)-1] // A partial write is not a sample.
		for _, line := range lines {
			v, ok := parseUIRow(line)
			if !ok {
				invalidRow = true
				result.Status = "invalid_numeric_row"
				continue
			}
			old, exists := r.cache[id]
			if exists && (entry.Start < old.Start || entry.Start == old.Start && (v["seq"] <= old.Seq || v["elapsed_ms"] < old.Elapsed)) {
				continue
			}
			r.cache[id] = uiCached{v["seq"], v["elapsed_ms"], entry.Start, now, fi.ModTime(), v}
		}
	}
	if invalidHeader {
		return InternalSample{Status: "invalid_header"}
	}
	if invalidRow {
		return InternalSample{Status: "invalid_numeric_row"}
	}
	if !validatedHeader {
		return result
	}
	if last, ok := r.cache[id]; ok {
		result.UIStartMS = ptr(last.Start)
		result.Values = last.Values
		age := now.Sub(last.At)
		if sourceAge := now.Sub(last.MTime); sourceAge > age {
			age = sourceAge
		}
		result.AgeMS = ptr(age.Milliseconds())
		result.Status = "sampled"
		if age > 15*time.Second {
			result.Status = "stale"
		}
	}
	return result
}

func (r *internalReader) AssociationNote() string {
	return fmt.Sprintf("UI is optional session-token/PID/time association, not a native birth proof; numeric -1 is an explicit UI unknown. Python callback intervals are not GPU Present/FPS. Source budget %d bytes; raw source is not copied.", MaxInternalBytes)
}
