package inspectionreport

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// Endpoint is fixed at build time. There is no flag, environment override or
// plain-HTTP fallback in the client.
const Endpoint = "https://180.188.24.87:18118/v1/inspection-reports"

const (
	RequestTimeout = 2 * time.Second
	FlushTimeout   = 8 * time.Second
	MaxPerFlush    = 4
	maxAckBytes    = 4 << 10
)

//go:embed receiver_root.pem
var receiverRootPEM []byte

// Uploader posts queued events with normal certificate-chain and IP
// verification against the pinned receiver root. Redirects, proxies and
// insecure TLS are all disabled.
type Uploader struct {
	Client   *http.Client
	Endpoint string
}

func newUploader(pool *x509.CertPool, endpoint string) *Uploader {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   1500 * time.Millisecond,
			KeepAlive: 15 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout:   1500 * time.Millisecond,
		ResponseHeaderTimeout: 1800 * time.Millisecond,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       10 * time.Second,
		// Diagnostic requests are tiny and sequential. The deployed network
		// resets HTTP/2 streams, so keep verified TLS over HTTP/1.1 explicitly.
		ForceAttemptHTTP2: false,
		TLSNextProto:      map[string]func(string, *tls.Conn) http.RoundTripper{},
	}
	return &Uploader{
		Client: &http.Client{
			Transport: transport,
			Timeout:   RequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		Endpoint: endpoint,
	}
}

// NewUploader builds the production uploader from the pinned root certificate.
func NewUploader() (*Uploader, error) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(receiverRootPEM) {
		return nil, errors.New("inspection receiver root unavailable")
	}
	return newUploader(pool, Endpoint), nil
}

type ack struct {
	Accepted bool   `json:"accepted"`
	EventID  string `json:"event_id"`
}

// Send uploads exactly one event. Success requires HTTP 200 plus an explicit
// accepted acknowledgement for the same event id; anything else keeps the
// event queued.
func (u *Uploader) Send(ctx context.Context, event Event) error {
	data, err := Encode(event)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, u.Endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "qqt-inspection/"+Build)
	response, err := u.Client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxAckBytes))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("inspection receiver status %d", response.StatusCode)
	}
	if readErr != nil {
		return readErr
	}
	var result ack
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return errors.New("inspection receiver acknowledgement")
	}
	// Exactly one JSON object: trailing data means the ack is untrusted and
	// the event stays queued.
	if err := decoder.Decode(new(struct{})); !errors.Is(err, io.EOF) {
		return errors.New("inspection receiver acknowledgement trailing data")
	}
	if !result.Accepted {
		return errors.New("inspection receiver rejected event")
	}
	if !strings.EqualFold(result.EventID, event.EventID) {
		return errors.New("inspection receiver acknowledgement mismatch")
	}
	return nil
}

// Flush sends at most MaxPerFlush pending events and removes only the ones the
// receiver acknowledged. It is bounded by FlushTimeout in total and runs under
// a cross-process lock so several helpers cannot post the same queue at once.
func Flush(ctx context.Context, root string) (sent int, err error) {
	store, err := Open(root)
	if err != nil {
		return 0, err
	}
	unlock, err := store.acquireFlushLock()
	if err != nil {
		return 0, err
	}
	defer unlock()

	uploader, err := NewUploader()
	if err != nil {
		return 0, err
	}
	return flushWith(ctx, store, uploader)
}

// flushWith posts at most MaxPerFlush pending events through the given
// uploader and acknowledges only the accepted ones.
func flushWith(ctx context.Context, store *Store, uploader *Uploader) (sent int, err error) {
	pending, err := store.Pending()
	if err != nil || len(pending) == 0 {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, FlushTimeout)
	defer cancel()
	acknowledged := make([]string, 0, MaxPerFlush)
	var failures []string
	for index, event := range pending {
		if index == MaxPerFlush {
			break
		}
		if err := uploader.Send(ctx, event); err != nil {
			failures = append(failures, err.Error())
			break
		}
		acknowledged = append(acknowledged, event.EventID)
	}
	if len(acknowledged) != 0 {
		if err := store.Ack(acknowledged); err != nil {
			return 0, err
		}
		sent = len(acknowledged)
	}
	if len(failures) != 0 {
		return sent, errors.New("inspection upload pending")
	}
	return sent, nil
}

// acquireFlushLock prevents concurrent helper processes from uploading the
// same queue. A stale lock is reclaimed; an active one makes this run a no-op.
func (s *Store) acquireFlushLock() (func(), error) {
	path := s.path("flush.lock")
	deadline := time.Now().Add(300 * time.Millisecond)
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("flush busy")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
