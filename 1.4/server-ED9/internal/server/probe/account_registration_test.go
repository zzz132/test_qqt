package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
)

func TestAccountRegistrationThenPasswordLogin(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	captures, err := capture.Open(filepath.Join(root, "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer captures.Close()

	seed := game.DefaultPlayerProfile()
	seed.Identity = uint32(game.IdentityPurpleDiamond)
	seed.GameInfo = game.GameInfo{
		WinNum: 99, LossNum: 88, EqualNum: 77, Point: 999_999, Money: 88_888, Degree: 42,
		ExtWinNum: 66, ExtLossNum: 55, ExtEqualNum: 44, ExtPoint: 12_345,
	}
	server := &Server{
		config: Config{SeedUIN: 1_000_001, PlayerProfile: &seed,
			ClientCompatibility: ClientCompatibilityConfig{MinimumLauncherVersion: launchercompat.CurrentVersion}},
		playerStore: store, capture: captures, logWriter: io.Discard,
	}
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	session := &connectionSession{}
	const uin uint32 = 1_000_777
	const password = "register8"
	verifier, err := accountauth.NewVerifierWithReader(password, bytes.NewReader(bytes.Repeat([]byte{0x61}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	registration, err := accountauth.Marshal(accountauth.Message{
		Type: accountauth.MessageRegister, UIN: uin, Nickname: "注册验证", Gender: 1,
		LauncherVersion: launchercompat.CurrentVersion,
		Iterations:      verifier.Iterations, Salt: verifier.Salt, StoredKey: verifier.StoredKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	callAuthHandler(t, server, serverSide, session, registration)
	registered := readAuthTestMessage(t, clientSide)
	if !registered.Accepted || registered.Reason != "注册成功" {
		t.Fatalf("registration result = %+v", registered)
	}
	profile, err := store.Load(t.Context(), uin)
	if err != nil || profile.Nickname != "注册验证" || profile.Gender != 1 {
		t.Fatalf("registered profile = %+v err=%v", profile, err)
	}
	if profile.Identity != uint32(game.IdentityOrdinary) || profile.GameInfo.Degree != 1 ||
		profile.GameInfo.Point != 0 || profile.GameInfo.Money != 0 ||
		profile.GameInfo.WinNum != 0 || profile.GameInfo.LossNum != 0 || profile.GameInfo.EqualNum != 0 ||
		profile.GameInfo.ExtWinNum != 0 || profile.GameInfo.ExtLossNum != 0 || profile.GameInfo.ExtEqualNum != 0 || profile.GameInfo.ExtPoint != 0 {
		t.Fatalf("new registration inherited seed progression: identity=%d game_info=%+v", profile.Identity, profile.GameInfo)
	}
	if rank := game.AdventureRankForPoints(profile.GameInfo.ExtPoint); rank.Level != 0 {
		t.Fatalf("new registration adventure level = %d, want 0", rank.Level)
	}

	hello, _ := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageHello, UIN: uin, LauncherVersion: launchercompat.CurrentVersion})
	callAuthHandler(t, server, serverSide, session, hello)
	challenge := readAuthTestMessage(t, clientSide)
	if challenge.Type != accountauth.MessageChallenge {
		t.Fatalf("challenge = %+v", challenge)
	}
	proof, err := accountauth.ClientProof([]byte(password), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
	if err != nil {
		t.Fatal(err)
	}
	proofFrame, _ := accountauth.Marshal(accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof})
	callAuthHandler(t, server, serverSide, session, proofFrame)
	login := readAuthTestMessage(t, clientSide)
	if !login.Accepted || login.Nickname != "注册验证" || login.Gender != 1 {
		t.Fatalf("login result = %+v", login)
	}
}

func TestLauncherCompatibilityGateAcceptsCurrentAndRejectsLegacy(t *testing.T) {
	captures, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer captures.Close()
	server := &Server{
		config: Config{ClientCompatibility: ClientCompatibilityConfig{
			MinimumLauncherVersion: 1,
			UpdateMessage:          "请更新启动器",
		}},
		capture: captures, logWriter: io.Discard,
	}

	serverSide, clientSide := net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, mustAuthFrame(t, accountauth.Message{
		Type: accountauth.MessageCompatibility, LauncherVersion: 1,
	}))
	accepted := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if !accepted.Accepted || accepted.Reason != "ok" {
		t.Fatalf("current launcher compatibility result = %+v", accepted)
	}

	serverSide, clientSide = net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, mustAuthFrame(t, accountauth.Message{
		Type: accountauth.MessageHello, UIN: 1_000_001,
	}))
	rejected := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if rejected.Accepted || rejected.Reason != "请更新启动器" {
		t.Fatalf("legacy launcher compatibility result = %+v", rejected)
	}
}

func mustAuthFrame(t *testing.T, message accountauth.Message) []byte {
	t.Helper()
	frame, err := accountauth.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestAccountRegistrationRespectsGMSetting(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenPlayerStore(filepath.Join(root, "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	captures, err := capture.Open(filepath.Join(root, "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer captures.Close()
	seed := game.DefaultPlayerProfile()
	settings := gmserver.NewSettingsStore("")
	server := &Server{
		config:      Config{SeedUIN: 1_000_001, PlayerProfile: &seed, GMSettings: settings},
		playerStore: store, capture: captures, logWriter: io.Discard,
	}
	const uin uint32 = 1_000_778
	frame := registrationTestFrame(t, uin, "register8")

	serverSide, clientSide := net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, frame)
	rejected := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if rejected.Accepted || rejected.Reason != "当前未开放自主注册" {
		t.Fatalf("disabled registration result = %+v", rejected)
	}

	const customMessage = "请联系 GM 管理员开通注册"
	if err := settings.Update(gmserver.Settings{ClientRegistrationDisabledMessage: customMessage}); err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide = net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, frame)
	customRejected := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if customRejected.Accepted || customRejected.Reason != customMessage {
		t.Fatalf("custom disabled registration result = %+v", customRejected)
	}

	if err := settings.Update(gmserver.Settings{ClientRegistrationEnabled: true, ClientRegistrationDisabledMessage: customMessage,
		RegistrationInitial: gmserver.RegistrationInitial{Degree: 7, Points: 10000, AdventurePoints: 573,
			Money: 42, Wins: 5, Losses: 3, Draws: 2, BunModeLevel: 2, MatchModeLevel: 3,
			HeroModeLevel: 7, Identity: uint32(game.IdentityPurpleDiamond)}}); err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide = net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, frame)
	accepted := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if !accepted.Accepted || accepted.Reason != "注册成功" {
		t.Fatalf("enabled registration result = %+v", accepted)
	}
	registered, err := store.Load(t.Context(), uin)
	if err != nil || registered.GameInfo.Degree != 7 || registered.GameInfo.Point != 10000 ||
		registered.GameInfo.ExtPoint != 573 || registered.GameInfo.Money != 42 ||
		registered.GameInfo.WinNum != 5 || registered.GameInfo.LossNum != 3 || registered.GameInfo.EqualNum != 2 ||
		registered.Identity != uint32(game.IdentityPurpleDiamond) || len(registered.PatternPoints) != 3 ||
		registered.PatternPoints[0].PatternLevel != 2 || registered.PatternPoints[1].PatternLevel != 3 ||
		registered.PatternPoints[2].PatternLevel != 7 {
		t.Fatalf("registration initial profile = %+v, err=%v", registered, err)
	}
	if err := settings.Update(gmserver.Settings{RegistrationMode: gmserver.RegistrationApproval,
		RegistrationIPLimit: 2, RegistrationApprovalMessage: "等待 GM 审批"}); err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide = net.Pipe()
	callAuthHandler(t, server, serverSide, &connectionSession{}, registrationTestFrame(t, uin+1, "register8"))
	pending := readAuthTestMessage(t, clientSide)
	serverSide.Close()
	clientSide.Close()
	if !pending.Accepted || pending.Reason != "等待 GM 审批" {
		t.Fatalf("approval registration result = %+v", pending)
	}
	if _, _, err := store.PasswordParameters(t.Context(), uin+1); err == nil {
		t.Fatal("pending registration can log in")
	}
	if err := store.ReviewRegistration(t.Context(), uin+1, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.PasswordParameters(t.Context(), uin+1); err != nil {
		t.Fatalf("approved registration cannot log in: %v", err)
	}
}

func registrationTestFrame(t *testing.T, uin uint32, password string) []byte {
	t.Helper()
	verifier, err := accountauth.NewVerifierWithReader(password, bytes.NewReader(bytes.Repeat([]byte{0x62}, accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := accountauth.Marshal(accountauth.Message{
		Type: accountauth.MessageRegister, UIN: uin, Nickname: "注册开关", Gender: 1,
		Iterations: verifier.Iterations, Salt: verifier.Salt, StoredKey: verifier.StoredKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func callAuthHandler(t *testing.T, server *Server, connection net.Conn, session *connectionSession, frame []byte) {
	t.Helper()
	done := make(chan bool, 1)
	go func() {
		done <- server.handleAccountAuthMessage(connection, session, "registration-test", "local", "127.0.0.1:40000", frame)
	}()
	t.Cleanup(func() {})
	go func() {}()
	// handleAccountAuthMessage writes synchronously; the caller reads before waiting
	// so net.Pipe cannot deadlock on its unbuffered transport.
	_ = done
}

func readAuthTestMessage(t *testing.T, connection net.Conn) accountauth.Message {
	t.Helper()
	var header [4]byte
	if _, err := io.ReadFull(connection, header[:]); err != nil {
		t.Fatal(err)
	}
	length := int(binary.BigEndian.Uint32(header[:]))
	if length < 13 || length > 4096 {
		t.Fatalf("auth frame length = %d", length)
	}
	frame := make([]byte, length)
	copy(frame, header[:])
	if _, err := io.ReadFull(connection, frame[4:]); err != nil {
		t.Fatal(err)
	}
	message, err := accountauth.Unmarshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	return message
}
