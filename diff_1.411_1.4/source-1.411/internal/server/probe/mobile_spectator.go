package probe

// The mobile adapter is read-only and has its own credentials and sessions.
// It never enters the legacy lobby, replaces a PC login, or joins a match.
import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"qqtang/internal/accountauth"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/persistence"
)

type MobileSpectatorConfig struct {
	Address     string `json:"address"`
	Certificate string `json:"certificate"`
	PrivateKey  string `json:"private_key"`
}
type mobileChallenge struct {
	uin     uint32
	host    string
	nonce   []byte
	expires time.Time
	known   bool
}
type mobileSession struct {
	uin           uint32
	host          string
	expires, seen time.Time
	watch         *mobileWatch
}
type mobileWatch struct {
	scene  bool
	source *spectatorScreenGrant
	seen   time.Time
	cancel context.CancelFunc
}
type mobileRate struct {
	since time.Time
	count int
}
type mobileSpectator struct {
	server     *Server
	http       *http.Server
	mu         sync.Mutex
	challenges map[string]mobileChallenge
	sessions   map[string]*mobileSession
	rates      map[string]mobileRate
}

func newMobileSpectator(s *Server) *mobileSpectator {
	return &mobileSpectator{server: s, challenges: make(map[string]mobileChallenge), sessions: make(map[string]*mobileSession), rates: make(map[string]mobileRate)}
}

