package probe

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
	"qqtang/internal/server/registrationip"
)

func qqt4IPRegistrationServer(t *testing.T, mode string) *Server {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	settings := gmserver.NewSettingsStore("")
	value := settings.Snapshot()
	value.RegistrationMode = mode
	value.RegistrationIPLimit = 1
	value.RegistrationReward = persistence.RegistrationRewardTemplate{Enabled: true, Money: 23}
	if err := settings.Update(value); err != nil {
		t.Fatal(err)
	}
	return &Server{config: Config{GMSettings: settings, RegistrationIP: registrationip.Config{DenyCIDRs: []string{"198.18.0.0/24", "2001:db8:1::/48"}}}, playerStore: store, logWriter: io.Discard}
}

func qqt4IPAuthExchange(t *testing.T, server *Server, remote string, session *connectionSession, frame []byte) (accountauth.Message, bool) {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	_ = a.SetDeadline(time.Now().Add(4 * time.Second))
	_ = b.SetDeadline(time.Now().Add(4 * time.Second))
	done := make(chan bool, 1)
	go func() {
		done <- server.handleAccountAuthMessage(a, session, "ip-test", "127.0.0.1:18000", remote, frame)
	}()
	response := readAuthTestMessage(t, b)
	select {
	case keep := <-done:
		return response, keep
	case <-time.After(4 * time.Second):
		t.Fatal("auth handler did not finish")
	}
	return accountauth.Message{}, false
}

func TestQQT4RegistrationIPRejectsBeforeAnyWrites(t *testing.T) {
	for _, mode := range []string{gmserver.RegistrationDirect, gmserver.RegistrationApproval, "nil-settings"} {
		t.Run(mode, func(t *testing.T) {
			server := qqt4IPRegistrationServer(t, gmserver.RegistrationDirect)
			if mode == "nil-settings" {
				server.config.GMSettings = nil
			} else {
				s := server.config.GMSettings.Snapshot()
				s.RegistrationMode = mode
				if err := server.config.GMSettings.Update(s); err != nil {
					t.Fatal(err)
				}
			}
			for i, remote := range []string{"198.18.0.7:1000", "[::ffff:198.18.0.7]:1001", "[2001:db8:1::7]:1002", "bad-source:1000", "[::]:1000"} {
				uin := uint32(18000 + i)
				result, keep := qqt4IPAuthExchange(t, server, remote, &connectionSession{}, registrationTestFrame(t, uin, "register8"))
				if result.Accepted || keep {
					t.Errorf("blocked %s accepted=%t keep=%t", remote, result.Accepted, keep)
				}
				if _, _, err := server.playerStore.PasswordParameters(t.Context(), uin); err == nil {
					t.Errorf("blocked %s created credentials", remote)
				}
				if profile, err := server.playerStore.Load(t.Context(), uin); !errors.Is(err, sql.ErrNoRows) || profile.Nickname != "" {
					t.Errorf("blocked account profile exists: %+v err=%v", profile, err)
				}
				if state, err := server.playerStore.RegistrationStatus(t.Context(), uin); err != nil || state != "" {
					t.Errorf("blocked request persisted: %q %v", state, err)
				}
			}
			if requests, err := server.playerStore.PendingRegistrations(t.Context()); err != nil || len(requests) != 0 {
				t.Fatalf("blocked pending requests: %+v %v", requests, err)
			}
		})
	}
}

func TestQQT4RegistrationIPUnknownAllowedAndMappedQuotaShared(t *testing.T) {
	server := qqt4IPRegistrationServer(t, gmserver.RegistrationDirect)
	first, _ := qqt4IPAuthExchange(t, server, "198.19.0.7:1000", &connectionSession{}, registrationTestFrame(t, 19001, "register8"))
	if !first.Accepted {
		t.Fatalf("unknown blocked: %+v", first)
	}
	profile, err := server.playerStore.Load(t.Context(), 19001)
	if err != nil || profile.GameInfo.Money != 23 {
		t.Fatalf("ordinary reward changed: %+v %v", profile, err)
	}
	second, _ := qqt4IPAuthExchange(t, server, "[::ffff:198.19.0.7]:1001", &connectionSession{}, registrationTestFrame(t, 19002, "register8"))
	if second.Accepted || !strings.Contains(second.Reason, "上限") {
		t.Fatalf("mapped quota bypass: %+v", second)
	}
	if _, _, err := server.playerStore.PasswordParameters(t.Context(), 19002); err == nil {
		t.Fatal("quota bypass created account")
	}
}

func TestQQT4RegistrationIPDoesNotBanExistingLogin(t *testing.T) {
	server := qqt4IPRegistrationServer(t, gmserver.RegistrationDirect)
	const uin = 19003
	profile := game.DefaultPlayerProfile()
	profile.Nickname = "合成老玩家"
	if err := server.playerStore.CreateAccount(t.Context(), uin, profile, "register8"); err != nil {
		t.Fatal(err)
	}
	session := &connectionSession{}
	hello, _ := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageHello, UIN: uin})
	challenge, _ := qqt4IPAuthExchange(t, server, "198.18.0.8:1000", session, hello)
	if challenge.Type != accountauth.MessageChallenge {
		t.Fatalf("login changed: %+v", challenge)
	}
	proof, err := accountauth.ClientProof([]byte("register8"), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	frame, _ := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof})
	result, _ := qqt4IPAuthExchange(t, server, "198.18.0.8:1000", session, frame)
	if !result.Accepted {
		t.Fatalf("existing account blocked: %+v", result)
	}
}

func TestQQT4RegistrationIPBanWinsAndAuditBounded(t *testing.T) {
	server := qqt4IPRegistrationServer(t, gmserver.RegistrationDirect)
	server.config.RegistrationIP = registrationip.Config{AllowCIDRs: []string{"198.18.0.0/24"}}
	server.ipBans = map[string]persistence.IPBan{"198.18.0.7": {IP: "198.18.0.7", Permanent: true}}
	d := server.registrationIPDecision("[::ffff:198.18.0.7]:1000")
	if !d.Blocked || d.Reason != "gm_ip_ban" {
		t.Fatalf("GM ban bypass: %+v", d)
	}
	var log bytes.Buffer
	server.logWriter = &log
	for i := 0; i < 10000; i++ {
		server.logRegistrationIPDecision("test", "198.18.0.7:1000", 19000, d)
	}
	if count := strings.Count(log.String(), "account_registration_ip_rejected"); count != 1 {
		t.Fatalf("rejection logs unbounded: %d", count)
	}
	if server.registrationIPs.suppressed.Load() != 9999 {
		t.Fatal("suppressed count missing")
	}
}

func TestQQT4RegistrationIPConfigAndConstructor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.json")
	text := `{"registration_ip":{"rules_path":"risk.json","allow_cidrs":["198.19.0.0/24"]},"listeners":[{"name":"game","network":"tcp","address":"127.0.0.1:0","response":{}}]}`
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.RegistrationIP.RulesPath != filepath.Join(dir, "risk.json") {
		t.Fatal("rules path not resolved against config")
	}
	if s, err := New(config); err == nil {
		s.Close()
		t.Fatal("missing rules silently ignored")
	}
	config.RegistrationIP = registrationip.Config{DenyCIDRs: []string{"0.0.0.0/0"}}
	if s, err := New(config); err == nil {
		s.Close()
		t.Fatal("invalid rules silently ignored")
	}
}
