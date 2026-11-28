package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/tooling/winlaunch"
)

// This fixture follows the existing main_test.go loopback challenge pattern.
// It never invokes run, a remote setter, native Login/SSO, or a user database.
// Only a generated verifier in t.TempDir and one owned loopback socket are used.
type s12AuthObservation struct {
	hello    accountauth.Message
	proof    accountauth.Message
	nonce    []byte
	key      []byte
	accepted bool
	err      error
}

type s12OwnedAuth struct {
	address    string
	seen       chan s12AuthObservation
	done       chan error
	closed     chan struct{}
	mu         sync.Mutex
	connection net.Conn
	closing    bool
}

func s12OwnedVerifier(t *testing.T) accountauth.Verifier {
	t.Helper()
	verifier, err := accountauth.NewVerifier(accountauth.DefaultPassword)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(verifier.StoredKey)
	encoded, err := json.Marshal(verifier)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(encoded)
	path := filepath.Join(t.TempDir(), "owned-verifier.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(stored)
	var copied accountauth.Verifier
	if err := json.Unmarshal(stored, &copied); err != nil {
		t.Fatal(err)
	}
	if err := copied.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(copied.StoredKey) })
	return copied
}

func s12StartOwnedAuth(t *testing.T, verifier accountauth.Verifier, invalidProfile bool) *s12OwnedAuth {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tcp, ok := listener.(*net.TCPListener); ok {
		if err := tcp.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			listener.Close()
			t.Fatal(err)
		}
	}
	nonce := make([]byte, accountauth.NonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		listener.Close()
		t.Fatal(err)
	}
	fixture := &s12OwnedAuth{
		address: listener.Addr().String(),
		seen:    make(chan s12AuthObservation, 1),
		done:    make(chan error, 1),
		closed:  make(chan struct{}),
	}
	t.Cleanup(func() {
		listener.Close()
		fixture.mu.Lock()
		fixture.closing = true
		connection := fixture.connection
		fixture.mu.Unlock()
		if connection != nil {
			connection.Close()
		}
		select {
		case <-fixture.closed:
			// A failing setter may return before observation(t) consumes this
			// buffered result. After joining, clear that otherwise unowned key.
			select {
			case pending := <-fixture.seen:
				clear(pending.key)
				clear(pending.proof.Proof)
			default:
			}
		case <-time.After(12 * time.Second):
			t.Error("owned loopback server did not stop during cleanup")
		}
	})
	go func() {
		observation := s12AuthObservation{nonce: nonce}
		published := false
		var finalErr error
		defer func() {
			if !published {
				observation.err = finalErr
				fixture.seen <- observation
			}
			fixture.done <- finalErr
			close(fixture.closed)
		}()
		connection, err := acceptAfterProbe(listener)
		if err != nil {
			finalErr = err
			return
		}
		defer connection.Close()
		fixture.mu.Lock()
		fixture.connection = connection
		closing := fixture.closing
		fixture.mu.Unlock()
		if closing {
			finalErr = errors.New("owned loopback server closed before authentication")
			return
		}
		if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			finalErr = err
			return
		}
		observation.hello, err = readAuthMessage(connection)
		if err != nil {
			finalErr = err
			return
		}
		if observation.hello.Type != accountauth.MessageHello || observation.hello.UIN != 1_000_001 ||
			observation.hello.LauncherVersion != launchercompat.CurrentVersion {
			finalErr = errors.New("owned server did not receive the current compatibility account Hello")
			return
		}
		write := func(message accountauth.Message) error {
			frame, err := accountauth.Marshal(message)
			if err != nil {
				return err
			}
			_, err = io.Copy(connection, bytes.NewReader(frame))
			clear(frame)
			return err
		}
		if err := write(accountauth.Message{
			Type: accountauth.MessageChallenge, UIN: observation.hello.UIN,
			Iterations: verifier.Iterations, Salt: verifier.Salt, Nonce: nonce,
		}); err != nil {
			finalErr = err
			return
		}
		observation.proof, err = readAuthMessage(connection)
		if err != nil {
			finalErr = err
			return
		}
		if observation.proof.Type != accountauth.MessageProof || observation.proof.UIN != observation.hello.UIN {
			finalErr = errors.New("owned server received an invalid proof identity")
			return
		}
		observation.key, observation.accepted = accountauth.VerifyProofWithSessionKey(
			verifier, nonce, observation.hello.UIN, observation.proof.Proof)
		// Publish only after the real production verifier has decided. The inert
		// setter can then check the same key without any unsynchronized sharing.
		fixture.seen <- observation
		published = true
		result := accountauth.Message{Type: accountauth.MessageResult, Accepted: observation.accepted, Reason: "owned account rejected"}
		if observation.accepted {
			result.Reason = ""
			if !invalidProfile {
				result.Nickname = "owned-s03"
				result.Gender = 1
			}
		}
		finalErr = write(result)
	}()
	return fixture
}