func (s *Server) startMobileSpectator(ctx context.Context) error {
	c := s.config.MobileSpectator
	if s.playerStore == nil || c.Address == "" || c.Certificate == "" || c.PrivateKey == "" {
		return fmt.Errorf("mobile_spectator requires database, address, certificate and private_key")
	}
	if _, _, err := net.SplitHostPort(c.Address); err != nil {
		return fmt.Errorf("mobile_spectator.address: %w", err)
	}
	cert, err := tls.LoadX509KeyPair(c.Certificate, c.PrivateKey)
	if err != nil {
		return fmt.Errorf("mobile spectator TLS: %w", err)
	}
	listener, err := net.Listen("tcp", c.Address)
	if err != nil {
		return fmt.Errorf("mobile spectator listen: %w", err)
	}
	m := newMobileSpectator(s)
	m.http = &http.Server{Handler: s.requestLimitHTTP(m), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192, BaseContext: func(net.Listener) context.Context { return ctx }}
	s.mobileSpectator = m
	s.closers = append(s.closers, listener)
	s.addresses = append(s.addresses, BoundAddress{Name: "mobile-spectator", Network: "https", Address: listener.Addr().String()})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		limited := s.limitedHTTPListenerFor(listener, httpListenerMobile)
		err := m.http.Serve(tls.NewListener(limited, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}}))
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
			s.recordError(fmt.Errorf("mobile spectator serve: %w", err))
		}
	}()
	return nil
}
func (m *mobileSpectator) close() error {
	m.mu.Lock()
	for _, v := range m.sessions {
		if v.watch != nil {
			v.watch.cancel()
		}
	}
	clear(m.sessions)
	m.mu.Unlock()
	if m.http == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := m.http.Shutdown(ctx); err != nil {
		_ = m.http.Close()
		return err
	}
	return nil
}
func mobileSecret() string {
	var v [32]byte
	if _, err := rand.Read(v[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(v[:])
}
func mobileJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func mobileError(w http.ResponseWriter, code int, message string) {
	mobileJSON(w, code, map[string]string{"error": message})
}
func mobileDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(v) != nil {
		mobileError(w, 400, "请求格式错误")
		return false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		mobileError(w, 400, "请求格式错误")
		return false
	}
	return true
}

// Called with m.mu held. State remains bounded even for failed logins.
func (m *mobileSpectator) prune(now time.Time) {
	for k, v := range m.challenges {
		if !now.Before(v.expires) {
			delete(m.challenges, k)
		}
	}
	for k, v := range m.sessions {
		if !now.Before(v.expires) || now.Sub(v.seen) > 2*time.Minute {
			if v.watch != nil {
				v.watch.cancel()
			}
			delete(m.sessions, k)
		}
	}
	for k, v := range m.rates {
		if now.Sub(v.since) > time.Minute {
			delete(m.rates, k)
		}
	}
}
func (m *mobileSpectator) allowLogin(host string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.prune(now)
	v := m.rates[host]
	if v.since.IsZero() {
		if len(m.rates) >= 2048 {
			return false
		}
		v.since = now
	}
	v.count++
	m.rates[host] = v
	return v.count <= 20
}
func (m *mobileSpectator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if m.server.ipBanActive(r.RemoteAddr, time.Now()) {
		mobileError(w, 403, "当前网络已被禁止连接")
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/challenge":
		m.challenge(w, r)
	case "POST /v1/login":
		m.login(w, r)
	case "GET /v1/rooms":
		if _, _, ok := m.authenticate(w, r); ok {
			rooms, err := m.rooms(r.Context())
			if err != nil {
				mobileError(w, 503, "房间资料暂不可用")
			} else {
				mobileJSON(w, 200, map[string]any{"rooms": rooms, "fps": 10})
			}
		}
	case "GET /v1/watch":
		m.watch(w, r)
	case "POST /v1/logout":
		token, v, ok := m.authenticate(w, r)
		if ok {
			m.mu.Lock()
			if v.watch != nil {
				v.watch.cancel()
			}
			delete(m.sessions, token)
			m.mu.Unlock()
			mobileJSON(w, 200, map[string]bool{"ok": true})
		}
	default:
		mobileError(w, 404, "没有这个旁观功能")
	}
}
func (m *mobileSpectator) challenge(w http.ResponseWriter, r *http.Request) {
	host := remoteHost(r.RemoteAddr)
	if !m.allowLogin(host) {
		mobileError(w, 429, "尝试过于频繁，请稍后再试")
		return
	}
	var request struct {
		UIN uint32 `json:"uin"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if request.UIN == 0 {
		mobileError(w, 400, "请输入正确的账号")
		return
	}
	iterations, salt, err := m.server.playerStore.PasswordParameters(r.Context(), request.UIN)
	known := err == nil
	if !known {
		iterations = accountauth.DefaultIterations
		salt = make([]byte, accountauth.SaltSize)
		if _, err = rand.Read(salt); err != nil {
			mobileError(w, 503, "登录暂不可用")
			return
		}
	}
	nonce := make([]byte, accountauth.NonceSize)
	if _, err = rand.Read(nonce); err != nil {
		mobileError(w, 503, "登录暂不可用")
		return
	}
	id := mobileSecret()
	if id == "" {
		mobileError(w, 503, "登录暂不可用")
		return
	}
	m.mu.Lock()
	m.prune(time.Now())
	if len(m.challenges) >= 1024 {
		m.mu.Unlock()
		mobileError(w, 503, "登录繁忙，请稍后再试")
		return
	}
	m.challenges[id] = mobileChallenge{uin: request.UIN, host: host, nonce: nonce, expires: time.Now().Add(45 * time.Second), known: known}
	m.mu.Unlock()
	mobileJSON(w, 200, map[string]any{"challenge": id, "nonce": hex.EncodeToString(nonce), "salt": hex.EncodeToString(salt), "iterations": iterations})
}
func (m *mobileSpectator) permission(ctx context.Context, uin uint32) (string, error) {
	authority, err := m.server.patrolWatchAuthority(uin)
	if err != nil {
		return "", err
	}
	if err = m.server.checkBindingAccountBan(uin); err != nil {
		return "", err
	}
	automatic, err := m.server.playerStore.Moderation(ctx, uin)
	if err != nil {
		return "", err
	}
	if automatic.BannedUntil > time.Now().Unix() {
		return "", fmt.Errorf("banned")
	}
	state, err := m.server.playerStore.ManualModeration(ctx, uin)
	if err != nil {
		return "", err
	}
	if state.Permanent || state.BannedUntil > time.Now().Unix() {
		return "", fmt.Errorf("banned")
	}
	return authority, nil
}
func (m *mobileSpectator) login(w http.ResponseWriter, r *http.Request) {
	host := remoteHost(r.RemoteAddr)
	if !m.allowLogin(host) {
		mobileError(w, 429, "尝试过于频繁，请稍后再试")
		return
	}
	var request struct {
		Challenge string `json:"challenge"`
		Proof     string `json:"proof"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	m.mu.Lock()
	c, found := m.challenges[request.Challenge]
	delete(m.challenges, request.Challenge)
	m.mu.Unlock()
	proof, err := hex.DecodeString(request.Proof)
	accepted := false
	if found && c.known && c.host == host && time.Now().Before(c.expires) && err == nil && len(proof) == 32 {
		accepted, err = m.server.playerStore.VerifyPasswordProof(r.Context(), c.uin, c.nonce, proof)
	}
	clear(proof)
	if !accepted || err != nil {
		mobileError(w, 401, "账号或密码不正确，请使用游戏账号密码")
		return
	}
	authority, err := m.permission(r.Context(), c.uin)
	if err != nil {
		mobileError(w, 403, "此账号没有可用的巡查或网管旁观权限")
		return
	}
	token := mobileSecret()
	if token == "" {
		mobileError(w, 503, "登录暂不可用")
		return
	}
	now := time.Now()
	m.mu.Lock()
	m.prune(now)
	// One phone session per account, independently of the PC's game session.
	for key, v := range m.sessions {
		if v.uin == c.uin {
			if v.watch != nil {
				v.watch.cancel()
			}
			delete(m.sessions, key)
		}
	}
	if len(m.sessions) >= 128 {
		m.mu.Unlock()
		mobileError(w, 503, "旁观人数已满，请稍后再试")
		return
	}
	m.sessions[token] = &mobileSession{uin: c.uin, host: host, expires: now.Add(2 * time.Hour), seen: now}
	m.mu.Unlock()
	m.server.log(logEvent{Level: "info", Event: "mobile_spectator_login", AccountID: fmt.Sprint(c.uin), Result: authority, RemoteAddress: host})
	mobileJSON(w, 200, map[string]any{"token": token, "uin": c.uin, "authority": authority, "expires_seconds": 7200})
}
func (m *mobileSpectator) authenticate(w http.ResponseWriter, r *http.Request) (string, *mobileSession, bool) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		mobileError(w, 401, "请先登录")
		return "", nil, false
	}
	token := strings.TrimPrefix(header, "Bearer ")
	m.mu.Lock()
	m.prune(time.Now())
	v := m.sessions[token]
	if v == nil || v.host != remoteHost(r.RemoteAddr) {
		m.mu.Unlock()
		mobileError(w, 401, "登录已失效，请重新登录")
		return "", nil, false
	}
	v.seen = time.Now()
	m.mu.Unlock()
	if _, err := m.permission(r.Context(), v.uin); err != nil {
		m.mu.Lock()
		if v.watch != nil {
			v.watch.cancel()
		}
		delete(m.sessions, token)
		m.mu.Unlock()
		mobileError(w, 403, "旁观权限已失效")
		return "", nil, false
	}
	return token, v, true
}

