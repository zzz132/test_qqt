package gm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"crypto/rand"
	"encoding/base64"
)

// fastTestCredentials keeps the PBKDF2 iteration count at the minimum the
// verifier still accepts so the regression can exercise real derivations
// without a multi-second test.
func fastTestCredentials(t *testing.T, username, password string) *Credentials {
	t.Helper()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	credentials := &Credentials{
		SchemaVersion: authSchemaVersion,
		Username:      username,
		Iterations:    100_000,
		Salt:          base64.StdEncoding.EncodeToString(salt),
	}
	credentials.PasswordHash = base64.StdEncoding.EncodeToString(deriveKey([]byte(password), salt, credentials.Iterations, derivedKeyBytes))
	if err := credentials.Validate(); err != nil {
		t.Fatal(err)
	}
	return credentials
}

// The real Handler path must accept an ordinary first GM login. An integer
// division bug in the per-source failure budget previously rejected every
// uncached login with 429.
func TestGMHandlerAcceptsFirstLoginAndCachesIt(t *testing.T) {
	server := &Server{credentials: fastTestCredentials(t, "admin", "correct-horse")}
	handler := server.Handler()

	login := func() int {
		request := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
		request.SetBasicAuth("admin", "correct-horse")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	if code := login(); code != http.StatusOK {
		t.Fatalf("first GM login = %d, want 200", code)
	}
	if attempts := server.authVerifyAttempts.Load(); attempts != 1 {
		t.Fatalf("first login derivations = %d, want 1", attempts)
	}
	if code := login(); code != http.StatusOK {
		t.Fatalf("cached GM login = %d, want 200", code)
	}
	if attempts := server.authVerifyAttempts.Load(); attempts != 1 {
		t.Fatalf("cached login paid another derivation: %d", attempts)
	}
}

// Oversized and malformed credentials must be refused before the expensive
// derivation, and the refusal must not consume the failure budget.
func TestGMHandlerRejectsCredentialShapeBeforeVerify(t *testing.T) {
	server := &Server{credentials: fastTestCredentials(t, "admin", "correct-horse")}
	handler := server.Handler()

	oversized := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
	oversized.Header.Set("Authorization", "Basic "+strings.Repeat("A", gmMaxAuthorizationBytes))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, oversized)
	if response.Code == http.StatusOK {
		t.Fatal("oversized Authorization was accepted")
	}

	longPassword := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
	longPassword.SetBasicAuth("admin", strings.Repeat("p", 300))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, longPassword)
	if response.Code == http.StatusOK {
		t.Fatal("300-byte password was accepted")
	}

	longUser := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
	longUser.SetBasicAuth(strings.Repeat("u", 80), "correct-horse")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, longUser)
	if response.Code == http.StatusOK {
		t.Fatal("80-byte username was accepted")
	}

	if attempts := server.authVerifyAttempts.Load(); attempts != 0 {
		t.Fatalf("rejected credential shapes reached the verifier %d times", attempts)
	}
}

// A wrong-password flood must stop at the per-source budget instead of paying
// one PBKDF2 per request, and the refusal must be a retryable 429.
func TestGMWrongPasswordFloodStopsBeforeVerifier(t *testing.T) {
	server := &Server{credentials: fastTestCredentials(t, "admin", "correct-horse")}
	handler := server.Handler()

	for attempt := 0; attempt < gmAuthFailureBurst; attempt++ {
		request := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
		request.SetBasicAuth("admin", fmt.Sprintf("wrong-%03d", attempt))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("wrong password %d = %d, want 401", attempt, response.Code)
		}
	}
	if attempts := server.authVerifyAttempts.Load(); attempts != gmAuthFailureBurst {
		t.Fatalf("wrong-password derivations = %d, want %d", attempts, gmAuthFailureBurst)
	}
	for attempt := 0; attempt < 32; attempt++ {
		request := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
		request.SetBasicAuth("admin", fmt.Sprintf("flood-%03d", attempt))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusTooManyRequests {
			t.Fatalf("flood attempt %d = %d, want 429", attempt, response.Code)
		}
		if response.Header().Get("Retry-After") == "" {
			t.Fatal("429 without Retry-After")
		}
	}
	if attempts := server.authVerifyAttempts.Load(); attempts != gmAuthFailureBurst {
		t.Fatalf("flood reached the verifier: %d derivations", attempts)
	}
}

// A full table of sources that still owe failures must refuse an unknown
// source (fail closed) instead of silently handing it an untracked allowance,
// and the debt must clear by refill time rather than idling for the whole TTL.
func TestGMAuthGuardFailsClosedWhenFailureTableIsFull(t *testing.T) {
	guard := gmAuthGuard{}
	now := time.Now()
	// Drain one source completely and fill the rest of the table with sources
	// that are still inside their failure window.
	for attempt := 0; attempt < gmAuthFailureBurst; attempt++ {
		guard.recordFailure("198.51.0.0", now)
	}
	for index := 1; index < gmFailureTableCapacity; index++ {
		guard.recordFailure(fmt.Sprintf("198.51.%d.%d", index/256, index%256), now)
	}
	if guard.allowAttempt("203.0.113.9", now) {
		t.Fatal("unknown source was admitted while the failure table was full")
	}
	if guard.allowAttempt("198.51.0.0", now) {
		t.Fatal("a source that still owes failures was admitted")
	}
	// The per-source failure budget refills in minutes; after that the slot is
	// debt-free and an unknown source may be admitted again.
	later := now.Add(gmFailureIdleTTL + time.Minute)
	if !guard.allowAttempt("203.0.113.9", later) {
		t.Fatal("source stayed locked out after its debt cleared")
	}
}

// Root review: a source that exhausted its own failure budget must not keep
// consuming the process-wide attempt rate, and a fresh source's first uncached
// login must still succeed (the success cache cannot mask this).
func TestGMExhaustedSourceDoesNotDrainGlobalAttempts(t *testing.T) {
	server := &Server{credentials: fastTestCredentials(t, "admin", "correct-horse")}
	handler := server.Handler()
	request := func(remote, password string) int {
		req := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
		req.RemoteAddr = remote
		req.SetBasicAuth("admin", password)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder.Code
	}
	for attempt := 0; attempt < 200; attempt++ {
		code := request("203.0.113.50:1000", fmt.Sprintf("wrong-%03d", attempt))
		if code != http.StatusUnauthorized && code != http.StatusTooManyRequests {
			t.Fatalf("abusive attempt %d = %d", attempt, code)
		}
	}
	if attempts := server.authVerifyAttempts.Load(); attempts != gmAuthFailureBurst {
		t.Fatalf("abusive source reached the verifier %d times", attempts)
	}
	if code := request("203.0.113.60:1000", "correct-horse"); code != http.StatusOK {
		t.Fatalf("fresh source first login = %d, want 200", code)
	}
}
