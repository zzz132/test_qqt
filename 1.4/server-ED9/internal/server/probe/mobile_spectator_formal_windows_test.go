package probe

// Explicit opt-in verification of an unchanged formal server executable.
// The supplied directory must already contain an isolated loopback config and
// a copy of the executable. A fresh synthetic database is required.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"qqtang/internal/accountauth"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestMobileFormalBinaryTLSFixture(t *testing.T) {
	root := os.Getenv("QQT_MOBILE_FORMAL_FIXTURE")
	if root == "" {
		t.Skip("explicit isolated formal-binary fixture only")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	inside := func(path string) bool {
		p, err := filepath.Abs(path)
		return err == nil && strings.HasPrefix(strings.ToLower(p), strings.ToLower(root+string(os.PathSeparator)))
	}
	read := func(path string) []byte {
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	if string(read(filepath.Join(root, ".mobile-spectator-isolated-fixture"))) != "QQT-MOBILE-ISOLATED-NO-PLAYERS\n" {
		t.Fatal("explicit isolated-fixture marker is required")
	}
	exe := filepath.Join(root, "runtime", "bin", "qqt-server-local.exe")
	configPath := filepath.Join(root, "configs", "server-directory-local-ui.json")
	var cfg struct {
		Database  string `json:"database_path"`
		GM        string `json:"gm_http_address"`
		Activity  string `json:"activity_content_http_address"`
		Listeners []struct {
			Address string `json:"address"`
		} `json:"listeners"`
		Mobile MobileSpectatorConfig `json:"mobile_spectator"`
	}
	if err = json.Unmarshal(read(configPath), &cfg); err != nil {
		t.Fatal(err)
	}
	if !inside(cfg.Database) {
		t.Fatal("fixture database must stay inside its own root")
	}
	if _, err = os.Stat(cfg.Database); !os.IsNotExist(err) {
		t.Fatal("fixture requires a new database; refusing existing player data")
	}
	loopback := func(address string) bool {
		host, _, e := net.SplitHostPort(address)
		ip := net.ParseIP(host)
		return e == nil && ip != nil && ip.IsLoopback()
	}
	for _, l := range cfg.Listeners {
		if !loopback(l.Address) {
			t.Fatal("non-loopback fixture listener")
		}
	}
	if !loopback(cfg.GM) || !loopback(cfg.Activity) || !loopback(cfg.Mobile.Address) {
		t.Fatal("all fixture endpoints must be loopback")
	}
	resolveConfig := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(configPath), path)
		}
		if !inside(path) {
			t.Fatal("TLS path leaves fixture root")
		}
		return path
	}
	certPath, keyPath := resolveConfig(cfg.Mobile.Certificate), resolveConfig(cfg.Mobile.PrivateKey)
	if _, err = tls.LoadX509KeyPair(certPath, keyPath); err != nil {
		t.Fatal(err)
	}
	binHash := sha256.Sum256(read(exe))
	if h := hex.EncodeToString(binHash[:]); h != "aa7a275547313de21fb3bd45eb3fdf59dff550f3e7a0becbec9b936120d9b84b" && h != "79cc23e02e8988db9783afafe9f99ee5cebd2343d33b6111f5219caef106abce" {
		t.Fatal("unreviewed formal binary")
	}
	store, err := persistence.OpenPlayerStore(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{1, 3} {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(uin)
		profile.Nickname = "隔离旁观测试"
		if uin == 1 {
			profile.Identity = uint32(game.IdentityNetAdmin)
		}
		if err = store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
		if err = store.SetPassword(t.Context(), uin, "Qqt15test"); err != nil {
			t.Fatal(err)
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-config", configPath)
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdout, err := os.Create(filepath.Join(root, "stdout.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	stderr, err := os.Create(filepath.Join(root, "stderr.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	healthy := false
	healthClient := &http.Client{Timeout: time.Second}
	for time.Now().Before(deadline) {
		select {
		case err = <-done:
			finished = true
			t.Fatalf("formal server exited before ready: %v", err)
		default:
		}
		resp, e := healthClient.Get("http://" + cfg.GM + "/gm/api/health")
		if e == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				healthy = true
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !healthy {
		t.Fatal("formal server did not become ready")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(read(certPath)) {
		t.Fatal("public certificate parse")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	request := func(path, token string, body any) (int, []byte) {
		method := http.MethodGet
		var b io.Reader
		if body != nil {
			method = http.MethodPost
			raw, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			b = bytes.NewReader(raw)
		}
		r, e := http.NewRequestWithContext(ctx, method, "https://"+cfg.Mobile.Address+path, b)
		if e != nil {
			t.Fatal(e)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		response, e := client.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer response.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(response.Body, 1024*1024))
		if e != nil {
			t.Fatal(e)
		}
		return response.StatusCode, raw
	}
	login := func(uin uint32) (int, string) {
		code, raw := request("/v1/challenge", "", map[string]any{"uin": uin})
		if code != 200 {
			t.Fatalf("challenge status %d", code)
		}
		var challenge struct {
			Challenge, Nonce, Salt string
			Iterations             uint32
		}
		if e := json.Unmarshal(raw, &challenge); e != nil {
			t.Fatal(e)
		}
		salt, e := hex.DecodeString(challenge.Salt)
		if e != nil {
			t.Fatal(e)
		}
		nonce, e := hex.DecodeString(challenge.Nonce)
		if e != nil {
			t.Fatal(e)
		}
		proof, e := accountauth.ClientProof([]byte("Qqt15test"), salt, challenge.Iterations, nonce, uin)
		if e != nil {
			t.Fatal(e)
		}
		code, raw = request("/v1/login", "", map[string]string{"challenge": challenge.Challenge, "proof": hex.EncodeToString(proof)})
		var session struct{ Token string }
		if code == 200 {
			if e = json.Unmarshal(raw, &session); e != nil {
				t.Fatal(e)
			}
		}
		return code, session.Token
	}
	if code, _ := request("/v1/rooms", "", nil); code != 401 {
		t.Fatalf("anonymous room request status %d", code)
	}
	code, token := login(1)
	if code != 200 || len(token) != 64 {
		t.Fatalf("authorized account login status %d", code)
	}
	if code, _ = request("/v1/rooms", token, nil); code != 200 {
		t.Fatalf("rooms status %d", code)
	}
	if code, _ = login(3); code != 403 {
		t.Fatalf("ordinary account login status %d", code)
	}
	if code, _ = request("/v1/logout", token, map[string]any{}); code != 200 {
		t.Fatalf("logout status %d", code)
	}
	if code, _ = request("/v1/rooms", token, nil); code != 401 {
		t.Fatalf("logged-out token status %d", code)
	}
	kernel := syscall.NewLazyDLL("kernel32.dll")
	name, e := syscall.UTF16PtrFromString(fmt.Sprintf("Local\\QQTangLocalServerStop-%d", cmd.Process.Pid))
	if e != nil {
		t.Fatal(e)
	}
	h, _, e := kernel.NewProc("OpenEventW").Call(2, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		t.Fatal(e)
	}
	ok, _, e := kernel.NewProc("SetEvent").Call(h)
	kernel.NewProc("CloseHandle").Call(h)
	if ok == 0 {
		t.Fatal(e)
	}
	select {
	case err = <-done:
		finished = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("formal server graceful shutdown timed out")
	}
	if sha256.Sum256(read(exe)) != binHash {
		t.Fatal("formal fixture executable changed")
	}
	report := map[string]any{"formal_binary_sha256": hex.EncodeToString(binHash[:]), "tls_verified": true, "authorized_login": true, "ordinary_account_denied": true, "anonymous_denied": true, "logout_revokes_token": true, "graceful_shutdown": true, "server_binary_changed": false, "production_accessed": false, "real_phone_tested": false, "scope": "Unchanged formal binary, fresh synthetic database, loopback HTTPS; no actual game session"}
	raw, _ := json.MarshalIndent(report, "", "  ")
	if err = os.WriteFile(filepath.Join(root, "RESULT.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Log(string(raw))
}
