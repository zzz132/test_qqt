package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/inspectionreport"
)

func testEvent(installation, eventID string) inspectionreport.Event {
	event := inspectionreport.Normalize(inspectionreport.Event{
		Stage:     inspectionreport.StageStartupFiles,
		Reason:    "os_error_5",
		Verdict:   inspectionreport.VerdictIncomplete,
		ElapsedMS: 1200,
		Failures:  []inspectionreport.FailureCode{{Code: "os_error_5", Count: 1}},
		Modules:   []inspectionreport.Module{{Stage: "image_read", ErrorCode: "os_error_5", ReadSize: 64}},
	})
	event.EventID = eventID
	event.InstallationID = installation
	return event
}

func newTestConfig(t *testing.T) (*config, *bytes.Buffer) {
	t.Helper()
	var buffer bytes.Buffer
	logger := log.New(&buffer, "", 0)
	cfg, err := newConfig(t.TempDir(), logger, io.NopCloser(&buffer))
	if err != nil {
		t.Fatal(err)
	}
	return cfg, &buffer
}

func post(t *testing.T, handler http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/v1/inspection-reports", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func encode(t *testing.T, event inspectionreport.Event) string {
	t.Helper()
	data, err := inspectionreport.Encode(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCollectorStoresAndIsIdempotent(t *testing.T) {
	cfg, _ := newTestConfig(t)
	handler := newMux(cfg)
	event := testEvent("0123456789abcdef", inspectionreport.NewEventID())
	body := encode(t, event)
	for attempt := 0; attempt < 3; attempt++ {
		response := post(t, handler, body)
		if response.Code != http.StatusOK {
			t.Fatalf("attempt %d status = %d", attempt, response.Code)
		}
		var ack map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &ack); err != nil {
			t.Fatal(err)
		}
		if ack["accepted"] != true || ack["event_id"] != event.EventID {
			t.Fatalf("ack = %v", ack)
		}
	}
	entries, err := os.ReadDir(cfg.store.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("stored files = %d, want 1", len(entries))
	}
}

func TestCollectorRejectsMalformedAndOversized(t *testing.T) {
	cfg, logs := newTestConfig(t)
	handler := newMux(cfg)
	if response := post(t, handler, `{"schema":1,"event_id":"x","password":"secret"}`); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed status = %d", response.Code)
	}
	if strings.Contains(logs.String(), "secret") {
		t.Fatal("collector logged request payload")
	}
	oversized := `{"schema":1,"padding":"` + strings.Repeat("a", inspectionreport.MaxEventBytes) + `"}`
	if response := post(t, handler, oversized); response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d", response.Code)
	}
	valid := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
	trailing := post(t, handler, valid+` {"schema":1}`)
	if trailing.Code != http.StatusBadRequest {
		t.Fatalf("trailing json status = %d", trailing.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/inspection-reports", strings.NewReader(valid))
	request.Header.Set("Content-Type", "text/plain")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("content type status = %d", recorder.Code)
	}
	get := httptest.NewRequest(http.MethodGet, "/v1/inspection-reports", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, get)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("method status = %d", recorder.Code)
	}
	unknown := httptest.NewRequest(http.MethodGet, "/logs", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, unknown)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("log endpoint status = %d", recorder.Code)
	}
}

func TestCollectorHealthIsMinimal(t *testing.T) {
	cfg, _ := newTestConfig(t)
	handler := newMux(cfg)
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("health status = %d", recorder.Code)
	}
	var value map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	if len(value) != 2 || value["health"] != "ok" {
		t.Fatalf("health payload = %v", value)
	}
}

func TestCollectorRateLimitAndBoundedState(t *testing.T) {
	cfg, _ := newTestConfig(t)
	cfg.limits.ipMaximum = 1
	cfg.limits.globalMaximum = 100
	cfg.limits.installMaximum = 100
	handler := newMux(cfg)
	body := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
	if response := post(t, handler, body); response.Code != http.StatusOK {
		t.Fatalf("first status = %d", response.Code)
	}
	if response := post(t, handler, body); response.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d", response.Code)
	}
	limiter := newRateLimiter(4)
	for index := 0; index < 50; index++ {
		limiter.allow("key-"+itoa(index), 5, time.Now())
	}
	if len(limiter.buckets) > 4 {
		t.Fatalf("limiter map grew to %d", len(limiter.buckets))
	}
}