func (fixture *s12OwnedAuth) observation(t *testing.T) s12AuthObservation {
	t.Helper()
	select {
	case seen := <-fixture.seen:
		if seen.err != nil {
			t.Fatal(seen.err)
		}
		t.Cleanup(func() {
			clear(seen.key)
			clear(seen.proof.Proof)
		})
		return seen
	case <-time.After(12 * time.Second):
		t.Fatal("owned loopback proof observation timed out")
		return s12AuthObservation{}
	}
}

func (fixture *s12OwnedAuth) finished(t *testing.T) {
	t.Helper()
	select {
	case err := <-fixture.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("owned loopback server did not finish")
	}
}

func s12Zero(data []byte) bool {
	for _, value := range data {
		if value != 0 {
			return false
		}
	}
	return true
}

func s12CheckMaterial(uin uint32, key, material []byte, seen s12AuthObservation, verifier accountauth.Verifier) error {
	if !seen.accepted || seen.hello.LauncherVersion != launchercompat.CurrentVersion || seen.hello.UIN != uin ||
		len(key) != accountauth.KeySize || !bytes.Equal(key, seen.key) {
		return errors.New("inert setter did not receive the real accepted current compatibility proof key")
	}
	identity, err := accountauth.AdventureSessionID(seen.key)
	if err != nil {
		return err
	}
	if len(material) != 56 || string(material[:4]) != "QSA1" ||
		binary.LittleEndian.Uint32(material[4:8]) != uin ||
		!bytes.Equal(material[8:40], seen.key) || !bytes.Equal(material[40:56], identity[:]) {
		return errors.New("inert setter did not receive the unchanged exact 56-byte QSA1 layout")
	}
	if bytes.Equal(key, seen.proof.Proof) || bytes.Equal(key, verifier.StoredKey) {
		return errors.New("private session key was confused with public proof or stored verifier")
	}
	return nil
}

