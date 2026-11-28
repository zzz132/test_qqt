package probe

import (
	"fmt"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/capture"
)

func TestReleaseCompatibilityRejectsOldPreflightLoginAndRegistration(t *testing.T) {
	captures, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = captures.Close() })
	server := &Server{
		config: Config{ClientCompatibility: ClientCompatibilityConfig{
			// A production upgrade retains its older operator configuration.
			MinimumLauncherVersion: launchercompat.CurrentVersion - 1,
		}},
		capture: captures, logWriter: io.Discard,
		authenticationState: newAuthenticationState(),
	}
	server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	registration, err := accountauth.Unmarshal(registrationTestFrame(t, 1_000_777, "register8"))
	if err != nil {
		t.Fatal(err)
	}
	type compatibilityCase struct {
		message  accountauth.Message
		accepted bool
	}
	tests := []compatibilityCase{
		{message: accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: launchercompat.CurrentVersion}, accepted: true},
		{message: accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: launchercompat.CurrentVersion + 1}, accepted: true},
	}
	for version := uint32(0); version < launchercompat.CurrentVersion; version++ {
		if version != 0 {
			tests = append(tests, compatibilityCase{message: accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: version}})
		}
		tests = append(tests, compatibilityCase{message: accountauth.Message{Type: accountauth.MessageHello, UIN: 1_000_777, LauncherVersion: version}})
		oldRegistration := registration
		oldRegistration.LauncherVersion = version
		tests = append(tests, compatibilityCase{message: oldRegistration})
	}
	for _, test := range tests {
		t.Run(fmt.Sprintf("message_%d_version_%d", test.message.Type, test.message.LauncherVersion), func(t *testing.T) {
			serverSide, clientSide := net.Pipe()
			t.Cleanup(func() { _ = serverSide.Close(); _ = clientSide.Close() })
			if err := clientSide.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			session := &connectionSession{}
			callAuthHandler(t, server, serverSide, session, mustAuthFrame(t, test.message))
			result := readAuthTestMessage(t, clientSide)
			wantReason := launchercompat.DefaultUpdateMessage
			if test.accepted {
				wantReason = "ok"
			}
			if result.Type != accountauth.MessageResult || result.Accepted != test.accepted || result.Reason != wantReason {
				t.Fatalf("compatibility result = %+v, want accepted=%t reason=%q", result, test.accepted, wantReason)
			}
			if session.authUIN != 0 || len(session.authNonce) != 0 || server.consumeAccountAuth("127.0.0.1:40000", test.message.UIN) {
				t.Fatal("version check issued a password challenge or login grant")
			}
		})
	}
}
