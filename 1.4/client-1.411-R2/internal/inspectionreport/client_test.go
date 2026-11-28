package inspectionreport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testEventForUpload() Event {
	event := Normalize(Event{
		Stage:     StageStartupEnvironment,
		Reason:    "inspection_deadline",
		Verdict:   VerdictIncomplete,
		ElapsedMS: 1500,
		Failures:  []FailureCode{{Code: "os_error_5", Count: 2}},
		Modules:   []Module{{Stage: "image_read", ErrorCode: "os_error_5", ReadSize: 64}},
	})
	event.InstallationID = "0123456789abcdef"
	return event
}

func TestUploaderKeepsHTTP1WhenReceiverOffersHTTP2(t *testing.T) {
	event := testEventForUpload()
	var protocol int
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocol = r.ProtoMajor
		if r.TLS == nil || r.TLS.Version < tls.VersionTLS12 {
			t.Error("verified TLS 1.2 or newer is required")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true, "event_id": event.EventID})
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	uploader := newUploader(pool, server.URL)
	defer uploader.Client.CloseIdleConnections()
	if err := uploader.Send(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if protocol != 1 {
		t.Fatalf("diagnostic upload negotiated HTTP/%d; HTTP/1.1 is required for receiver compatibility", protocol)
	}
}

// newTLSServer starts a real TLS server whose certificate chains to a test CA
// for 127.0.0.1. The client verifies the chain normally (no skip-verify).
func newTLSServer(t *testing.T, handler http.Handler) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "QQTang test receiver root"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(48 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "receiver"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return server, pool
}

func ackHandler(eventID string, status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != "" {
			_, _ = w.Write([]byte(body))
		}
	}
}

func TestSendSuccessUsesVerifiedTLS(t *testing.T) {
	var received Event
	handler := func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true, "event_id": received.EventID})
	}
	server, pool := newTLSServer(t, http.HandlerFunc(handler))
	uploader := newUploader(pool, server.URL+"/v1/inspection-reports")
	event := testEventForUpload()
	if err := uploader.Send(context.Background(), event); err != nil {
		t.Fatalf("send: %v", err)
	}
	if received.EventID != event.EventID || received.Category != CategoryPermission {
		t.Fatalf("received event = %#v", received)
	}
}

func TestSendKeepsQueueOnFailures(t *testing.T) {
	event := testEventForUpload()
	untrusted := func(t *testing.T) (*httptest.Server, *x509.CertPool) {
		// httptest's own certificate is not signed by the pinned root.
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		t.Cleanup(server.Close)
		return server, x509.NewCertPool()
	}
	cases := []struct {
		name   string
		server func(*testing.T) (*httptest.Server, *x509.CertPool)
	}{
		{name: "untrusted certificate", server: untrusted},
		{name: "redirect", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://127.0.0.1:1/elsewhere", http.StatusMovedPermanently)
			}))
		}},
		{name: "unauthorized", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusUnauthorized, "{}"))
		}},
		{name: "server error", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusInternalServerError, "{}"))
		}},
		{name: "timeout", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(3 * time.Second)
			}))
		}},
		{name: "trailing json", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusOK,
				`{"accepted":true,"event_id":"`+event.EventID+`"} {"accepted":true}`))
		}},
		{name: "oversized acknowledgement", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusOK,
				`{"accepted":true,"event_id":"`+event.EventID+`","padding":"`+strings.Repeat("a", 5000)+`"}`))
		}},
		{name: "mismatched event id", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusOK,
				`{"accepted":true,"event_id":"ffffffffffffffffffffffffffffffff"}`))
		}},
		{name: "rejected acknowledgement", server: func(t *testing.T) (*httptest.Server, *x509.CertPool) {
			return newTLSServer(t, ackHandler(event.EventID, http.StatusOK, `{"accepted":false}`))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			server, pool := test.server(t)
			uploader := newUploader(pool, server.URL+"/v1/inspection-reports")
			if err := uploader.Send(context.Background(), event); err == nil {
				t.Fatal("upload should have failed")
			}
		})
	}
}

func TestFlushAcknowledgesOnlyAcceptedEvents(t *testing.T) {
	var accepted []string
	handler := func(w http.ResponseWriter, r *http.Request) {
		var event Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode: %v", err)
		}
		if event.Reason == "read_unavailable" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		accepted = append(accepted, event.EventID)
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": true, "event_id": event.EventID})
	}
	server, pool := newTLSServer(t, http.HandlerFunc(handler))
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	first := testEventForUpload()
	if queued, err := store.Record(first); err != nil || !queued {
		t.Fatalf("record: %v %v", queued, err)
	}
	second := testEventForUpload()
	second.Reason = "read_unavailable"
	second.Category = CategoryRead
	second.EventID = NewEventID()
	if queued, err := store.Record(second); err != nil || !queued {
		t.Fatalf("record: %v %v", queued, err)
	}
	sent, err := flushWith(context.Background(), store, newUploader(pool, server.URL+"/v1/inspection-reports"))
	if err == nil {
		t.Fatal("expected a retained event after a failed upload")
	}
	if sent != 1 || len(accepted) != 1 {
		t.Fatalf("sent=%d accepted=%d", sent, len(accepted))
	}
	pending, _ := store.Pending()
	if len(pending) != 1 || pending[0].EventID != second.EventID {
		t.Fatalf("queue not retained: %#v", pending)
	}
	journal, err := readLimited(store.path("journal.ndjson"), maxQueueBytes)
	if err != nil || len(journal) == 0 {
		t.Fatalf("journal missing after flush: %v", err)
	}
}
