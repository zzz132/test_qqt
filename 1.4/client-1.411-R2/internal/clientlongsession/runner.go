package clientlongsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type tracked struct {
	p          *process
	trend      Trends
	previous   Metrics
	previousAt time.Duration
	ended      bool
	samples    int
}

// Keep the entire bounded history keyed by birth, never by PID alone. Even an
// exited identity occupies its budget slot and cannot cause unbounded churn.
func admitProcess(history map[Identity]*tracked, order *[]Identity, p *process) (added, limited bool) {
	if _, ok := history[p.id]; ok {
		p.Close()
		return false, false
	}
	if len(history) >= MaxIdentities {
		p.Close()
		return false, true
	}
	history[p.id] = &tracked{p: p}
	*order = append(*order, p.id)
	return true, false
}

type ProcessSummary struct {
	Identity Identity    `json:"process"`
	Samples  int         `json:"samples"`
	Exited   bool        `json:"exit_observed"`
	Hints    []TrendHint `json:"trend_hints"`
}
type Summary struct {
	Schema          int              `json:"schema"`
	Reason          string           `json:"reason"`
	UIStopSignal    string           `json:"ui_stop_signal"`
	ElapsedMS       int64            `json:"elapsed_ms"`
	Processes       []ProcessSummary `json:"processes"`
	LogWrittenBytes int64            `json:"log_written_bytes_cumulative"`
	LogRemovedBytes int64            `json:"log_removed_bytes_cumulative"`
	Limits          string           `json:"limits"`
	Limitations     string           `json:"limitations"`
}