type mobilePlayer struct {
	Seat     byte   `json:"seat"`
	UIN      uint32 `json:"uin"`
	Nickname string `json:"nickname"`
}
type mobileRoom struct {
	RoomID   uint16         `json:"room"`
	Section  uint16         `json:"section"`
	Name     string         `json:"name"`
	Map      uint32         `json:"map"`
	GameType byte           `json:"type"`
	GameID   uint32         `json:"game"`
	Phase    string         `json:"phase"`
	Locked   bool           `json:"locked"`
	Capacity byte           `json:"capacity"`
	Ready    bool           `json:"ready"`
	Players  []mobilePlayer `json:"players"`
}

func (m *mobileSpectator) rooms(ctx context.Context) ([]mobileRoom, error) {
	view := m.server.worldState().RoomListing()
	uins := make([]uint32, 0, len(view.Memberships))
	for _, v := range view.Memberships {
		uins = append(uins, v.UIN)
	}
	labels, err := m.server.playerStore.LoadPlayerLabels(ctx, uins)
	if err != nil {
		return nil, err
	}
	result := make([]mobileRoom, 0, len(view.Rooms))
	for _, snap := range view.Rooms {
		item := mobileRoom{RoomID: snap.RoomID, Name: snap.Properties.Name, Map: snap.Settings.Map.MapID, GameType: byte(snap.Settings.GameType), GameID: snap.ActiveGameID, Phase: "waiting", Locked: snap.Properties.HasPassword, Capacity: snap.Capacity(), Players: []mobilePlayer{}}
		if snap.Phase == roomstate.PhaseInMatch {
			item.Phase = "playing"
		}
		if snap.Phase == roomstate.PhaseSettling {
			item.Phase = "settling"
		}
		for _, v := range view.Memberships {
			if v.RoomID == snap.RoomID {
				item.Section = v.SectionID
				for _, member := range snap.Members {
					if member.PlayerID == v.PlayerID {
						item.Players = append(item.Players, mobilePlayer{Seat: member.SeatID, UIN: v.UIN, Nickname: labels[v.UIN].Nickname})
					}
				}
			}
		}
		sort.Slice(item.Players, func(i, j int) bool { return item.Players[i].Seat < item.Players[j].Seat })
		m.server.screenMu.Lock()
		item.Ready = m.sourceLocked(snap, time.Now()) != nil
		m.server.screenMu.Unlock()
		result = append(result, item)
	}
	return result, nil
}