func TestS12FreshProofMaterialPrecedesSSO(t *testing.T) {
	verifier := s12OwnedVerifier(t)
	var firstKey, firstProof, firstNonce []byte
	var firstIdentity [16]byte
	defer func() {
		clear(firstKey)
		clear(firstProof)
	}()
	for login := 0; login < 2; login++ {
		contentVersion := fmt.Sprintf("%064x", login+1)
		fixture := s12StartOwnedAuth(t, verifier, false)
		password := []byte(accountauth.DefaultPassword)
		var seen s12AuthObservation
		var keyAlias, materialAlias []byte
		var events []string
		setterCalls := 0
		profile, err := authenticateAndInstallLocalAccount(fixture.address,
			winlaunch.LocalLoginCredential{UIN: 1_000_001, Password: password},
			func(uin uint32, key []byte) error {
				setterCalls++
				events = append(events, "setter.enter")
				if !s12Zero(password) {
					return errors.New("password was not cleared before the installer")
				}
				seen = fixture.observation(t)
				material, err := accountauth.AdventureSessionMaterial(uin, key)
				if err != nil {
					return err
				}
				defer clear(material)
				keyAlias, materialAlias = key, material
				if err := s12CheckMaterial(uin, key, material, seen, verifier); err != nil {
					return err
				}
				material[8] ^= 1
				if !bytes.Equal(key, seen.key) {
					return errors.New("QSA1 encoder did not own its key copy")
				}
				material[8] ^= 1
				events = append(events, "setter.accepted")
				return nil // Inert stand-in for mandatory transport success only.
			}, shopOptions{content: contentVersion})
		fixture.finished(t)
		if seen.hello.ContentVersion != contentVersion {
			t.Fatal("resource version was lost between ordered authentication and Hello")
		}
		if err != nil {
			t.Fatal(err)
		}
		if setterCalls != 1 || !profile.adventureInstalled || !profile.Accepted ||
			profile.Nickname != "owned-s03" || profile.Gender != 1 || profile.sessionKey != nil ||
			!s12Zero(password) || !s12Zero(keyAlias) || !s12Zero(materialAlias) {
			t.Fatal("successful ordering left private material or published an invalid gate")
		}
		identity, err := accountauth.AdventureSessionID(seen.key)
		if err != nil {
			t.Fatal(err)
		}
		if login == 0 {
			firstIdentity = identity
			firstKey = append([]byte(nil), seen.key...)
			firstProof = append([]byte(nil), seen.proof.Proof...)
			firstNonce = append([]byte(nil), seen.nonce...)
		} else {
			if bytes.Equal(firstNonce, seen.nonce) || bytes.Equal(firstKey, seen.key) || firstIdentity == identity {
				t.Fatal("fresh challenge reused the previous private login identity")
			}
			if recovered, accepted := accountauth.VerifyProofWithSessionKey(verifier, seen.nonce, 1_000_001, firstProof); accepted || recovered != nil {
				clear(recovered)
				t.Fatal("fresh challenge accepted the previous proof")
			}
		}
		serialized, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(serialized, []byte(base64.StdEncoding.EncodeToString(seen.key))) ||
			bytes.Contains(serialized, []byte("sessionKey")) || bytes.Contains(serialized, []byte("adventureInstalled")) {
			t.Fatal("private key or local gate was exposed in a serialized profile")
		}
		ssos := 0
		_, err = replayAuthenticatedSSO(profile, func() (winlaunch.SSOMessageReplayResult, error) {
			ssos++
			if !s12Zero(keyAlias) || !s12Zero(materialAlias) || !s12Zero(password) {
				return winlaunch.SSOMessageReplayResult{}, errors.New("SSO ran before source material was cleared")
			}
			events = append(events, "SSO.success")
			return winlaunch.SSOMessageReplayResult{}, nil // Explicit synthetic SSO.
		})
		if err != nil || ssos != 1 || !reflect.DeepEqual(events, []string{"setter.enter", "setter.accepted", "SSO.success"}) {
			t.Fatal("synthetic SSO did not follow the completed mandatory setter")
		}
	}
}

func TestS12AuthRejectionAndActivationFailureStayDistinct(t *testing.T) {
	verifier := s12OwnedVerifier(t)
	for _, test := range []struct {
		name           string
		password       string
		invalidProfile bool
		setterFailure  bool
	}{
		{name: "wrong_password", password: "654321"},
		{name: "invalid_accepted_profile", password: accountauth.DefaultPassword, invalidProfile: true},
		{name: "mandatory_setter_failed", password: accountauth.DefaultPassword, setterFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := s12StartOwnedAuth(t, verifier, test.invalidProfile)
			password := []byte(test.password)
			failure := errors.New("owned inert mandatory transport failure")
			setterCalls := 0
			var keyAlias, materialAlias []byte
			profile, err := authenticateAndInstallLocalAccount(fixture.address,
				winlaunch.LocalLoginCredential{UIN: 1_000_001, Password: password},
				func(uin uint32, key []byte) error {
					setterCalls++
					if !s12Zero(password) {
						return errors.New("password remained live at the failed installer")
					}
					material, encodeErr := accountauth.AdventureSessionMaterial(uin, key)
					if encodeErr != nil {
						return encodeErr
					}
					defer clear(material)
					keyAlias, materialAlias = key, material
					return failure
				})
			seen := fixture.observation(t)
			fixture.finished(t)
			if err == nil || profile.adventureInstalled || profile.sessionKey != nil ||
				!s12Zero(password) || !s12Zero(keyAlias) || !s12Zero(materialAlias) {
				t.Fatal("failed attempt published an installed gate or retained private material")
			}
			var activation *adventureActivationError
			if errors.As(err, &activation) != test.setterFailure {
				t.Fatal("authentication rejection and fatal installer failure were conflated")
			}
			if test.setterFailure {
				if setterCalls != 1 || !seen.accepted || !errors.Is(err, failure) ||
					err.Error() != "activate authenticated adventure client: owned inert mandatory transport failure" {
					t.Fatal("mandatory installer failure lost its original fatal identity")
				}
			} else if setterCalls != 0 {
				t.Fatal("rejected authentication or invalid profile invoked the installer")
			}
			ssos := 0
			if _, replayErr := replayAuthenticatedSSO(profile, func() (winlaunch.SSOMessageReplayResult, error) {
				ssos++
				return winlaunch.SSOMessageReplayResult{}, nil
			}); replayErr == nil || ssos != 0 {
				t.Fatal("failed authentication/installation reached SSO")
			}
		})
	}
}