func Run(ctx context.Context, c Config, console io.Writer) error {
	if err := platformReady(); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	begin := time.Now()
	store, err := NewStore(c.Output, begin)
	if err != nil {
		return err
	}
	defer store.Close()
	uiSignaled := false
	defer func() {
		if c.InternalDir != "" && !uiSignaled {
			_, _ = signalUIStop(store.Dir)
		}
	}()
	if c.InternalDir != "" {
		if err = os.MkdirAll(c.InternalDir, 0700); err != nil {
			return err
		}
	}
	ui := newInternalReader(c.InternalDir, c.SessionToken)
	metadata := map[string]any{"schema": 1, "started_utc": begin.UTC().Format(time.RFC3339Nano), "root": c.Root, "exact_executable": c.Executable, "duration_seconds": c.Duration.Seconds(), "interval_seconds": c.Interval.Seconds(), "native_counter": c.NativeCounter, "native_period_seconds": nativePeriod.Seconds(), "native_deadline_ms": nativeTimeBudget.Milliseconds(), "native_scan_bytes_max": scanByteBudget, "read_access_mask": ReadAccess, "max_identities": MaxIdentities, "session_byte_limit": MaxSessionBytes, "log_segments": logSegmentCount, "segment_byte_limit": logSegmentBytes, "internal_byte_limit": MaxInternalBytes, "stop_file": c.StopFile, "mark_file": c.MarkFile, "ui_association": ui.AssociationNote(), "limitations": Limitations}
	if err = store.Metadata("session.json", metadata); err != nil {
		return err
	}
	fmt.Fprintf(console, "Monitoring only %s\nSession: %s\nStop flag: %s\nWaiting for manually started clients; no game is launched.\n", c.Executable, store.Dir, c.StopFile)
	track := make(map[Identity]*tracked)
	defer func() {
		for _, tr := range track {
			tr.p.Close()
		}
	}()
	var order []Identity
	nextNative := begin
	nativeTurn := 0
	markSeen := ""
	emit := func(event string, id *Identity, m *Metrics, native *NativeSample, internal *InternalSample, ms *float64, info any) error {
		return store.Write(Record{1, event, time.Now().UTC().Format(time.RFC3339Nano), time.Since(begin).Milliseconds(), id, m, native, internal, ms, info})
	}
	if err = emit("start", nil, nil, nil, nil, nil, map[string]any{"waiting": true}); err != nil {
		return err
	}
	reason := "duration_reached"
	var runErr error
	ticker := time.NewTicker(c.Interval)
	defer ticker.Stop()
	for {
		if time.Since(begin) >= c.Duration {
			break
		}
		select {
		case <-ctx.Done():
			reason = "operator_stopped"
			goto done
		default:
		}
		if _, err := os.Lstat(c.StopFile); err == nil {
			reason = "stop_flag"
			break
		} else if !os.IsNotExist(err) {
			reason = "stop_flag_unavailable"
			runErr = fmt.Errorf("stop flag cannot be inspected")
			break
		}
		tickStart := time.Now()
		candidates, discoveryErr := discover()
		threads := make(map[uint32]*uint32)
		present := make(map[uint32]bool)
		confirmed := make(map[uint32]Identity)
		denied, mismatch, limited := 0, 0, 0
		for _, cand := range candidates {
			present[cand.PID] = true
			threads[cand.PID] = ptr(cand.Threads)
			p, e := openProcess(cand, c.Executable)
			if e != nil {
				if e.Error() == "path_mismatch" {
					mismatch++
				} else {
					denied++
				}
				continue
			}
			confirmed[cand.PID] = p.id
			added, full := admitProcess(track, &order, p)
			if full {
				limited++
			}
			if !added {
				continue
			}
			if err = emit("process_start", &p.id, nil, nil, nil, nil, nil); err != nil {
				runErr = err
				reason = "log_error"
				goto done
			}
		}
		allowed := make(map[uint32]bool)
		for _, id := range order {
			if !track[id].ended && confirmed[id.PID] == id {
				allowed[id.PID] = true
			}
		}
		windowsByPID, windowErr := windowSnapshot(allowed)
		_ = windowErr
		ui.Refresh()
		if ui.Status == "source_size_limit" {
			reason = "ui_source_budget"
			flag, e := os.OpenFile(filepath.Join(store.Dir, "stop.flag"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e == nil {
				flag.WriteString("internal_budget\n")
				flag.Close()
			}
			goto done
		}
		nativeResults := make(map[Identity]NativeSample)
		if c.NativeCounter && !time.Now().Before(nextNative) {
			deadline := time.Now().Add(nativeTimeBudget)
			usedNativeBytes := 0
			n := len(order)
			for i := 0; i < n; i++ {
				id := order[(nativeTurn+i)%n]
				tr := track[id]
				if tr.ended {
					continue
				}
				if current, ok := confirmed[id.PID]; ok && current != id {
					continue
				}
				alive, _ := tr.p.Alive()
				if !alive {
					continue
				}
				if time.Now().Before(deadline) {
					nativeResults[id] = tr.p.Native(deadline, scanByteBudget-usedNativeBytes)
					usedNativeBytes += nativeResults[id].ScanBytes
				} else {
					nativeResults[id] = NativeSample{Status: "budget_deferred"}
				}
			}
			if n > 0 {
				nativeTurn = (nativeTurn + 1) % n
			}
			nextNative = time.Now().Add(nativePeriod)
		}
		for _, id := range order {
			tr := track[id]
			if tr.ended {
				continue
			}
			alive, exit := tr.p.Alive()
			current, reconfirmed := confirmed[id.PID]
			if !alive || discoveryErr == nil && !present[id.PID] || reconfirmed && current != id {
				tr.ended = true
				tr.p.Close()
				if err = emit("process_exit", &id, nil, nil, nil, nil, map[string]any{"exit_code": exit}); err != nil {
					runErr = err
					reason = "log_error"
					goto done
				}
				continue
			}
			start := time.Now()
			at := time.Since(begin)
			threadCount := threads[id.PID]
			processWindows := windowsByPID
			if !reconfirmed {
				threadCount = nil
				processWindows = nil
			}
			m := tr.p.Metrics(threadCount, processWindows)
			addDeltas(&m, tr.previous, (at - tr.previousAt).Seconds())
			tr.previous = m
			tr.previousAt = at
			tr.samples++
			tr.trend.Observe(at, m)
			var ns *NativeSample
			if c.NativeCounter {
				v, ok := nativeResults[id]
				if !ok {
					v = NativeSample{Status: "not_due"}
				}
				ns = &v
			}
			ins := ui.Sample(id, time.Now())
			ms := float64(time.Since(start)) / float64(time.Millisecond)
			if ns != nil {
				ms += ns.ObserverMS
			}
			if err = emit("sample", &id, &m, ns, &ins, &ms, nil); err != nil {
				runErr = err
				reason = "log_error"
				goto done
			}
		}
		if mark, key := readMark(c.MarkFile); key != "" && key != markSeen {
			markSeen = key
			if err = emit("mark", nil, nil, nil, nil, nil, map[string]string{"label": mark}); err != nil {
				runErr = err
				reason = "log_error"
				goto done
			}
		}
		ms := float64(time.Since(tickStart)) / float64(time.Millisecond)
		status := "sampled"
		if discoveryErr != nil {
			status = "discovery_unavailable"
		}
		if err = emit("observer", nil, nil, nil, nil, &ms, map[string]any{"status": status, "candidate_access_unavailable": denied, "path_mismatches_ignored": mismatch, "identity_limit_ignored": limited, "ui_source_bytes": ui.Bytes}); err != nil {
			runErr = err
			reason = "log_error"
			goto done
		}
		remaining := c.Duration - time.Since(begin)
		if remaining <= 0 {
			break
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			reason = "operator_stopped"
			goto done
		case <-timer.C:
			goto done
		case <-ticker.C:
			timer.Stop()
		}
	}
done:
	for _, tr := range track {
		if !tr.ended {
			tr.p.Close()
		}
	}
	uiSignal := "disabled"
	if c.InternalDir != "" {
		var e error
		uiSignal, e = signalUIStop(store.Dir)
		uiSignaled = true
		if e != nil && runErr == nil {
			runErr = fmt.Errorf("UI stop flag could not be written: %w", e)
		}
	}
	summary := Summary{Schema: 1, Reason: reason, UIStopSignal: uiSignal, ElapsedMS: time.Since(begin).Milliseconds(), LogWrittenBytes: store.Written, LogRemovedBytes: store.Removed, Limits: "4 x 6MiB rotating logs + metadata <=1MiB + UI source <=4MiB; up to16 identities; duration <=12h. Rotation discards oldest trace segments.", Limitations: Limitations}
	sort.Slice(order, func(i, j int) bool { return order[i].Key() < order[j].Key() })
	for _, id := range order {
		tr := track[id]
		summary.Processes = append(summary.Processes, ProcessSummary{id, tr.samples, tr.ended, tr.trend.Hints()})
	}
	if err := emit("end", nil, nil, nil, nil, nil, map[string]string{"reason": reason}); err != nil && runErr == nil {
		runErr = err
	}
	if err := store.Metadata("summary.json", summary); err != nil && runErr == nil {
		runErr = err
	}
	fmt.Fprintf(console, "Stopped: %s\nSummary: %s\\summary.json\n%s\n", reason, store.Dir, Limitations)
	return runErr
}

func signalUIStop(dir string) (string, error) {
	f, err := os.OpenFile(filepath.Join(dir, "stop.flag"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return "already_exists", nil
	}
	if err != nil {
		return "unavailable", err
	}
	_, err = f.WriteString("observer-end\n")
	closed := f.Close()
	if err != nil {
		return "unavailable", err
	}
	if closed != nil {
		return "unavailable", closed
	}
	return "created", nil
}

func readMark(path string) (string, string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 64 {
		return "", ""
	}
	b, err := io.ReadAll(io.LimitReader(f, 65))
	if err != nil || len(b) > 64 {
		return "", ""
	}
	label := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if label != "lag" && label != "disconnect" && label != "recovered" {
		return "", ""
	}
	digest := sha256.Sum256(b)
	return label, fmt.Sprintf("%d-%s", fi.ModTime().UnixNano(), hex.EncodeToString(digest[:]))
}
