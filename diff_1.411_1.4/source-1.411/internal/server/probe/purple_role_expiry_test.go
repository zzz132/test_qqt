package probe

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/roledata"
	"qqtang/internal/protocol/game"
)

const purpleExpiryPassword = "purple88"

const (
	purpleExpiryRoomOwnerUIN uint32 = 1_000_201
	purpleExpiryRoomJoinUIN  uint32 = 1_000_202
	purpleExpirySafetyUIN    uint32 = 1_000_203
)

func purpleExpiryTestServer(t *testing.T, uins ...uint32) (*Server, string, string) {
	t.Helper()
	root := t.TempDir()
	server, err := New(Config{
		CaptureRoot: root, DatabasePath: filepath.Join(root, "players.sqlite"), LogFile: filepath.Join(root, "server.jsonl"),
		MaxPacketSize: 65536, IdleTimeoutMS: 60000,
		RoleRulesPath: filepath.Join("..", "..", "..", "configs", "role-rules.json"),
		Listeners: []ListenerConfig{
			{Name: "game", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}},
			{Name: "shop", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	if server.roleRules == nil {
		t.Fatal("role rules were not loaded from configs/role-rules.json")
	}
	verifier, err := accountauth.NewVerifierWithReader(purpleExpiryPassword, strings.NewReader(strings.Repeat("p", accountauth.SaltSize)))
	if err != nil {
		t.Fatal(err)
	}
	for _, uin := range uins {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = fmt.Sprintf("紫钻到期%d", uin)
		profile.GameInfo.Money = 500_000
		if err := server.playerStore.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	addresses := server.Addresses()
	return server, addresses[0].Address, addresses[1].Address
}

func purpleExpiryLoginPacket(t *testing.T, uin uint32, roleID byte) []byte {
	t.Helper()
	payload := make([]byte, 53)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	copy(payload[8:28], []byte("PurpleExpiry"))
	binary.BigEndian.PutUint16(payload[32:34], 1)
	payload[38] = roleID
	packet := testLocalRoutedPacketWithPayload(t, game.LoginCommand, 2, 0xffff, 1, uin, payload)
	decoded, err := game.DecodeLocalLoginRequest(packet)
	if err != nil || decoded.UIN != uin || decoded.RoleID != roleID {
		t.Fatalf("login packet round-trip = %+v, %v", decoded, err)
	}
	return packet
}

func purpleExpiryLogin(t *testing.T, server *Server, address string, uin uint32, roleID byte) (net.Conn, game.LoginResponse, *connectionSession) {
	t.Helper()
	if !districtTestProof(t, address, "", uin, purpleExpiryPassword) {
		t.Fatal("password proof rejected")
	}
	connection := districtTestDial(t, address, "")
	if _, err := connection.Write(purpleExpiryLoginPacket(t, uin, roleID)); err != nil {
		t.Fatal(err)
	}
	packet, err := districtTestReadFrame(connection)
	if err != nil {
		t.Fatal(err)
	}
	response := welcomeLoginResponse(t, packet)
	if response.ResultID != 0 {
		t.Fatalf("login failed: %+v", response)
	}
	return connection, response, districtTestSession(t, server, connection)
}

func purpleExpiryGrantTimedMembership(t *testing.T, server *Server, uin uint32) {
	t.Helper()
	receipt, err := server.playerStore.PurchasePurpleSubscription(t.Context(), uin, 7, strings.Repeat("ab", 16), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.ExpiresUnix <= time.Now().Unix() {
		t.Fatalf("timed membership expiry = %d, want in the future", receipt.ExpiresUnix)
	}
	stored, err := server.playerStore.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := server.playerStore.EffectiveIdentity(t.Context(), uin, stored.Identity, time.Now())
	if err != nil || !server.roleRules.HasPurpleDiamond(effective) {
		t.Fatalf("fresh effective identity after purchase = 0x%X, %v", effective, err)
	}
}

// purpleExpiryExpireTimedMembership models the offline passage of the timed
// entitlement. The client keeps its old selector, but the next fresh effective
// identity lookup no longer contains the purple-diamond bit.
func purpleExpiryExpireTimedMembership(t *testing.T, server *Server, uin uint32) {
	t.Helper()
	db, err := sql.Open("sqlite", server.config.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute).Unix()
	result, err := db.Exec(`UPDATE player_timed_purple_diamond SET expires_unix=? WHERE uin=?`, past, uin)
	if err != nil {
		t.Fatal(err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("timed membership update affected %d rows, %v", affected, err)
	}
	stored, err := server.playerStore.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	effective, err := server.playerStore.EffectiveIdentity(t.Context(), uin, stored.Identity, time.Now())
	if err != nil || server.roleRules.HasPurpleDiamond(effective) {
		t.Fatalf("expired effective identity = 0x%X, %v", effective, err)
	}
	if expiry, err := server.playerStore.ActivePurpleDiamondExpiry(t.Context(), uin, time.Now()); err != nil || expiry != 0 {
		t.Fatalf("active timed expiry after expiry = %d, %v", expiry, err)
	}
}

func purpleExpiryRoomMemberRole(t *testing.T, server *Server, session *connectionSession) byte {
	t.Helper()
	state, err := server.sessionRoom(session)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == session.Profile.PlayerID {
			return member.RoleID
		}
	}
	t.Fatalf("player %d is absent from room %d", session.Profile.PlayerID, session.RoomID)
	return 0
}

// The stale selector is a local cache. After the timed membership expires, the
// room entry and the old CHANGE_ROLE request must both land on the configured
// placeholder, and the existing NOTIFY_CHANGE_ROLE packet must publish the
// corrected role so the client cache converges without being granted a
// premium character.
func TestExpiredPurpleDiamondRoomEntryAndChangeRoleFallBackToPlaceholder(t *testing.T) {
	server, address, _ := purpleExpiryTestServer(t, purpleExpiryRoomOwnerUIN, purpleExpiryRoomJoinUIN)
	rules := server.roleRules
	premium := rules.PurpleDiamondRoleIDs[0]
	placeholder := rules.RandomPlaceholderRoleID
	normal := rules.NormalRoleIDs[0]

	_, ownerResponse, owner := purpleExpiryLogin(t, server, address, purpleExpiryRoomOwnerUIN, normal)
	if ownerResponse.GameInfo.RoleID != normal || owner.selectedRoleID() != normal {
		t.Fatalf("owner login role = response %d session %d, want %d", ownerResponse.GameInfo.RoleID, owner.selectedRoleID(), normal)
	}
	create := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}},
		owner, "purple-expiry-create", adventureCreateRoomRequest(t, purpleExpiryRoomOwnerUIN))
	if !create.handled || len(create.response) == 0 || !strings.HasPrefix(create.result, "qqt_create_room_success_") || owner.RoomID == 0 {
		t.Fatalf("create room result = %q handled=%t response=%d room=%d", create.result, create.handled, len(create.response), owner.RoomID)
	}
	ownerRoomID := owner.RoomID

	purpleExpiryGrantTimedMembership(t, server, purpleExpiryRoomJoinUIN)
	_, joinResponse, joiner := purpleExpiryLogin(t, server, address, purpleExpiryRoomJoinUIN, premium)
	if joinResponse.GameInfo.RoleID != premium || joinResponse.Identity&rules.PurpleDiamondIdentityMask == 0 ||
		joiner.selectedRoleID() != premium || joiner.Profile.GameInfo.RoleID != premium {
		t.Fatalf("active membership login = response role %d identity 0x%X session role %d", joinResponse.GameInfo.RoleID, joinResponse.Identity, joiner.selectedRoleID())
	}

	purpleExpiryExpireTimedMembership(t, server, purpleExpiryRoomJoinUIN)
	// The client still sends its cached premium role in the room packet.
	enterPayload := make([]byte, 27)
	binary.BigEndian.PutUint32(enterPayload[0:4], purpleExpiryRoomJoinUIN)
	binary.BigEndian.PutUint16(enterPayload[8:10], ownerRoomID)
	enterPayload[10] = premium
	enterPacket := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, ownerRoomID, purpleExpiryRoomJoinUIN, enterPayload)
	enterRequest, err := game.DecodeLocalEnterRoomRequest(enterPacket)
	if err != nil || enterRequest.RoleID != premium {
		t.Fatalf("enter-room packet round-trip = %+v, %v", enterRequest, err)
	}
	entered := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}},
		joiner, "purple-expiry-enter", enterPacket)
	if !entered.handled || len(entered.response) == 0 || joiner.RoomID != ownerRoomID {
		t.Fatalf("room entry = %q handled=%t response=%d room=%d, %v", entered.result, entered.handled, len(entered.response), joiner.RoomID, err)
	}
	if joiner.selectedRoleID() != placeholder || joiner.Profile.GameInfo.RoleID != placeholder {
		t.Fatalf("expired room entry retained role %d (session %d), want placeholder %d", joiner.Profile.GameInfo.RoleID, joiner.selectedRoleID(), placeholder)
	}
	if memberRole := purpleExpiryRoomMemberRole(t, server, joiner); memberRole != placeholder {
		t.Fatalf("room member role after expired entry = %d, want placeholder %d", memberRole, placeholder)
	}
	if joiner.SelectedRoleID == premium || joiner.Profile.GameInfo.RoleID == premium {
		t.Fatal("expired membership was granted the premium room role")
	}

	// Re-send the old cached CHANGE_ROLE value and inspect the real response
	// plus the existing NOTIFY_CHANGE_ROLE follow-up.
	rolePayload := make([]byte, 10)
	binary.BigEndian.PutUint32(rolePayload[0:4], purpleExpiryRoomJoinUIN)
	binary.BigEndian.PutUint32(rolePayload[4:8], uint32(time.Now().Unix()))
	binary.BigEndian.PutUint16(rolePayload[8:10], uint16(premium))
	rolePacket := testLocalRoutedPacketWithPayload(t, game.ChangeRoleCommand, 3, 0xffff, ownerRoomID, purpleExpiryRoomJoinUIN, rolePayload)
	roleRequest, err := game.DecodeLocalChangeRoleRequest(rolePacket)
	if err != nil || roleRequest.RoleID != premium {
		t.Fatalf("change-role packet round-trip = %+v, %v", roleRequest, err)
	}
	changed := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true, QQTGameBegin: true}},
		joiner, "purple-expiry-change-role", rolePacket)
	if !changed.handled || len(changed.response) == 0 || len(changed.followUp) == 0 {
		t.Fatalf("change-role result = %q handled=%t response=%d follow-up=%d", changed.result, changed.handled, len(changed.response), len(changed.followUp))
	}
	if want := fmt.Sprintf("qqt_room_role_selected_%d_resolved_%d", premium, placeholder); changed.result != want {
		t.Fatalf("change-role result = %q, want %q", changed.result, want)
	}
	notification, err := game.InspectLocalPacket(changed.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if notification.Command != game.ChangeRoleNotifyCommand || len(notification.Payload) != 7 {
		t.Fatalf("NOTIFY_CHANGE_ROLE command 0x%04X payload %X", notification.Command, notification.Payload)
	}
	if uin := binary.BigEndian.Uint32(notification.Payload[0:4]); uin != purpleExpiryRoomJoinUIN {
		t.Fatalf("notification UIN = %d", uin)
	}
	if playerID := binary.BigEndian.Uint16(notification.Payload[4:6]); playerID != joiner.Profile.PlayerID {
		t.Fatalf("notification player ID = %d, want %d", playerID, joiner.Profile.PlayerID)
	}
	if roleID := notification.Payload[6]; roleID != placeholder || roleID == premium {
		t.Fatalf("notification role = %d, want non-premium placeholder %d", roleID, placeholder)
	}
	if memberRole := purpleExpiryRoomMemberRole(t, server, joiner); memberRole != placeholder {
		t.Fatalf("room member role after stale change-role = %d, want placeholder %d", memberRole, placeholder)
	}
	if joiner.selectedRoleID() != placeholder || joiner.Profile.GameInfo.RoleID != placeholder {
		t.Fatalf("session role after stale change-role = %d/%d, want placeholder %d", joiner.selectedRoleID(), joiner.Profile.GameInfo.RoleID, placeholder)
	}

	stored, err := server.playerStore.Load(t.Context(), purpleExpiryRoomJoinUIN)
	if err != nil {
		t.Fatal(err)
	}
	if stored.GameInfo.RoleID != 0 {
		t.Fatalf("durable profile role = %d, want session-scoped zero", stored.GameInfo.RoleID)
	}
	if stored.Identity&rules.PurpleDiamondIdentityMask != 0 {
		t.Fatalf("expired timed identity was written into the durable profile: 0x%X", stored.Identity)
	}
}

