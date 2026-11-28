package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func event(event, account, result, scope string) []byte {
	b, _ := json.Marshal(entry{Time: "2026-10-15T08:00:01Z", Event: event, Account: account, Room: "34", Result: result, Scope: scope})
	return append(b, '\n')
}

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceAndAttribution(t *testing.T) {
	m := &monitor{}
	c := &cursor{}
	m.feed(c, event("match_input_rejected_summary", "123", "kind_5_rejections_1000", "all_senders_in_rejection_bucket"), "server-local.jsonl")
	m.feed(c, event("room_peer_udp_input_limit_observed", "456", "minute_limit_44323_observed_44324", ""), "server-local.jsonl")
	m.feed(c, event("room_peer_input_observation", "", "", "server"), "server-local.jsonl")
	m.feed(c, event("chat_rejected", "123", "too_fast", ""), "server-local.jsonl")
	if m.Matched != 3 || m.Rejected != 1 || m.Observed != 2 {
		t.Fatalf("wrong row accounting: %+v", m.report)
	}
	if !strings.Contains(m.Rows[0].Attribution, "样本") {
		t.Fatal("aggregate attributed to one player")
	}
	if m.Rows[0].Result != "kind_5_rejections_1000" {
		t.Fatal("lost raw bounded reason")
	}
}

func TestPartialAndDistinctEqualRecords(t *testing.T) {
	m := &monitor{}
	c := &cursor{}
	line := event("room_fast_packet_rejected", "9", "bad", "once")
	m.feed(c, line[:13], "a")
	if m.Matched != 0 {
		t.Fatal("partial became evidence")
	}
	m.feed(c, line[13:], "a")
	m.feed(c, line, "a")
	if m.Matched != 2 || m.Rows[0].Offset != 0 || m.Rows[1].Offset != int64(len(line)) {
		t.Fatalf("distinct occurrences lost or wrong offsets: %+v", m.report)
	}
}

func TestIncrementalRotationAndReadOnly(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "server-local.jsonl")
	a := event("game_event_rejected", "1", "a", "")
	b := event("game_event_rejected", "2", "b", "")
	put(t, p, a)
	m := &monitor{report: report{LogDirectory: d}}
	m.poll()
	m.poll()
	if m.Matched != 1 {
		t.Fatal("same bytes recounted")
	}
	if err := os.Rename(p, p+".1"); err != nil {
		t.Fatal(err)
	}
	put(t, p, b)
	m.poll()
	if m.Matched != 2 {
		t.Fatalf("rotation duplicate/loss: %d", m.Matched)
	}
	if got, _ := os.ReadFile(p + ".1"); !bytes.Equal(got, a) {
		t.Fatal("input mutated")
	}
	if got, _ := os.ReadFile(p); !bytes.Equal(got, b) {
		t.Fatal("input mutated")
	}
}

func TestTruncateAndRegrow(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "server-local.jsonl")
	put(t, p, event("game_event_rejected", "1", "old", ""))
	m := &monitor{report: report{LogDirectory: d}}
	m.poll()
	put(t, p, event("game_event_rejected", "2", strings.Repeat("x", 100), ""))
	m.poll()
	if m.Matched != 2 || m.Rows[1].Account != "2" || !m.Partial {
		t.Fatalf("missed rewritten log: %+v", m.report)
	}
}

func TestPartialLineAcrossRotation(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "server-local.jsonl")
	line := event("game_event_rejected", "1", "done", "")
	put(t, p, line[:20])
	m := &monitor{report: report{LogDirectory: d}}
	m.poll()
	if err := os.Rename(p, p+".1"); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p+".1", os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(line[20:])
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	put(t, p, nil)
	m.poll()
	if m.Matched != 1 || m.Rows[0].Offset != 0 {
		t.Fatal("partial rotation failed")
	}
}

func TestOversizeInvalidAndRecovery(t *testing.T) {
	m := &monitor{}
	c := &cursor{}
	m.feed(c, bytes.Repeat([]byte{'x'}, maxLine+1), "x")
	m.feed(c, []byte("tail\n{bad}\n"), "x")
	m.feed(c, event("game_event_rejected", "1", "valid", ""), "x")
	m.feed(c, []byte("{\"event\":\"game_event_rejected\",\"time\":\"wrong\"}\n"), "x")
	if m.Matched != 1 || m.Malformed != 3 || len(c.pending) > maxLine {
		t.Fatalf("bad bounds/recovery: %+v", m.report)
	}
}

func TestTailAndRowBounds(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "server-local.jsonl")
	data := append(bytes.Repeat([]byte{'x'}, readBudget+100), '\n')
	data = append(data, event("game_event_rejected", "1", "new", "")...)
	put(t, p, data)
	m := &monitor{report: report{LogDirectory: d}}
	m.poll()
	if !m.Partial || m.Matched != 1 {
		t.Fatal("tail truncation misreported")
	}
	for i := 0; i < 600; i++ {
		m.ingest(event("game_event_rejected", "1", "new", ""), "x", int64(i))
	}
	if len(m.Rows) != maxRows || m.Matched != 601 {
		t.Fatal("unbounded or incorrect count")
	}
}

func TestHTMLPrivacyAndNoFalseVerdict(t *testing.T) {
	d := t.TempDir()
	m := &monitor{}
	m.ingest(event("game_event_rejected", "<script>", "<script>alert(1)</script>", ""), "x", 0)
	m.ingest([]byte(`{"time":"2026-10-15T08:00:01Z","event":"chat_message","password":"secret-marker"}`), "x", 1)
	if err := m.save(d); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(d, "report.html"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte("<script>")) || bytes.Contains(b, []byte("secret-marker")) {
		t.Fatal("unsafe report")
	}
	if !bytes.Contains(b, []byte("无法判断")) || !bytes.Contains(b, []byte("不是独立攻击次数")) {
		t.Fatal("missing verdict boundary")
	}
}

func TestMissingLogIsUnknown(t *testing.T) {
	m := &monitor{report: report{LogDirectory: filepath.Join(t.TempDir(), "missing")}}
	m.poll()
	if m.Files != 0 || m.Matched != 0 || !strings.Contains(m.Status, "不代表") {
		t.Fatal("missing logs claimed clean")
	}
}

func TestTeamStepPolicyEvidenceIsSeparateFromCheatVerdict(t *testing.T) {
	m := &monitor{}
	c := &cursor{}
	m.feed(c, event("team_step_rule_banned", "1000001", "stage_77_total_q1024_0_until_123", ""), "server-local.jsonl")
	m.feed(c, event("team_step_rule_unknown", "", "incomplete_coverage_no_ban", ""), "server-local.jsonl")
	m.feed(c, event("team_step_rule_commit_failed", "", "store_unavailable", ""), "server-local.jsonl")
	if m.RuleBans != 1 || m.Rejected != 0 || m.Observed != 2 || m.Matched != 3 {
		t.Fatalf("policy counts %+v", m.report)
	}
	if !strings.Contains(m.Rows[0].Attribution, "不是独立外挂认定") {
		t.Fatal("policy ban mislabeled as confirmed cheat")
	}
}
