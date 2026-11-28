package probe

import (
	"bytes"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func qqt4TCPBudgetServer(t *testing.T, framed bool) (*Server, *bytes.Buffer, string) {
	t.Helper()
	server := tcpIngressTestServer(t, Config{MaxTCPConnections: 1, TCPFrameTimeoutMS: 100,
		Listeners: []ListenerConfig{{Name: "qqt4-budget", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: framed, EchoAfterReceive: !framed}}}})
	output := &bytes.Buffer{}
	server.logMu.Lock()
	server.logWriter = output
	server.logMu.Unlock()
	return server, output, server.Addresses()[0].Address
}

func qqt4TCPBudgetLogs(server *Server, output *bytes.Buffer) []logEvent {
	server.logMu.Lock()
	defer server.logMu.Unlock()
	var records []logEvent
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	for decoder.More() {
		var record logEvent
		if decoder.Decode(&record) != nil {
			break
		}
		records = append(records, record)
	}
	return records
}

func qqt4TCPBudgetEmptyConnection(t *testing.T, server *Server, address string) {
	t.Helper()
	before := server.connection.Load()
	client := tcpIngressTestDial(t, address)
	client.Close()
	tcpIngressTestWait(t, "anonymous connection did not finish", func() bool {
		return server.connection.Load() > before && server.tcpIngress.active.Load() == 0
	})
}

func TestQQT4TCPAnonymousConnectionDiagnosticsStayBounded(t *testing.T) {
	server, output, address := qqt4TCPBudgetServer(t, false)
	for range 128 {
		qqt4TCPBudgetEmptyConnection(t, server, address)
	}
	if records := qqt4TCPBudgetLogs(server, output); len(records) > 2 {
		t.Errorf("128 anonymous connections wrote %d records; want one opening and one closing sample", len(records))
	}
	if server.tcpIngress.rejected.Load() != 0 {
		t.Fatal("fixture reached the connection cap instead of short-connection lifecycle")
	}
	healthy := tcpIngressTestDial(t, address)
	tcpIngressTestEcho(t, healthy, 17)
	tcpIngressTestEcho(t, healthy, 18)
}

func TestQQT4TCPPreAuthFrameDiagnosticsStayBounded(t *testing.T) {
	for _, scenario := range []string{"invalid_length", "silent_first_frame"} {
		t.Run(scenario, func(t *testing.T) {
			server, output, address := qqt4TCPBudgetServer(t, true)
			for range 16 {
				before := server.connection.Load()
				client := tcpIngressTestDial(t, address)
				if scenario == "invalid_length" {
					if _, err := client.Write([]byte{255, 255, 255, 255}); err != nil {
						t.Fatal(err)
					}
				}
				tcpIngressTestClosed(t, client)
				client.Close()
				tcpIngressTestWait(t, "rejected first frame retained its slot", func() bool {
					return server.connection.Load() > before && server.tcpIngress.active.Load() == 0
				})
			}
			if records := qqt4TCPBudgetLogs(server, output); len(records) > 3 {
				t.Errorf("16 unauthenticated first-frame failures wrote %d records; want three bounded samples", len(records))
			}
		})
	}
}

func TestQQT4TCPIdentifiedCloseRemainsDetailedAfterBurst(t *testing.T) {
	server, output, address := qqt4TCPBudgetServer(t, false)
	for range 16 {
		qqt4TCPBudgetEmptyConnection(t, server, address)
	}
	client := tcpIngressTestDial(t, address)
	remote := client.LocalAddr().String()
	var session *connectionSession
	tcpIngressTestWait(t, "synthetic identity fixture was not registered", func() bool {
		server.liveMu.RLock()
		defer server.liveMu.RUnlock()
		for connection, live := range server.liveSessions {
			if connection.RemoteAddr().String() == remote {
				session = live
				return true
			}
		}
		return false
	})
	// Only a synthetic logging-positive fixture. This does not claim to test
	// the login protocol or grant access to any database-backed account.
	session.authProofUIN.Store(1_000_001)
	client.Close()
	tcpIngressTestWait(t, "identified connection did not release its slot", func() bool { return server.tcpIngress.active.Load() == 0 })
	found := false
	for _, record := range qqt4TCPBudgetLogs(server, output) {
		if record.Event == "connection_closed" && record.RemoteAddress == remote && record.ConnectionID != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("identified connection lost its detailed close audit after anonymous burst")
	}
}

func TestQQT4TCPIngressDiagnosticCountersAndGlobalScope(t *testing.T) {
	var state qqt4TCPIngressDiagnostics
	now := time.Unix(100, 0)
	for kind := qqt4TCPDiagnosticKind(0); kind < qqt4TCPDiagnosticKindCount; kind++ {
		if total, first, emit := state.take(kind, now); total != 1 || !first || !emit {
			t.Fatalf("kind %d lost its first diagnostic", kind)
		}
		var workers sync.WaitGroup
		for range 32 {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for range 10 {
					if _, _, emit := state.take(kind, now); emit {
						t.Error("same-window input emitted another diagnostic")
					}
				}
			}()
		}
		workers.Wait()
		if total, first, emit := state.take(kind, now.Add(10*time.Second)); total != 322 || first || !emit {
			t.Fatalf("kind %d cumulative count=%d first=%t emit=%t", kind, total, first, emit)
		}
	}
	for _, kind := range []qqt4TCPDiagnosticKind{qqt4TCPOpenDiagnostic, qqt4TCPReadDiagnostic} {
		var output bytes.Buffer
		server := &Server{logWriter: &output}
		sample := logEvent{Level: "info", Event: "tcp_sample", AccountID: "synthetic", ConnectionID: "first", RemoteAddress: "127.0.0.1:1234", Result: "sample_listener"}
		server.logQQT4TCPIngressEvent(kind, false, sample)
		server.tcpIngress.diagnostics.mu.Lock()
		server.tcpIngress.diagnostics.last[kind] = time.Now().Add(-10 * time.Second)
		server.tcpIngress.diagnostics.mu.Unlock()
		server.logQQT4TCPIngressEvent(kind, false, sample)
		records := qqt4TCPBudgetLogs(server, &output)
		if len(records) != 2 {
			t.Fatal("first sample and next-window cumulative summary missing")
		}
		summary := records[1]
		if summary.Result != "records_total_2" || summary.AggregateScope == "" || summary.AccountID != "" || summary.ConnectionID != "" || summary.RemoteAddress != "" {
			t.Fatalf("global counter inherited first sample identity: %+v", summary)
		}
	}
}