// screenMu is held by caller; this never locks a primary game session.
func (m *mobileSpectator) sourceLocked(snap roomstate.Snapshot, now time.Time) *spectatorScreenGrant {
	if snap.Phase != roomstate.PhaseInMatch {
		return nil
	}
	var source *spectatorScreenGrant
	for _, v := range m.server.screenGrants {
		if !v.publish || v.roomID != snap.RoomID || v.gameID != snap.ActiveGameID || !m.server.screenGrantValid(v) || now.Sub(v.lastSeen) > 3*time.Second {
			continue
		}
		if uint16(v.owner.livePlayerID.Load()) == snap.OwnerID {
			return v
		}
		if source == nil || v.uin < source.uin {
			source = v
		}
	}
	return source
}

// Invoked under screenMu by the PC publisher. The reverse lock order is never
// used: mobile handlers release mu before inspecting source frames.
func (m *mobileSpectator) watching(source *spectatorScreenGrant, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.sessions {
		if v.watch != nil && !v.watch.scene && v.watch.source == source && now.Before(v.expires) && now.Sub(v.watch.seen) < 3*time.Second {
			return true
		}
	}
	return false
}
func (m *mobileSpectator) sceneWatching(source *spectatorScreenGrant, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.sessions {
		if v.watch != nil && v.watch.scene && v.watch.source == source && now.Before(v.expires) && now.Sub(v.watch.seen) < 3*time.Second {
			return true
		}
	}
	return false
}
func mobilePacket(w http.ResponseWriter, kind byte, payload []byte) error {
	limit := screenMaxJPEG + 4096
	if kind == 'A' || kind == 'S' {
		limit = sceneMaxAsset
	}
	if len(payload) > limit {
		return fmt.Errorf("mobile frame too large")
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	var head [5]byte
	binary.BigEndian.PutUint32(head[:4], uint32(len(payload)+1))
	head[4] = kind
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return controller.Flush()
}
func (m *mobileSpectator) watch(w http.ResponseWriter, r *http.Request) {
	// Only this streaming endpoint is wrapped; HTTP/TLS headers and other
	// endpoints are explicitly excluded from the payload accounting.
	w = transportHTTPWriter{ResponseWriter: w, counter: &m.server.transportTraffic}
	token, v, ok := m.authenticate(w, r)
	if !ok {
		return
	}
	sceneMode := r.URL.Query().Get("mode") == "scene"
	knownAssets, knownErr := sceneKnownAssets(r.URL.Query().Get("have"))
	if knownErr != nil || (!sceneMode && len(knownAssets) != 0) {
		mobileError(w, 400, "旁观素材索引错误")
		return
	}
	if mode := r.URL.Query().Get("mode"); mode != "" && mode != "scene" {
		mobileError(w, 400, "旁观模式不兼容")
		return
	}
	n, err := strconv.ParseUint(r.URL.Query().Get("room"), 10, 16)
	if err != nil || n == 0 {
		mobileError(w, 400, "房间号无效")
		return
	}
	state, exists := m.server.worldState().Room(uint16(n))
	if !exists {
		mobileError(w, 404, "房间已关闭，请刷新列表")
		return
	}
	snap := state.Snapshot()
	if snap.Phase != roomstate.PhaseInMatch {
		mobileError(w, 409, "该房间还未开局")
		return
	}
	m.server.screenMu.Lock()
	source := m.sourceLocked(snap, time.Now())
	m.server.screenMu.Unlock()
	if source == nil {
		mobileError(w, 409, "房间暂无画面，请让参战玩家更新电脑旁观组件后重新开局")
		return
	}
	authority, err := m.permission(r.Context(), v.uin)
	if err != nil {
		mobileError(w, 403, "旁观权限已失效")
		return
	}
	if err = m.server.playerStore.RecordPatrolAction(r.Context(), persistence.ModerationAction{ActorUIN: v.uin, ActorAuthority: authority, Action: "mobile_spectator_request", RoomID: snap.RoomID, TargetUIN: source.uin, Reason: "手机只读旁观，不占座，等待首帧"}); err != nil {
		mobileError(w, 503, "旁观记录暂不可用")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	watch := &mobileWatch{source: source, seen: time.Now(), cancel: cancel, scene: sceneMode}
	m.mu.Lock()
	active := 0
	for _, session := range m.sessions {
		if session.watch != nil {
			active++
		}
	}
	if m.sessions[token] != v || active >= 32 {
		m.mu.Unlock()
		mobileError(w, 409, "旁观已失效或观看人数已满")
		return
	}
	if v.watch != nil {
		v.watch.cancel()
	}
	v.watch = watch
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if v.watch == watch {
			v.watch = nil
		}
		m.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "application/x-qqt-frames")
	w.Header().Set("X-QQT-FPS", "10")
	if sceneMode {
		w.Header().Set("X-QQT-Renderer", "scene-2")
		w.Header().Set("X-QQT-Canvas", "800x600")
	}
	w.WriteHeader(200)
	if rooms, err := m.rooms(ctx); err == nil {
		for _, room := range rooms {
			if room.RoomID == snap.RoomID {
				meta, _ := json.Marshal(room)
				if mobilePacket(w, 'M', meta) != nil {
					return
				}
				break
			}
		}
	}
	ticker := time.NewTicker(spectatorFrameInterval)
	defer ticker.Stop()
	var sequence uint32
	lastCheck := time.Time{}
	lastSent := time.Now()
	first := true
	started := time.Now()
	sentAssets := knownAssets
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.mu.Lock()
			valid := m.sessions[token] == v && v.watch == watch && now.Before(v.expires)
			if valid {
				v.seen = now
				watch.seen = now
			}
			m.mu.Unlock()
			if !valid {
				_ = mobilePacket(w, 'E', []byte("手机登录已失效"))
				return
			}
			if now.Sub(lastCheck) >= time.Second {
				lastCheck = now
				if _, err = m.permission(ctx, v.uin); err != nil || m.server.ipBanActive(r.RemoteAddr, now) {
					_ = mobilePacket(w, 'E', []byte("旁观权限已失效"))
					return
				}
			}
			m.server.screenMu.Lock()
			reason := m.server.screenGrantFailure(source)
			if reason == "" && now.Sub(source.lastSeen) > 3*time.Second {
				reason = "source_timeout"
			}
			var payload []byte
			var assets []sceneAsset
			if sceneMode && reason == "" && source.scene != nil && len(source.scene.frame) > 0 && now.Sub(source.scene.at) < 2*time.Second && source.scene.sequence != sequence {
				sequence = source.scene.sequence
				payload = source.scene.frame
				for _, key := range source.scene.references {
					if !sentAssets[key] {
						assets = append(assets, source.scene.assets[key])
						sentAssets[key] = true
					}
				}
			} else if !sceneMode && reason == "" && len(source.frame) > 0 && now.Sub(source.frameAt) < 2*time.Second && source.sequence != sequence {
				sequence = source.sequence
				payload = binary.BigEndian.AppendUint32(nil, sequence)
				payload = append(payload, source.frame...)
			}
			m.server.screenMu.Unlock()
			if reason != "" {
				_ = mobilePacket(w, 'E', []byte("对局已结束或画面源已离线，请返回房间列表"))
				return
			}
			if len(payload) > 0 {
				for _, asset := range assets {
					if mobilePacket(w, 'A', asset.compressed) != nil {
						return
					}
				}
				kind := byte('F')
				if sceneMode {
					kind = 'S'
				}
				if mobilePacket(w, kind, payload) != nil {
					return
				}
				lastSent = now
				if first {
					first = false
					m.server.log(logEvent{Level: "info", Event: "mobile_spectator_first_frame", AccountID: fmt.Sprint(v.uin), RoomID: fmt.Sprint(snap.RoomID), GameID: snap.ActiveGameID, Result: "frame_delivered"})
				}
			} else if now.Sub(lastSent) >= time.Second {
				if sceneMode && first && now.Sub(started) > 15*time.Second {
					_ = mobilePacket(w, 'E', []byte("主机暂时没有传来完整画面，请更新主机观战组件后重新开局"))
					return
				}
				if mobilePacket(w, 'W', nil) != nil {
					return
				}
				lastSent = now
			}
		}
	}
}
