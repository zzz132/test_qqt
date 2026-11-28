package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/accountauth"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func mobileTestServer(t *testing.T) (*Server, *mobileSpectator, *connectionSession, string) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "mobile.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for uin := uint32(1); uin <= 3; uin++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(uin)
		profile.Nickname = fmt.Sprintf("玩家%d", uin)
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
	s := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	m := newMobileSpectator(s)
	s.mobileSpectator = m
	ownerProfile, _ := store.Load(t.Context(), 2)
	owner := &connectionSession{UIN: 2, Profile: ownerProfile, CurrentGameID: 99, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	if err = s.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := s.worldState().Room(63)
	props := state.Snapshot().Properties
	props.HasPassword = true
	props.Flag |= roomstate.PropertyFlagPassword
	copy(props.Password[:], "private-secret")
	if _, err = state.UpdateProperties(2, props); err != nil {
		t.Fatal(err)
	}
	for seat := byte(1); seat <= roomstate.RoomSeatCount; seat++ {
		if seat != state.Snapshot().Members[0].SeatID {
			if _, err = state.SetSeatLocked(2, seat, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	source := strings.Split(s.executeSpectatorScreenCommand(owner, strings.Fields("screen source")), "|")
	if len(source) != 6 {
		t.Fatal(source)
	}
	return s, m, owner, source[3]
}
func mobileTestRequest(t *testing.T, m *mobileSpectator, path, host, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var data io.Reader
	method := "GET"
	if body != nil {
		raw, _ := json.Marshal(body)
		data = bytes.NewReader(raw)
		method = "POST"
	}
	r := httptest.NewRequest(method, path, data)
	r.RemoteAddr = host
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	m.ServeHTTP(w, r)
	return w
}
func mobileTestLogin(t *testing.T, m *mobileSpectator, uin uint32, host, password string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	c := mobileTestRequest(t, m, "/v1/challenge", host, "", map[string]any{"uin": uin})
	if c.Code != 200 {
		t.Fatal(c.Code, c.Body.String())
	}
	var params struct {
		Challenge, Nonce, Salt string
		Iterations             uint32
	}
	if err := json.Unmarshal(c.Body.Bytes(), &params); err != nil {
		t.Fatal(err)
	}
	salt, _ := hex.DecodeString(params.Salt)
	nonce, _ := hex.DecodeString(params.Nonce)
	proof, err := accountauth.ClientProof([]byte(password), salt, params.Iterations, nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"challenge": params.Challenge, "proof": hex.EncodeToString(proof)}
	return mobileTestRequest(t, m, "/v1/login", host, "", request), request
}
func mobileTestToken(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var v struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Token) != 64 {
		t.Fatal("invalid token")
	}
	return v.Token
}

func TestMobileAuthenticationIndependentReadOnlyAndBounded(t *testing.T) {
	s, m, owner, _ := mobileTestServer(t)
	before, _ := s.playerStore.Load(t.Context(), 1)
	w, loginRequest := mobileTestLogin(t, m, 1, "127.0.0.1:9", "Qqt15test")
	token := mobileTestToken(t, w)
	if owner.transportClosed.Load() || owner.moderationKicked.Load() || owner.liveUIN.Load() != 2 || len(s.liveSessions) != 0 {
		t.Fatal("mobile login mutated primary sessions")
	}
	if _, _, joined := s.worldState().PlayerRoom(1); joined {
		t.Fatal("mobile login created room membership")
	}
	after, _ := s.playerStore.Load(t.Context(), 1)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mobile login grants rewards")
	}
	if w = mobileTestRequest(t, m, "/v1/login", "127.0.0.1:9", "", loginRequest); w.Code != 401 {
		t.Fatal("challenge replay accepted")
	}
	if w = mobileTestRequest(t, m, "/v1/rooms", "192.0.2.1:9", token, nil); w.Code != 401 {
		t.Fatal("foreign network token accepted")
	}
	if w = mobileTestRequest(t, m, "/v1/rooms", "127.0.0.1:9", "", nil); w.Code != 401 {
		t.Fatal("anonymous room listing accepted")
	}
	if w = mobileTestRequest(t, m, "/v1/rooms", "127.0.0.1:9", token, nil); w.Code != 200 || strings.Contains(w.Body.String(), "private-secret") || !strings.Contains(w.Body.String(), `"locked":true`) || !strings.Contains(w.Body.String(), `"capacity":1`) {
		t.Fatal(w.Code, w.Body.String())
	}
	var listing struct {
		FPS int `json:"fps"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	t.Logf("room listing advertised fps=%d", listing.FPS)
	if listing.FPS != 10 {
		t.Errorf("room metadata fps=%d, want 10", listing.FPS)
	}
	if w = mobileTestRequest(t, m, "/v1/join", "127.0.0.1:9", token, map[string]any{"room": 63}); w.Code != 404 {
		t.Fatal("mobile mutation route accepted")
	}
	if w, _ = mobileTestLogin(t, m, 3, "127.0.0.1:9", "Qqt15test"); w.Code != 403 {
		t.Fatal("ordinary player authorized")
	}
	if w, _ = mobileTestLogin(t, m, 1, "127.0.0.1:9", "wrongpass"); w.Code != 401 {
		t.Fatal("wrong password accepted")
	}
	m.mu.Lock()
	m.sessions[token].expires = time.Now().Add(-time.Second)
	m.mu.Unlock()
	if w = mobileTestRequest(t, m, "/v1/rooms", "127.0.0.1:9", token, nil); w.Code != 401 {
		t.Fatal("expired token accepted")
	}
	for i := 0; i < 22; i++ {
		w = mobileTestRequest(t, m, "/v1/challenge", "198.51.100.1:9", "", map[string]any{"uin": 9999})
	}
	if w.Code != 429 {
		t.Fatal("login rate unbounded")
	}
}

func TestMobileLockedFullRoom10FPSStreamAndPermissionRevocation(t *testing.T) {
	s, m, owner, ticket := mobileTestServer(t)
	login, _ := mobileTestLogin(t, m, 1, "127.0.0.1:9", "Qqt15test")
	token := mobileTestToken(t, login)
	httpServer := httptest.NewTLSServer(m)
	defer httpServer.Close()
	client := httpServer.Client()
	req, _ := http.NewRequest("GET", httpServer.URL+"/v1/watch?room=63", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	req = req.WithContext(ctx)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal(response.StatusCode)
	}
	t.Logf("JPEG stream advertised X-QQT-FPS=%s", response.Header.Get("X-QQT-FPS"))
	if got := response.Header.Get("X-QQT-FPS"); got != "10" {
		t.Errorf("X-QQT-FPS=%q, want 10", got)
	}
	if response.Header.Get("Content-Type") != "application/x-qqt-frames" || response.Header.Get("X-QQT-Renderer") != "" {
		t.Fatal("JPEG stream advertised the wrong transport/scene branch")
	}
	source := s.screenGrants[ticket]
	if !m.watching(source, time.Now()) {
		t.Fatal("mobile watcher did not activate publisher")
	}
	if got := s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'Q', nil)); string(got) != "A" {
		t.Fatalf("source idle: %q", got)
	}
	var buffer bytes.Buffer
	_ = jpeg.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, 600, 520)), nil)
	jpegPayload := buffer.Bytes()
	publishDone := make(chan struct{})
	var publishAttempts int
	go func() {
		defer close(publishDone)
		// Independent 40Hz source: server upload/stream pacing, not the test
		// publisher's copy of a production constant, must enforce 10FPS.
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				publishAttempts++
				_ = s.spectatorScreenReply("127.0.0.1:9300", screenRequest(ticket, 'P', jpegPayload))
			}
		}
	}()
	defer func() { cancel(); <-publishDone }()
	read := func() (byte, []byte) {
		var header [5]byte
		if _, err = io.ReadFull(response.Body, header[:]); err != nil {
			t.Fatal(err)
		}
		size := int(binary.BigEndian.Uint32(header[:4]))
		if size < 1 || size > screenMaxJPEG+4097 {
			t.Fatal(size)
		}
		body := make([]byte, size-1)
		if _, err = io.ReadFull(response.Body, body); err != nil {
			t.Fatal(err)
		}
		return header[4], body
	}
	kind, meta := read()
	if kind != 'M' || !bytes.Contains(meta, []byte(`"uin":2`)) || bytes.Contains(meta, []byte("private-secret")) {
		t.Fatalf("bad room metadata %c %s", kind, meta)
	}
	start := time.Now()
	s.screenMu.Lock()
	startSourceSequence := source.sequence
	s.screenMu.Unlock()
	frames := 0
	var seq uint32
	var firstFrame, lastFrame time.Time
	for time.Since(start) < 2*time.Second {
		kind, data := read()
		if kind == 'F' {
			if len(data) < 4 || !bytes.Equal(data[4:], jpegPayload) || binary.BigEndian.Uint32(data[:4]) <= seq {
				t.Fatal("altered/repeated JPEG")
			}
			seq = binary.BigEndian.Uint32(data[:4])
			if firstFrame.IsZero() {
				firstFrame = time.Now()
			}
			lastFrame = time.Now()
			frames++
		} else if kind == 'E' {
			t.Fatal(string(data))
		} else if kind != 'W' {
			t.Fatalf("JPEG stream mixed a scene/metadata packet: %c", kind)
		}
	}
	end := time.Now()
	elapsed := end.Sub(start)
	fps := float64(frames) / elapsed.Seconds()
	s.screenMu.Lock()
	endSourceSequence := source.sequence
	s.screenMu.Unlock()
	t.Logf("10FPS measured start=%s end=%s elapsed=%s frames=%d fps=%.3f source_frames=%d first=%s last=%s publisher_period=25ms",
		start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano), elapsed, frames, fps,
		endSourceSequence-startSourceSequence, firstFrame.UTC().Format(time.RFC3339Nano), lastFrame.UTC().Format(time.RFC3339Nano))
	// Two seconds allows ticker/CI jitter while keeping a clear gap from 15.
	// Metadata/header checks remain hard failures even on an overloaded host.
	if frames < 16 || fps < 8 || fps > 11.5 {
		t.Errorf("unexpected 10fps stream rate: %d in %s (%.3f fps), want 8..11.5", frames, elapsed, fps)
	}
	// Role removal stops an already-open TLS stream, including a staff identity.
	profile, _ := s.playerStore.Load(t.Context(), 1)
	profile.Identity = 0
	if err = s.playerStore.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	for {
		kind, data := read()
		if kind == 'E' {
			if !strings.Contains(string(data), "权限") {
				t.Fatal(string(data))
			}
			break
		}
	}
	cancel()
	<-publishDone
	t.Logf("publisher attempts=%d; permission revoked; JPEG bytes/order and stream separation retained", publishAttempts)
	deadline := time.Now().Add(time.Second)
	for m.watching(source, time.Now()) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if m.watching(source, time.Now()) {
		t.Fatal("closed mobile watch retained")
	}
	if owner.moderationKicked.Load() || owner.transportClosed.Load() {
		t.Fatal("mobile stream kicked PC")
	}
	snapshot, _ := s.worldState().Room(63)
	if len(snapshot.Snapshot().Members) != 1 {
		t.Fatal("mobile consumed a seat")
	}
}

func TestMobilePatrolBanAndReadOnlySameAccount(t *testing.T) {
	s, m, owner, _ := mobileTestServer(t)
	if err := s.playerStore.SetAuthority(t.Context(), 2, persistence.AuthorityInspector); err != nil {
		t.Fatal(err)
	}
	w, _ := mobileTestLogin(t, m, 2, "127.0.0.1:9", "Qqt15test")
	token := mobileTestToken(t, w)
	if owner.liveRoomID.Load() != 63 || owner.moderationKicked.Load() {
		t.Fatal("same-account mobile login changed PC room")
	}
	if err := s.playerStore.ApplyModerationBan(t.Context(), 2, 1, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if w = mobileTestRequest(t, m, "/v1/rooms", "127.0.0.1:9", token, nil); w.Code != 403 {
		t.Fatal("banned mobile account still authorized")
	}
}