func TestS12RejectedPasswordAllowsFreshRetryAndOriginalSSOAttempts(t *testing.T) {
	verifier := s12OwnedVerifier(t)
	rejected := s12StartOwnedAuth(t, verifier, false)
	wrong := []byte("654321")
	_, err := authenticateAndInstallLocalAccount(rejected.address,
		winlaunch.LocalLoginCredential{UIN: 1_000_001, Password: wrong},
		func(uint32, []byte) error { return errors.New("rejected proof called installer") })
	old := rejected.observation(t)
	rejected.finished(t)
	var activation *adventureActivationError
	if err == nil || errors.As(err, &activation) || old.accepted || !s12Zero(wrong) {
		t.Fatal("password rejection is not retryable authentication failure")
	}
	fresh := s12StartOwnedAuth(t, verifier, false)
	password := []byte(accountauth.DefaultPassword)
	var seen s12AuthObservation
	setterCalls := 0
	profile, err := authenticateAndInstallLocalAccount(fresh.address,
		winlaunch.LocalLoginCredential{UIN: 1_000_001, Password: password},
		func(uin uint32, key []byte) error {
			setterCalls++
			seen = fresh.observation(t)
			material, err := accountauth.AdventureSessionMaterial(uin, key)
			if err != nil {
				return err
			}
			defer clear(material)
			return s12CheckMaterial(uin, key, material, seen, verifier)
		})
	fresh.finished(t)
	if err != nil || setterCalls != 1 || bytes.Equal(old.nonce, seen.nonce) || !s12Zero(password) {
		t.Fatal("rejected proof prevented a fresh successful password attempt")
	}
	deliveryFailure := errors.New("owned synthetic callback not yet delivered")
	ssos := 0
	for attempt := 1; attempt <= 6; attempt++ {
		_, err := replayAuthenticatedSSO(profile, func() (winlaunch.SSOMessageReplayResult, error) {
			ssos++
			if ssos < 6 {
				return winlaunch.SSOMessageReplayResult{}, deliveryFailure
			}
			return winlaunch.SSOMessageReplayResult{}, nil
		})
		if (attempt < 6 && !errors.Is(err, deliveryFailure)) || (attempt == 6 && err != nil) {
			t.Fatal("installed gate altered the original retryable SSO delivery result")
		}
	}
	if ssos != 6 || setterCalls != 1 {
		t.Fatal("SSO retry consumed the installed gate or reinstalled private material")
	}
}

func TestS12NoInstalledGateCannotDeliverSSO(t *testing.T) {
	for _, profile := range []installedAuthenticatedAccount{
		{},
		{authenticatedAccount: authenticatedAccount{Message: accountauth.Message{Accepted: true, Nickname: "owned"}}},
	} {
		calls := 0
		_, err := replayAuthenticatedSSO(profile, func() (winlaunch.SSOMessageReplayResult, error) {
			calls++
			return winlaunch.SSOMessageReplayResult{}, nil
		})
		if err == nil || calls != 0 {
			t.Fatal("profile acceptance alone bypassed mandatory material installation")
		}
	}
}