// A malformed or unselectable role must stay rejected on both room paths, and
// the login/takeover gates for authentication and bans must not be bypassed by
// the fallback. The authenticated owner also stays connected after each
// rejected attempt.
func TestExpiredPurpleDiamondFallbackKeepsAuthBanAndStrictRoleGates(t *testing.T) {
	server, address, _ := purpleExpiryTestServer(t, purpleExpirySafetyUIN)
	rules := server.roleRules
	premium := rules.PurpleDiamondRoleIDs[0]
	unknown := purpleExpiryUnknownRole(rules)
	if unknown == 0 {
		t.Fatal("no unconfigured role ID available")
	}

	purpleExpiryGrantTimedMembership(t, server, purpleExpirySafetyUIN)
	_, loginResponse, owner := purpleExpiryLogin(t, server, address, purpleExpirySafetyUIN, premium)
	if loginResponse.GameInfo.RoleID != premium || owner.selectedRoleID() != premium {
		t.Fatalf("active membership login role = response %d session %d, want %d", loginResponse.GameInfo.RoleID, owner.selectedRoleID(), premium)
	}
	purpleExpiryExpireTimedMembership(t, server, purpleExpirySafetyUIN)
	purpleExpiryAssertOwnerRetained := func(stage string) {
		t.Helper()
		if owner.moderationKicked.Load() || owner.transportClosed.Load() || owner.liveUIN.Load() != purpleExpirySafetyUIN {
			t.Fatalf("%s displaced the authenticated owner: kicked=%t closed=%t uin=%d", stage,
				owner.moderationKicked.Load(), owner.transportClosed.Load(), owner.liveUIN.Load())
		}
	}

	// Strict role IDs still fail admission before the old owner is retired.
	strictRoles := []byte{0, unknown}
	if extra := firstRandomExtra(rules); extra != 0 {
		strictRoles = append(strictRoles, extra)
	}
	for _, roleID := range strictRoles {
		if !districtTestProof(t, address, "", purpleExpirySafetyUIN, purpleExpiryPassword) {
			t.Fatal("password proof rejected")
		}
		intruder := districtTestDial(t, address, "")
		intruder.Write(purpleExpiryLoginPacket(t, purpleExpirySafetyUIN, roleID))
		districtTestClosed(t, intruder)
		purpleExpiryAssertOwnerRetained(fmt.Sprintf("role %d", roleID))
	}

	// A wrong password never receives a grant, so the fallback cannot run.
	if districtTestProof(t, address, "", purpleExpirySafetyUIN, "bad-password") {
		t.Fatal("incorrect password accepted")
	}
	unauthenticated := districtTestDial(t, address, "")
	unauthenticated.Write(purpleExpiryLoginPacket(t, purpleExpirySafetyUIN, premium))
	districtTestClosed(t, unauthenticated)
	purpleExpiryAssertOwnerRetained("wrong password")

	// The real proof path rejects a banned account before issuing a grant.
	banned, err := server.playerStore.Load(t.Context(), purpleExpirySafetyUIN)
	if err != nil {
		t.Fatal(err)
	}
	banned.BannedUntil = time.Now().Add(time.Hour).Unix()
	if err := server.playerStore.Save(t.Context(), purpleExpirySafetyUIN, banned); err != nil {
		t.Fatal(err)
	}
	banned, err = server.playerStore.Load(t.Context(), purpleExpirySafetyUIN)
	if err != nil || !banned.BanActive(time.Now()) {
		t.Fatalf("banned profile = %+v, %v", banned, err)
	}
	if districtTestProof(t, address, "", purpleExpirySafetyUIN, purpleExpiryPassword) {
		t.Fatal("banned account passed password proof")
	}
	// A pre-issued grant must still be rejected by the takeover ban check; the
	// owner remains authenticated and connected.
	bannedConnection := districtTestDial(t, address, "")
	server.grantAccountAuth(bannedConnection.LocalAddr().String(), purpleExpirySafetyUIN)
	bannedConnection.Write(purpleExpiryLoginPacket(t, purpleExpirySafetyUIN, premium))
	districtTestClosed(t, bannedConnection)
	purpleExpiryAssertOwnerRetained("banned takeover")

	// Lift only the login block so the room-path gates remain testable.
	unbanned, err := server.playerStore.Load(t.Context(), purpleExpirySafetyUIN)
	if err != nil {
		t.Fatal(err)
	}
	if unbanned.GameInfo.RoleID != 0 {
		t.Fatalf("durable role unexpectedly set to %d", unbanned.GameInfo.RoleID)
	}
	unbanned.BannedUntil = 0
	if err := server.playerStore.Save(t.Context(), purpleExpirySafetyUIN, unbanned); err != nil {
		t.Fatal(err)
	}

	// Create a room through the real lobby packet, then send an unknown
	// CHANGE_ROLE. It must be rejected without a NOTIFY or random fallback.
	create := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}},
		owner, "purple-expiry-strict-create", adventureCreateRoomRequest(t, purpleExpirySafetyUIN))
	if !create.handled || len(create.response) == 0 || owner.RoomID == 0 {
		t.Fatalf("create room result = %q", create.result)
	}
	roomID := owner.RoomID
	before := purpleExpiryRoomMemberRole(t, server, owner)
	rolePayload := make([]byte, 10)
	binary.BigEndian.PutUint32(rolePayload[0:4], purpleExpirySafetyUIN)
	binary.BigEndian.PutUint32(rolePayload[4:8], uint32(time.Now().Unix()))
	binary.BigEndian.PutUint16(rolePayload[8:10], uint16(unknown))
	rolePacket := testLocalRoutedPacketWithPayload(t, game.ChangeRoleCommand, 3, 0xffff, roomID, purpleExpirySafetyUIN, rolePayload)
	if _, err := game.DecodeLocalChangeRoleRequest(rolePacket); err != nil {
		t.Fatal(err)
	}
	rejected := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true, QQTGameBegin: true}},
		owner, "purple-expiry-unknown-role", rolePacket)
	if rejected.handled || len(rejected.response) != 0 || len(rejected.followUp) != 0 {
		t.Fatalf("unknown CHANGE_ROLE was not rejected: %+v", rejected)
	}
	if after := purpleExpiryRoomMemberRole(t, server, owner); after != before || after == rules.RandomPlaceholderRoleID {
		t.Fatalf("rejected unknown role changed room member %d -> %d", before, after)
	}
	if owner.selectedRoleID() == rules.RandomPlaceholderRoleID {
		t.Fatal("unknown role request was swallowed into the placeholder")
	}
}

func purpleExpiryUnknownRole(rules *roledata.Rules) byte {
	used := map[byte]struct{}{rules.RandomPlaceholderRoleID: {}}
	for _, roleID := range rules.NormalRoleIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.PurpleDiamondRoleIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.AdventureRandomExtraIDs {
		used[roleID] = struct{}{}
	}
	for _, roleID := range rules.CompetitiveRandomExtraIDs {
		used[roleID] = struct{}{}
	}
	for candidate := byte(1); candidate != 0; candidate++ {
		if _, found := used[candidate]; !found {
			return candidate
		}
	}
	return 0
}

func firstRandomExtra(rules *roledata.Rules) byte {
	for _, roleID := range rules.AdventureRandomExtraIDs {
		return roleID
	}
	for _, roleID := range rules.CompetitiveRandomExtraIDs {
		return roleID
	}
	return 0
}