func TestCollectorRefusesWhenFullWithoutAck(t *testing.T) {
	cfg, _ := newTestConfig(t)
	cfg.store.limit = 2
	cfg.store.ttl = time.Hour
	handler := newMux(cfg)
	for index := 0; index < 2; index++ {
		body := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
		if response := post(t, handler, body); response.Code != http.StatusOK {
			t.Fatalf("status %d = %d", index, response.Code)
		}
	}
	body := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
	response := post(t, handler, body)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("full store status = %d", response.Code)
	}
	var ack map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &ack)
	if ack["accepted"] == true {
		t.Fatal("full store acknowledged a report it did not persist")
	}
}

func TestCollectorExpiresOldReports(t *testing.T) {
	cfg, _ := newTestConfig(t)
	cfg.store.ttl = time.Hour
	handler := newMux(cfg)
	body := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
	if response := post(t, handler, body); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	entries, _ := os.ReadDir(cfg.store.dir)
	old := time.Now().Add(-2 * time.Hour)
	for _, entry := range entries {
		_ = os.Chtimes(filepath.Join(cfg.store.dir, entry.Name()), old, old)
	}
	// A later save prunes the expired report, so the store never grows forever.
	if response := post(t, handler, encode(t, testEvent("fedcba9876543210", inspectionreport.NewEventID()))); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	entries, _ = os.ReadDir(cfg.store.dir)
	if len(entries) != 1 {
		t.Fatalf("stored files after expiry = %d, want 1", len(entries))
	}
}

func TestCollectorPersistFailureIsNotAcknowledged(t *testing.T) {
	cfg, _ := newTestConfig(t)
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.store.dir = blocked
	handler := newMux(cfg)
	body := encode(t, testEvent("0123456789abcdef", inspectionreport.NewEventID()))
	response := post(t, handler, body)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("persist failure status = %d", response.Code)
	}
	var ack map[string]any
	_ = json.Unmarshal(response.Body.Bytes(), &ack)
	if ack["accepted"] == true {
		t.Fatal("persist failure acknowledged")
	}
}

func TestRotatingWriterSurvivesRotationFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "collector.log")
	writer, err := newRotatingWriter(path, 64, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Write([]byte(strings.Repeat("a", 60) + "\n")); err != nil {
		t.Fatalf("first write: %v", err)
	}
	// Force rotation into a path that cannot be reopened: rotate must return
	// an error instead of leaving a nil file that the next write dereferences.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	writer.mu.Lock()
	writer.path = filepath.Join(blocked, "collector.log")
	writer.mu.Unlock()
	var writeErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("rotating writer panicked: %v", recovered)
			}
		}()
		_, writeErr = writer.Write([]byte(strings.Repeat("b", 60) + "\n"))
	}()
	if writeErr == nil {
		t.Fatal("rotation open failure was not reported")
	}
	// Restoring a usable path keeps logging alive; the writer never panicked.
	writer.mu.Lock()
	writer.path = path
	writer.size = 0
	writer.mu.Unlock()
	if _, err := writer.Write([]byte("recovered\n")); err != nil {
		t.Fatalf("write after rotation failure: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > 64 {
		t.Fatalf("log not bounded after recovery: %v", err)
	}
}

// TestCollectorEndToEndTLS runs the real handler behind a TLS listener with a
// certificate for 127.0.0.1 and verifies the exact ack through an HTTP client
// that checks the chain, not a skip-verify shortcut.
func TestCollectorEndToEndTLS(t *testing.T) {
	cfg, _ := newTestConfig(t)
	server := newCollectorTLSServer(t, newMux(cfg))
	event := testEvent("0123456789abcdef", inspectionreport.NewEventID())
	body := encode(t, event)
	response, err := server.Client().Post(server.URL+"/v1/inspection-reports", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var ack map[string]any
	if err := json.NewDecoder(response.Body).Decode(&ack); err != nil {
		t.Fatal(err)
	}
	if ack["accepted"] != true || ack["event_id"] != event.EventID {
		t.Fatalf("ack = %v", ack)
	}
	if entries, _ := os.ReadDir(cfg.store.dir); len(entries) != 1 {
		t.Fatalf("stored files = %d", len(entries))
	}
}

func newCollectorTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "collector test"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	server := httptest.NewUnstartedServer(handler)
	server.TLS = tlsConfigForTest(der, caKey)
	server.StartTLS()
	t.Cleanup(server.Close)
	server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs = pool
	return server
}

func tlsConfigForTest(der []byte, key *ecdsa.PrivateKey) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
}