func TestS12ProductionMainUsesOrderingAndOriginalDeliveryArguments(t *testing.T) {
	// This is a source-caller contract, not execution of run or a native API.
	// It prevents a green helper test from certifying an unused helper.
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, "main.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	var run *ast.FuncDecl
	for _, declaration := range parsed.Decls {
		if fn, ok := declaration.(*ast.FuncDecl); ok && fn.Name.Name == "run" {
			run = fn
		}
	}
	if run == nil {
		t.Fatal("production run caller is missing")
	}
	text := func(node ast.Node) string {
		var out bytes.Buffer
		if err := format.Node(&out, files, node); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	var authCalls, rawAuthCalls, guardedSSO, rawReplayCalls, fatalBranches, replayArmCalls, replayDeliverCalls int
	ast.Inspect(run.Body, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.CallExpr:
			switch text(x.Fun) {
			case "authenticateAndInstallLocalAccount":
				authCalls++
				if len(x.Args) != 4 || text(x.Args[0]) != "config.authAddress" || text(x.Args[1]) != "credential" || !strings.Contains(text(x.Args[3]), "config.contentVersion") {
					t.Fatal("production ordering caller changed authentication arguments")
				}
				installer, ok := x.Args[2].(*ast.FuncLit)
				if !ok || len(installer.Body.List) != 2 {
					t.Fatal("production installer is not the exact narrow native callback")
				}
				validation, ok := installer.Body.List[0].(*ast.IfStmt)
				if !ok || text(validation.Init) != "err := shopInstaller.VerifyKeyReceiver(config.attachTimeout)" || text(validation.Cond) != "err != nil" || len(validation.Body.List) != 1 || text(validation.Body.List[0]) != "return err" {
					t.Fatal("the master key receiver must be verified before the first native setter")
				}
				if text(installer.Body.List[1]) != "return winlaunch.InstallAdventureSession(config.pid, uin, key, config.attachTimeout)" {
					t.Fatal("production installer changed PID/key/timeout routing")
				}
			case "authenticateLocalAccount":
				rawAuthCalls++
			case "winlaunch.ReplaySSOFailureMessage":
				rawReplayCalls++
			case "override.ArmReplay":
				replayArmCalls++
			case "replay.Deliver":
				replayDeliverCalls++
			case "replayAuthenticatedSSO":
				guardedSSO++
				if len(x.Args) != 2 || text(x.Args[0]) != "authenticatedProfile" {
					t.Fatal("production SSO guard does not use its installed profile")
				}
				deliver, ok := x.Args[1].(*ast.FuncLit)
				if !ok {
					t.Fatal("production successful SSO delivery must run inside its authentication guard")
				}
				arm, send := 0, 0
				ast.Inspect(deliver.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if ok && text(call) == "override.ArmReplay(copyDataID, failurePayload)" {
						arm++
					}
					if ok && text(call) == "replay.Deliver(max(config.deliveryTimeout, config.attachTimeout), config.deliveryTimeout)" {
						send++
					}
					return true
				})
				if arm != 1 || send != 1 {
					t.Fatal("the authenticated callback must arm and deliver one receiver-owned replay")
				}
			}
		case *ast.IfStmt:
			if text(x.Cond) == "errors.As(authErr, &activationErr)" && len(x.Body.List) == 1 && text(x.Body.List[0]) == "return fail(authErr)" {
				fatalBranches++
			}
		}
		return true
	})
	if authCalls != 1 || rawAuthCalls != 0 || guardedSSO != 1 || rawReplayCalls != 1 || fatalBranches != 1 || replayArmCalls != 1 || replayDeliverCalls != 1 {
		t.Fatalf("production ordering call shape mismatch: auth=%d rawAuth=%d guardedSSO=%d rawReplay=%d fatal=%d arm=%d deliver=%d", authCalls, rawAuthCalls, guardedSSO, rawReplayCalls, fatalBranches, replayArmCalls, replayDeliverCalls)
	}
}
