package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const authenticatedSessionLeaseLifetime = 15 * time.Second

// Keep the authenticated account identity separate from any one TCP socket so
// a short legacy navigation reconnect can resume without weakening password
// login. Native shop catalog/session sockets are auxiliary connections: their
// normal close never replaces or retires the owning hall socket.
func (server *Server) rememberAuthenticatedSession(session *connectionSession, remote string) {
	if server.authenticatedSessions == nil || session == nil || session.UIN == 0 || session.moderationKicked.Load() {
		return
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: session.UIN}
	now := time.Now()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	// GM marks connections before revoking leases under authMu. Rechecking
	// here prevents a dispatcher that was already running from recreating one.
	if session.moderationKicked.Load() {
		return
	}
	if server.adventureSecurity != nil && (session.adventureSecurity.Load() == nil ||
		server.adventureSecurity[key] != session.adventureSecurity.Load()) {
		return
	}
	server.pruneAuthenticatedSessionsLocked(now)
	server.touchAdventureSecurityLocked(remote, session.UIN, now.Add(authenticatedSessionLeaseLifetime))
	if session.auxiliary {
		lease, ok := server.authenticatedSessions[key]
		if ok {
			lease.Expires = now.Add(authenticatedSessionLeaseLifetime)
			server.authenticatedSessions[key] = lease
		}
		return
	}
	server.authenticatedSessions[key] = authenticatedSessionLease{
		AdventureSecurity:  session.adventureSecurity.Load(),
		Expires:            now.Add(authenticatedSessionLeaseLifetime),
		Profile:            clonePlayerProfile(session.Profile),
		SelectedRoleID:     session.selectedRoleID(),
		SelectedTeamID:     session.selectedTeamID(),
		CurrentMapID:       session.CurrentMapID,
		CurrentGameID:      session.CurrentGameID,
		CurrentStageGameID: session.CurrentStageGameID,
		RoomID:             session.RoomID,
	}
}

func (server *Server) touchAuthenticatedSession(remote string, uin uint32) {
	if server.authenticatedSessions == nil || uin == 0 {
		return
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	now := time.Now()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	server.pruneAuthenticatedSessionsLocked(now)
	lease, ok := server.authenticatedSessions[key]
	if !ok {
		return
	}
	lease.Expires = now.Add(authenticatedSessionLeaseLifetime)
	server.touchAdventureSecurityLocked(remote, uin, lease.Expires)
	server.authenticatedSessions[key] = lease
}

func (server *Server) authenticatedSession(remote string, uin uint32) (authenticatedSessionLease, bool) {
	if server.authenticatedSessions == nil || uin == 0 {
		return authenticatedSessionLease{}, false
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	now := time.Now()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	server.pruneAuthenticatedSessionsLocked(now)
	lease, ok := server.authenticatedSessions[key]
	if !ok {
		return authenticatedSessionLease{}, false
	}
	lease.Expires = now.Add(authenticatedSessionLeaseLifetime)
	server.touchAdventureSecurityLocked(remote, uin, lease.Expires)
	lease.Profile = clonePlayerProfile(lease.Profile)
	server.authenticatedSessions[key] = lease
	return lease, true
}

// claimLiveUINFromLease permits only a narrow legacy navigation reconnect. The
// lease is tied to the same account and remote host, expires quickly, and the
// live-session scan still enforces one owning TCP connection per account. A
// normal shop exit does not use this path because closing an auxiliary shop
// socket leaves the hall owner untouched.
func (server *Server) claimLiveUINFromLease(session *connectionSession, remote string, uin uint32) bool {
	if session == nil || uin == 0 {
		return false
	}
	lease, ok := server.authenticatedSession(remote, uin)
	if !ok {
		return false
	}
	if server.adventureSecurity != nil && (lease.AdventureSecurity == nil || !server.bindAdventureSecurity(session, remote, uin, lease.AdventureSecurity)) {
		return false
	}
	if !server.claimAuthenticatedLease(session, remote, uin, lease) {
		return false
	}
	// A lease login is also a lifecycle edge: the account may be resuming
	// after a disconnect that never finalized a contest runtime.
	server.reconcileContestRuntimeForAccount(uin)
	return true
}

// claimAuthenticatedLease commits one lease under the same owner-allocation
// lock for both legacy reconnect entrances. The caller holds session.mu.
func (server *Server) claimAuthenticatedLease(session *connectionSession, remote string, uin uint32, lease authenticatedSessionLease) bool {
	world := server.worldState()
	server.liveMu.Lock()
	defer server.liveMu.Unlock()
	if session.moderationKicked.Load() || session.transportClosed.Load() || server.ipBanActive(remote, time.Now()) {
		return false
	}
	current := session.liveUIN.Load()
	if current != 0 && current != uin || session.UIN != 0 && session.UIN != uin {
		return false
	}
	for _, active := range server.liveSessions {
		if active != session && active.liveUIN.Load() == uin {
			return false
		}
	}
	// Authentication survives a short navigation reconnect; removed room
	// membership does not. Check after excluding every other live owner, so a
	// lease copied before departure cannot resurrect its retired topology.
	member, _, memberOK := world.PlayerRoom(uin)
	if lease.RoomID == 0 || !memberOK || member.UIN != uin || member.SectionID != lease.Profile.SectionID ||
		member.RoomID != lease.RoomID || member.PlayerID != lease.Profile.PlayerID {
		lease.RoomID = 0
		lease.CurrentMapID = 0
		lease.CurrentGameID = 0
		lease.CurrentStageGameID = 0
	}
	preferred := lease.Profile.PlayerID
	id, ok := server.allocateTemporaryPlayerIDLocked(session, preferred)
	// A room reconnect still has members encoded with the lease's old ID.
	// Never bind that room to a different actor ID halfway through the
	// continuation. A fresh login may choose any free temporary ID instead.
	if !ok || lease.RoomID != 0 && id != preferred {
		return false
	}
	session.temporaryPlayerID = id
	session.Profile.PlayerID = id
	session.UIN = uin
	session.boundUIN.Store(uin)
	session.replaceProfile(lease.Profile)
	if lease.SelectedRoleID != 0 {
		session.setSelectedRoleID(lease.SelectedRoleID)
	}
	session.setSelectedTeamID(lease.SelectedTeamID)
	session.CurrentMapID = lease.CurrentMapID
	session.CurrentGameID = lease.CurrentGameID
	session.CurrentStageGameID = lease.CurrentStageGameID
	session.RoomID = lease.RoomID
	session.publishLiveRoomID(uint32(lease.RoomID))
	session.liveUIN.Store(uin)
	session.livePlayerID.Store(uint32(session.Profile.PlayerID))
	session.continuation = false
	session.continuationUIN.Store(0)
	// The lease may carry a match projection from a socket that closed after
	// the World already returned the room to preparing. Clear only that cached
	// projection; a still-active World scene is preserved.
	server.reconcileContestSessionProjection(session)
	return true
}

func (server *Server) hasAuthenticatedSession(uin uint32) bool {
	if server.authenticatedSessions == nil || uin == 0 {
		return false
	}
	now := time.Now()
	server.authMu.Lock()
	defer server.authMu.Unlock()
	server.pruneAuthenticatedSessionsLocked(now)
	for key := range server.authenticatedSessions {
		if key.UIN == uin {
			return true
		}
	}
	return false
}

func (server *Server) updateAuthenticatedSessionProfile(remote string, uin uint32, profile game.PlayerProfile) {
	if server.authenticatedSessions == nil || uin == 0 {
		return
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	lease, ok := server.authenticatedSessions[key]
	if !ok || !time.Now().Before(lease.Expires) {
		return
	}
	// Auxiliary shop operations receive a durable profile from the player
	// service. Do not let that snapshot replace the primary socket's temporary
	// client identity in the reconnect lease.
	if game.IsHumanPlayerID(lease.Profile.PlayerID) {
		profile.PlayerID = lease.Profile.PlayerID
	}
	if profile.GameInfo.RoleID != 0 {
		lease.SelectedRoleID = profile.GameInfo.RoleID
	}
	lease.Profile = clonePlayerProfile(profile)
	if lease.SelectedRoleID != 0 {
		lease.Profile.GameInfo.RoleID = lease.SelectedRoleID
	}
	lease.Expires = time.Now().Add(authenticatedSessionLeaseLifetime)
	server.authenticatedSessions[key] = lease
}

func (server *Server) updateAuthenticatedSessionTeam(remote string, uin uint32, teamID byte) {
	if server.authenticatedSessions == nil || uin == 0 || teamID < game.MinRoomTeamID || teamID > game.MaxRoomTeamID {
		return
	}
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	lease, ok := server.authenticatedSessions[key]
	if !ok || !time.Now().Before(lease.Expires) {
		return
	}
	lease.SelectedTeamID = teamID
	lease.Expires = time.Now().Add(authenticatedSessionLeaseLifetime)
	server.authenticatedSessions[key] = lease
}

func (server *Server) forgetAuthenticatedSession(remote string, uin uint32) {
	if server.authenticatedSessions == nil || uin == 0 {
		return
	}
	server.authMu.Lock()
	delete(server.authenticatedSessions, accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin})
	server.authMu.Unlock()
}

func (server *Server) pruneAuthenticatedSessionsLocked(now time.Time) {
	for key, lease := range server.authenticatedSessions {
		if !now.Before(lease.Expires) {
			delete(server.authenticatedSessions, key)
		}
	}
	server.pruneAdventureSecurityLocked(now)
}

func clonePlayerProfile(profile game.PlayerProfile) game.PlayerProfile {
	profile.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
	// PatternPoints is a slice of value structs sharing one backing array on a
	// plain assignment. A settlement projection that does record.PatternPoint +=
	// earned on the clone must not mutate the source session's live array, or
	// one player's mode-rank progress bleeds into another's. Copy it like
	// Inventory so every snapshot is independent.
	profile.PatternPoints = append([]game.PatternPoint(nil), profile.PatternPoints...)
	return profile
}

// A transport lease retains authentication and online routing, but its wallet
// and inventory can predate a later transaction on an auxiliary shop socket.
// Read committed account data before projecting a lease onto a new connection.
func (server *Server) loadReconnectProfile(uin uint32, cached game.PlayerProfile) (game.PlayerProfile, error) {
	if server.playerStore == nil {
		return clonePlayerProfile(cached), nil
	}
	players, err := server.players()
	if err != nil {
		return game.PlayerProfile{}, err
	}
	profile, err := players.Load(context.Background(), uin)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	profile.PlayerID = cached.PlayerID
	profile.SectionID = cached.SectionID
	profile.GameInfo.RoleID = cached.GameInfo.RoleID
	return profile, nil
}

func decodeLegacyOnlineHeartbeatUIN(packet []byte) (uint32, bool) {
	if len(packet) != 24 || binary.BigEndian.Uint16(packet[:2]) != uint16(len(packet)) {
		return 0, false
	}
	uin := binary.BigEndian.Uint32(packet[9:13])
	return uin, uin != 0
}

func (session *connectionSession) setUIN(uin uint32) {
	if session.UIN != uin || uin == 0 {
		session.inventoryExpiries = nil
		session.inventoryPageItems = nil
		session.inventoryPageNext = time.Time{}
		session.inventoryPageVersion = 0
	}
	session.UIN = uin
	session.boundUIN.Store(uin)
	session.liveUIN.Store(uin)
	if uin == 0 {
		session.temporaryPlayerID = 0
		session.livePlayerID.Store(0)
		session.liveSectionID.Store(0)
		session.liveKinIndex.Store(0)
		session.liveRoleID.Store(0)
	} else {
		playerID := session.Profile.PlayerID
		if session.temporaryPlayerID != 0 {
			playerID = session.temporaryPlayerID
			session.Profile.PlayerID = playerID
		}
		session.livePlayerID.Store(uint32(playerID))
		session.liveSectionID.Store(uint32(session.Profile.SectionID))
		session.liveKinIndex.Store(session.Profile.KinIndex)
		session.liveRoleID.Store(uint32(session.selectedRoleID()))
	}
}

func (session *connectionSession) setRoomID(roomID uint16) {
	session.RoomID = roomID
	session.publishLiveRoomID(uint32(roomID))
}

// This changes only the existing lock-free membership projection and its
// mode-0 proof generation. Native mode-1 presence and packet sequences remain.
func (session *connectionSession) publishLiveRoomID(roomID uint32) {
	if session.liveRoomID.Swap(roomID) != roomID {
		session.udpRendezvousRoomEpoch.Add(1)
		if security := session.adventureSecurity.Load(); security != nil {
			security.replay.ClearUDPRendezvous(0)
		}
	}
}

func (session *connectionSession) notePacket(packet []byte) {
	session.lastPacket.Store(append([]byte(nil), packet...))
}

func (session *connectionSession) packetTemplate() []byte {
	value := session.lastPacket.Load()
	if value == nil {
		return nil
	}
	packet, ok := value.([]byte)
	if !ok {
		return nil
	}
	return append([]byte(nil), packet...)
}

func (server *Server) registerLiveSession(session *connectionSession, connection net.Conn, id, local, remote string) bool {
	session.connection = connection
	session.connectionID = id
	session.localAddress = local
	session.remoteAddress = remote
	session.openedAt = time.Now()
	server.liveMu.Lock()
	defer server.liveMu.Unlock()
	if server.ipBanActive(remote, time.Now()) {
		return false
	}
	// Close signals done before scanning liveSessions under this same lock.
	// A socket is therefore either in that scan or rejected here, even when
	// its accepted handler was not scheduled until shutdown had begun.
	select {
	case <-server.done:
		return false
	default:
	}
	if server.liveSessions == nil {
		server.liveSessions = make(map[net.Conn]*connectionSession)
	}
	server.liveSessions[connection] = session
	return true
}

// prepareSessionContinuation runs before handleTCPMessage takes session.mu.
// A config-version request is the first identity-bearing frame on both legacy
// replacement hall connections and a type-2 connection to the shop endpoint.
func (server *Server) prepareSessionContinuation(config ListenerConfig, session *connectionSession, connectionID string, packet []byte) {
	if session == nil || !config.Response.QQTLoginSuccess || session.liveUIN.Load() != 0 {
		return
	}
	request, err := game.DecodeLocalConfigFileRequest(packet)
	if err != nil {
		return
	}
	session.notePacket(packet)
	if config.Response.QQTShopType2Session {
		err = server.bindAuxiliaryShopConnection(session, request.UIN)
		if err == nil {
			server.log(logEvent{
				Level: "info", Event: "shop_session_bound", ConnectionID: connectionID,
				AccountID: fmt.Sprint(request.UIN), Result: "config_file_request",
			})
			return
		}
	} else {
		err = server.bindSessionContinuation(session, request.UIN)
	}
	if err != nil {
		event := "session_continuation_rejected"
		if config.Response.QQTShopType2Session {
			event = "shop_session_rejected"
		}
		server.log(logEvent{
			Level: "warn", Event: event, ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), Result: "config_file_request", ErrorContext: err.Error(),
		})
	}
}

// claimLiveUIN atomically binds one authenticated UIN to one live TCP
// connection. A newer authenticated district login must first retire the old
// owner and wait for departure; this guard never permits overlapping owners.
func (server *Server) claimLiveUIN(session *connectionSession, uin uint32) bool {
	if session == nil || uin == 0 {
		return false
	}
	if server.hasAuthenticatedSession(uin) {
		return false
	}
	server.liveMu.Lock()
	defer server.liveMu.Unlock()
	current := session.liveUIN.Load()
	if current != 0 && current != uin {
		return false
	}
	for _, active := range server.liveSessions {
		if active != session && active.liveUIN.Load() == uin {
			return false
		}
	}
	id, ok := server.allocateTemporaryPlayerIDLocked(session, session.Profile.PlayerID)
	if !ok {
		return false
	}
	session.temporaryPlayerID = id
	session.Profile.PlayerID = id
	session.setUIN(uin)
	return true
}

// bindAuxiliaryShopConnection associates a native type-2 or type-3 shop socket
// with the already authenticated game socket for the same account. It intentionally
// leaves liveUIN at zero: this connection is not a second login, must not
// appear as another lobby player, and must not evict the primary session when
// the shop window closes.
func (server *Server) bindAuxiliaryShopConnection(session *connectionSession, uin uint32) (bindErr error) {
	if session != nil && session.shopSecurity != nil {
		return server.bindSignedShopConnection(session, uin)
	}
	if session == nil || uin == 0 {
		return fmt.Errorf("shop session requires a non-zero UIN")
	}
	server.authMu.Lock()
	required := false
	for grant, security := range server.adventureSecurity {
		if grant.UIN == uin && security.shopRequired && !security.closed {
			required = true
			break
		}
	}
	server.authMu.Unlock()
	if required {
		return fmt.Errorf("shop_proof_required")
	}

	if session.auxiliary {
		if session.UIN != uin {
			return fmt.Errorf("shop session UIN %d cannot be rebound to %d", session.UIN, uin)
		}
		return nil
	}
	// A lobby owner or its replacement is already bound. Do not convert it
	// into a shop socket or acquire its primary's lock while holding its own:
	// departure may be waiting for this continuation in the opposite order.
	if session.liveUIN.Load() != 0 || session.continuation {
		if session.UIN != uin || session.moderationKicked.Load() {
			return fmt.Errorf("shop request does not match the authenticated lobby session")
		}
		return nil
	}
	// Publish before the authoritative ban read: a concurrent GM ban either
	// marks this binding or is observed by the durable lookup below.
	session.boundUIN.Store(uin)
	defer func() {
		if bindErr != nil && session.UIN == 0 {
			session.boundUIN.Store(0)
		}
	}()
	if session.moderationKicked.Load() {
		return fmt.Errorf("account connection was banned")
	}
	if err := server.checkBindingAccountBan(uin); err != nil {
		return err
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, active := range server.liveSessions {
		if active != session && active.liveUIN.Load() == uin {
			primary = active
			break
		}
	}
	server.liveMu.RUnlock()
	if primary == nil {
		lease, ok := server.authenticatedSession(session.remoteAddress, uin)
		if !ok {
			return fmt.Errorf("shop UIN %d has no authenticated primary session or online lease", uin)
		}
		if server.adventureSecurity != nil && (lease.AdventureSecurity == nil || !server.bindAdventureSecurity(session, session.remoteAddress, uin, lease.AdventureSecurity)) {
			return fmt.Errorf("shop login security is unavailable")
		}
		profile, err := server.loadReconnectProfile(uin, lease.Profile)
		if err != nil {
			return fmt.Errorf("reload shop account %d: %w", uin, err)
		}
		session.UIN = uin
		session.boundUIN.Store(uin)
		session.replaceProfile(profile)
		if lease.SelectedRoleID != 0 {
			session.setSelectedRoleID(lease.SelectedRoleID)
		}
		session.setSelectedTeamID(lease.SelectedTeamID)
		session.auxiliary = true
		return nil
	}
	primaryHost := remoteHost(primary.remoteAddress)
	auxiliaryHost := remoteHost(session.remoteAddress)
	if primaryHost == "" || auxiliaryHost == "" || primaryHost != auxiliaryHost {
		return fmt.Errorf("shop UIN %d auxiliary remote host does not match its authenticated primary session", uin)
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	if primary.moderationKicked.Load() || primary.liveUIN.Load() != uin {
		return fmt.Errorf("shop UIN %d primary session ended during binding", uin)
	}
	server.applyPendingSessionProfile(primary)
	if server.adventureSecurity != nil && (primary.adventureSecurity.Load() == nil || !server.bindAdventureSecurity(session, session.remoteAddress, uin, primary.adventureSecurity.Load())) {
		return fmt.Errorf("shop login security is unavailable")
	}
	session.UIN = uin
	session.boundUIN.Store(uin)
	session.replaceProfile(primary.Profile)
	session.setSelectedRoleID(primary.selectedRoleID())
	session.setSelectedTeamID(primary.selectedTeamID())
	session.auxiliary = true
	if primary.moderationKicked.Load() {
		session.markShopModerationKicked()
		return fmt.Errorf("account connection was banned")
	}
	return nil
}

// bindSessionContinuation associates a replacement lobby connection opened by
// a legacy navigation transition with the still-live authenticated connection.
// The replacement deliberately remains non-owning until the old socket closes,
// so normal duplicate-login protection continues to have exactly one owner.
func (server *Server) bindSessionContinuation(session *connectionSession, uin uint32) error {
	if session == nil || uin == 0 {
		return fmt.Errorf("session continuation requires a non-zero UIN")
	}
	session.mu.Lock()
	if session.liveUIN.Load() == uin {
		session.mu.Unlock()
		return nil
	}
	if session.auxiliary || (session.UIN != 0 && session.UIN != uin) {
		session.mu.Unlock()
		return fmt.Errorf("connection cannot continue UIN %d", uin)
	}
	// Publish the candidate before looking up the old owner. If the old socket
	// closes concurrently, its departure path can promote this connection.
	session.UIN = uin
	session.boundUIN.Store(uin)
	session.continuation = true
	session.continuationUIN.Store(uin)
	session.mu.Unlock()
	if session.moderationKicked.Load() {
		server.rollbackSessionContinuation(session, uin)
		return fmt.Errorf("account connection was banned")
	}
	if err := server.checkBindingAccountBan(uin); err != nil {
		server.rollbackSessionContinuation(session, uin)
		return err
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, active := range server.liveSessions {
		if active != session && active.liveUIN.Load() == uin {
			primary = active
			break
		}
	}
	server.liveMu.RUnlock()
	if primary == nil {
		if session.liveUIN.Load() == uin {
			return nil
		}
		lease, ok := server.authenticatedSession(session.remoteAddress, uin)
		if !ok {
			server.rollbackSessionContinuation(session, uin)
			return fmt.Errorf("UIN %d has no authenticated connection or online lease to continue", uin)
		}
		if server.adventureSecurity != nil && (lease.AdventureSecurity == nil || !server.bindAdventureSecurity(session, session.remoteAddress, uin, lease.AdventureSecurity)) {
			server.rollbackSessionContinuation(session, uin)
			return fmt.Errorf("continuation login security is unavailable")
		}
		profile, err := server.loadReconnectProfile(uin, lease.Profile)
		if err != nil {
			server.rollbackSessionContinuation(session, uin)
			return fmt.Errorf("reload continuing account %d: %w", uin, err)
		}
		session.mu.Lock()
		if !server.claimAuthenticatedLease(session, session.remoteAddress, uin, lease) {
			session.mu.Unlock()
			server.rollbackSessionContinuation(session, uin)
			return fmt.Errorf("no compatible authenticated owner or temporary player ID for UIN %d", uin)
		}
		session.replaceProfile(profile)
		profile = clonePlayerProfile(session.Profile)
		session.mu.Unlock()
		if profile.SectionID != 0 {
			_ = server.worldState().EnterLobby(uin, profile)
		}
		server.reconcileContestRuntimeForAccount(uin)
		server.log(logEvent{
			Level: "info", Event: "session_online_lease_resumed", ConnectionID: session.connectionID,
			AccountID: fmt.Sprint(uin), Result: "legacy_udp_presence",
		})
		return nil
	}
	if remoteHost(primary.remoteAddress) == "" || remoteHost(primary.remoteAddress) != remoteHost(session.remoteAddress) {
		server.rollbackSessionContinuation(session, uin)
		return fmt.Errorf("UIN %d continuation remote host does not match", uin)
	}
	primary.mu.Lock()
	if session.liveUIN.Load() == uin {
		primary.mu.Unlock()
		return nil
	}
	if primary.moderationKicked.Load() || primary.liveUIN.Load() != uin {
		primary.mu.Unlock()
		server.rollbackSessionContinuation(session, uin)
		return fmt.Errorf("UIN %d authenticated connection ended during continuation", uin)
	}
	if server.adventureSecurity != nil && (primary.adventureSecurity.Load() == nil || !server.bindAdventureSecurity(session, session.remoteAddress, uin, primary.adventureSecurity.Load())) {
		primary.mu.Unlock()
		server.rollbackSessionContinuation(session, uin)
		return fmt.Errorf("continuation login security is unavailable")
	}
	server.applyPendingSessionProfile(primary)
	profile := clonePlayerProfile(primary.Profile)
	selectedRoleID := primary.selectedRoleID()
	selectedTeamID := primary.selectedTeamID()
	currentMapID := primary.CurrentMapID
	currentGameID := primary.CurrentGameID
	currentStageGameID := primary.CurrentStageGameID
	roomID := primary.RoomID
	temporaryPlayerID := primary.temporaryPlayerID
	if temporaryPlayerID == 0 {
		temporaryPlayerID = primary.Profile.PlayerID
	}
	primary.mu.Unlock()

	session.mu.Lock()
	defer session.mu.Unlock()
	// Departure can promote us after the primary snapshot was copied. Keep
	// the promoted state instead of republishing a stale continuation marker.
	if session.liveUIN.Load() == uin {
		return nil
	}
	session.temporaryPlayerID = temporaryPlayerID
	session.replaceProfile(profile)
	session.setSelectedRoleID(selectedRoleID)
	session.setSelectedTeamID(selectedTeamID)
	session.CurrentMapID = currentMapID
	session.CurrentGameID = currentGameID
	session.CurrentStageGameID = currentStageGameID
	session.RoomID = roomID
	session.publishLiveRoomID(uint32(roomID))
	session.continuation = true
	session.continuationUIN.Store(uin)
	// This replacement has not been promoted yet, but its projection must not
	// resurrect a match that the World no longer owns. Promotion copies the
	// cleaned fields to the successor.
	server.reconcileContestSessionProjection(session)
	server.reconcileContestRuntimeForAccount(uin)
	return nil
}

func (server *Server) rollbackSessionContinuation(session *connectionSession, uin uint32) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.liveUIN.Load() == 0 && session.continuation && session.UIN == uin {
		session.UIN = 0
		session.boundUIN.Store(0)
		session.continuation = false
		session.continuationUIN.Store(0)
	}
}

// promoteSessionContinuation transfers ownership without emitting a false
// disconnect/room-leave when a legacy navigation socket has already identified
// itself as the same account's replacement. Native shop sockets are auxiliary
// and never invoke this ownership transfer.
//
// Do not infer ownership from remote IP, listener and connection age. Local
// multi-client sessions share all three attributes, so that heuristic can bind
// an unrelated client's fresh socket to the departing account and leave a
// blank-profile ghost in the lobby.
func (server *Server) promoteSessionContinuation(departing *connectionSession, connectionID string) bool {
	if departing == nil || departing.liveUIN.Load() == 0 {
		return false
	}
	uin := departing.liveUIN.Load()
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, 1)
	for _, active := range server.liveSessions {
		if active != departing && active.liveUIN.Load() == 0 && active.continuationUIN.Load() == uin {
			candidates = append(candidates, active)
		}
	}
	server.liveMu.RUnlock()
	var continuation *connectionSession
	for _, candidate := range candidates {
		candidate.mu.Lock()
		matches := candidate.continuation && !candidate.auxiliary && candidate.UIN == uin && candidate.liveUIN.Load() == 0
		candidate.mu.Unlock()
		if matches {
			continuation = candidate
			break
		}
	}
	if continuation == nil {
		return false
	}
	// Departure may run before another hall dispatch consumes a purchase
	// invalidation. Refresh before copying that actor's profile to its successor.
	server.applyPendingSessionProfile(departing)
	continuation.mu.Lock()
	// Initial selection is only a snapshot. A closed or rolled-back candidate
	// must not regain authentication or ownership after its departure cleanup.
	if departing.moderationKicked.Load() || continuation.moderationKicked.Load() || continuation.transportClosed.Load() ||
		!continuation.continuation || continuation.auxiliary || continuation.UIN != uin || continuation.liveUIN.Load() != 0 ||
		remoteHost(departing.remoteAddress) == "" || remoteHost(departing.remoteAddress) != remoteHost(continuation.remoteAddress) {
		continuation.mu.Unlock()
		return false
	}
	if server.adventureSecurity != nil && (departing.adventureSecurity.Load() == nil || !server.bindAdventureSecurity(continuation, continuation.remoteAddress, uin, departing.adventureSecurity.Load())) {
		continuation.mu.Unlock()
		return false
	}
	// Registration and relay resolve owners under this same sender lock.
	// Transfer the cached owner and retire the old identity as one boundary,
	// so an initial Type-1 cannot commit a now-retired Session afterwards.
	senderMutex := server.roomPeerUDPSenderMutex(uin)
	senderMutex.Lock()
	continuation.UIN = uin
	continuation.boundUIN.Store(uin)
	continuation.continuation = true
	temporaryPlayerID := departing.temporaryPlayerID
	if temporaryPlayerID == 0 {
		temporaryPlayerID = departing.Profile.PlayerID
	}
	continuation.temporaryPlayerID = temporaryPlayerID
	continuation.replaceProfile(departing.Profile)
	continuation.setSelectedRoleID(departing.selectedRoleID())
	continuation.setSelectedTeamID(departing.selectedTeamID())
	continuation.CurrentMapID = departing.CurrentMapID
	continuation.CurrentGameID = departing.CurrentGameID
	continuation.CurrentStageGameID = departing.CurrentStageGameID
	continuation.RoomID = departing.RoomID
	continuation.publishLiveRoomID(departing.liveRoomID.Load())
	continuation.liveUIN.Store(uin)
	continuation.livePlayerID.Store(uint32(continuation.Profile.PlayerID))
	continuation.continuation = false
	continuation.continuationUIN.Store(0)
	// QQTPPP's Type-1 registration survives this authenticated TCP navigation
	// handoff. Transfer its cached owner before retiring the previous session;
	// the native client does not register again after its observed-endpoint ACK.
	server.transferRoomPeerUDPPresence(departing, continuation)
	continuedBy := continuation.connectionID
	continuation.mu.Unlock()
	departing.retireShopLiveUIN()
	departing.temporaryPlayerID = 0
	departing.livePlayerID.Store(0)
	senderMutex.Unlock()
	// The promoted socket inherited the departing projection. Reconcile it
	// without waiting for a busy dispatcher (the successor may be finishing its
	// own login/config path); a later account guard will retry if skipped.
	if continuation.mu.TryLock() {
		server.reconcileContestSessionProjection(continuation)
		continuation.mu.Unlock()
	}
	// The old socket never reached the normal departure tail because it was
	// replaced. Retire an orphan runtime here so the successor starts clean.
	server.reconcileContestRuntimeForAccount(uin)
	server.log(logEvent{
		Level: "info", Event: "session_continuation_promoted", ConnectionID: continuedBy,
		AccountID: fmt.Sprint(uin), Result: "replaced_" + connectionID,
	})
	return true
}

func (server *Server) syncPrimarySessionProfile(source *connectionSession, uin uint32, profile game.PlayerProfile) {
	server.liveMu.RLock()
	primaries := make([]*connectionSession, 0, 1)
	for _, active := range server.liveSessions {
		if active != source && active.liveUIN.Load() == uin {
			primaries = append(primaries, active)
		}
	}
	server.liveMu.RUnlock()
	for _, primary := range primaries {
		// The source request is serialized under source.mu.  Locking a second
		// connection here creates a cycle when the primary and an auxiliary
		// socket mutate the same account concurrently.  Publish the committed
		// snapshot and let the target apply it under its own dispatcher lock.
		if primary.liveUIN.Load() == uin {
			cloned := clonePlayerProfile(profile)
			primary.pendingProfile.Store(&cloned)
			if primary.mu.TryLock() {
				server.applyPendingSessionProfile(primary)
				primary.mu.Unlock()
			}
		}
	}
	if source != nil {
		server.updateAuthenticatedSessionProfile(source.remoteAddress, uin, profile)
	}
}

// applyPendingSessionProfile runs under the receiving connection's mu. An
// auxiliary operation can publish its result after a newer account transaction
// has committed, so publication order cannot select the authoritative wallet
// or inventory. Treat the handoff as an invalidation and hydrate the current
// durable record when the recipient consumes it. Store-free protocol fixtures
// retain the snapshot handoff without introducing a second connection lock.
func (server *Server) applyPendingSessionProfile(session *connectionSession) {
	if session == nil {
		return
	}
	queued := session.pendingProfile.Swap(nil)
	if queued == nil {
		return
	}
	profile := *queued
	if server.playerStore != nil && session.UIN != 0 {
		players, err := server.players()
		if err == nil {
			profile, err = players.Load(context.Background(), session.UIN)
		}
		if err != nil {
			// Preserve a newer invalidation if one arrived during the read, and
			// retry this one on the next dispatch rather than applying old data.
			session.pendingProfile.CompareAndSwap(nil, queued)
			server.log(logEvent{Level: "error", Event: "session_profile_refresh_failed",
				ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN),
				ErrorContext: err.Error()})
			return
		}
		// The selected district is an online projection, not a saved account
		// setting. Role and temporary actor ID are preserved by replaceProfile.
		profile.SectionID = session.Profile.SectionID
	}
	session.replaceProfile(profile)
}

func (server *Server) unregisterLiveSession(connection net.Conn) {
	server.stopTCP(connection)
	server.liveMu.Lock()
	session := server.liveSessions[connection]
	delete(server.liveSessions, connection)
	delete(server.tcpSenders, connection)
	uin := uint32(0)
	if session != nil {
		uin = session.liveUIN.Load()
	}
	identityStillLive := false
	if uin != 0 {
		for _, active := range server.liveSessions {
			if active.liveUIN.Load() == uin {
				identityStillLive = true
				break
			}
		}
	}
	server.liveMu.Unlock()
	if uin != 0 && !identityStillLive {
		server.clearRoomPeerUDPIdentity(uin)
	}
	if uin != 0 && session != nil && !session.auxiliary && server.playerService != nil {
		if err := server.playerService.StopPetCare(context.Background(), uin, session.connectionID, time.Now()); err != nil {
			server.log(logEvent{Level: "warn", Event: "pet_care_logout_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
		}
	}
}

func (server *Server) liveSessionForConnection(connection net.Conn) *connectionSession {
	server.liveMu.RLock()
	session := server.liveSessions[connection]
	server.liveMu.RUnlock()
	return session
}

// liveRoomRoutingSessions returns the lock-free transport identities currently
// published in one room. A room owns at most one active match, and joining an
// in-match room is rejected by the authoritative room state, so room identity
// is sufficient for the AI runtime's native peer fan-out.
//
// Keep this path independent of session.mu. The AI world loop calls it while
// holding runtime.mu; an in-flight REQUEST_LEAVE_ROOM owns session.mu and must
// acquire runtime.mu to retire the human actor. Waiting for session.mu here
// creates the exact inverse lock order and leaves both the room and live UIN
// permanently retained.
func (server *Server) liveRoomRoutingSessions(roomID uint16) []*connectionSession {
	if roomID == 0 {
		return nil
	}
	server.liveMu.RLock()
	members := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 && session.livePlayerID.Load() != 0 {
			members = append(members, session)
		}
	}
	server.liveMu.RUnlock()
	return members
}

// liveRoomMatchSessions is a settlement snapshot and may wait for each current
// participant's dispatcher mutex. Callers must not already own any session
// mutex; settlement entry points intentionally enforce that boundary.
func (server *Server) liveRoomMatchSessions(roomID uint16, gameID uint32) []*connectionSession {
	return server.liveRoomMatchSessionsWithLockedSession(roomID, gameID, nil)
}

// liveRoomMatchSessionsWithLockedSession is the dispatcher variant. locked must
// be the one session whose mutex the caller already owns; nil means none. Never
// reacquire that non-reentrant mutex, but keep exactly the same membership and
// game checks and lock every other candidate as in the settlement snapshot.
// Only synchronous room-actor dispatchers with the stated lock may pass a
// non-nil session. Post-response and timer settlement callers use the wrapper.
func (server *Server) liveRoomMatchSessionsWithLockedSession(roomID uint16, gameID uint32, locked *connectionSession) []*connectionSession {
	if roomID == 0 || gameID == 0 {
		return nil
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 {
			candidates = append(candidates, session)
		}
	}
	server.liveMu.RUnlock()
	members := make([]*connectionSession, 0, len(candidates))
	for _, session := range candidates {
		if session != locked {
			session.mu.Lock()
		}
		// A busy dispatcher may have queued the real start projection. Consume
		// it under the same session lock before selecting settlement members.
		session.applyPendingProjections()
		matches := session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 && session.CurrentGameID == gameID
		if session != locked {
			session.mu.Unlock()
		}
		if matches {
			members = append(members, session)
		}
	}
	return members
}

// broadcastRoomNotification sends one independently encrypted notification to
// every other live connection currently projected into the room. Each packet
// is based on that recipient's own recent authenticated envelope, so the outer
// UIN is never copied from the actor connection.
func (server *Server) broadcastRoomNotification(roomID uint16, actorUIN uint32, result string, build func(recipientPacket []byte) ([]byte, error)) {
	server.broadcastRoomNotificationWhere(roomID, actorUIN, result, nil, build)
}

func (server *Server) broadcastRoomNotificationWhere(roomID uint16, actorUIN uint32, result string, include func(*connectionSession) bool, build func(recipientPacket []byte) ([]byte, error)) {
	if roomID == 0 || build == nil {
		return
	}
	watchable := false
	if state, active := server.worldState().Room(roomID); active {
		watchable = state.Snapshot().Phase != roomstate.PhasePreparing
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		watching := session.spectatingRoomID.Load() == uint32(roomID)
		if watching && !watchable {
			session.spectatingRoomID.CompareAndSwap(uint32(roomID), 0)
			watching = false
		}
		if (session.liveRoomID.Load() != uint32(roomID) && !watching) || session.liveUIN.Load() == actorUIN {
			continue
		}
		candidates = append(candidates, session)
	}
	server.liveMu.RUnlock()
	recipients := make([]*connectionSession, 0, len(candidates))
	for _, session := range candidates {
		// Routing identity is maintained in atomics.  Do not lock a recipient
		// while a request actor may still be serialized: simultaneous room
		// notifications in opposite directions would otherwise form an ABBA
		// cycle.  include callbacks must inspect only atomic/live immutable data.
		inRoomOrWatching := session.liveRoomID.Load() == uint32(roomID) || session.spectatingRoomID.Load() == uint32(roomID)
		included := inRoomOrWatching && session.liveUIN.Load() != 0 && session.liveUIN.Load() != actorUIN && (include == nil || include(session))
		if included {
			recipients = append(recipients, session)
		}
	}
	for _, recipient := range recipients {
		template := recipient.packetTemplate()
		if len(template) == 0 {
			server.log(logEvent{
				Level: "warn", Event: "room_notification_skipped", ConnectionID: recipient.connectionID,
				RoomID: fmt.Sprint(roomID), Result: result, ErrorContext: "recipient has no local packet template",
			})
			continue
		}
		packet, err := build(template)
		if err != nil {
			server.log(logEvent{
				Level: "error", Event: "room_notification_build_failed", ConnectionID: recipient.connectionID,
				RoomID: fmt.Sprint(roomID), Result: result, ErrorContext: err.Error(),
			})
			continue
		}
		server.enqueueTCP(recipient.connection, recipient.connectionID, recipient.localAddress, recipient.remoteAddress, packet, result)
	}
}

func (server *Server) broadcastSectionNotification(sectionID uint16, actorUIN uint32, result string, destinationUIN uint32, build func(recipientPacket []byte) ([]byte, error)) {
	if sectionID == 0 || build == nil {
		return
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		uin := session.liveUIN.Load()
		if uin == 0 || uin == actorUIN {
			continue
		}
		if destinationUIN != 0 && uin != destinationUIN {
			continue
		}
		candidates = append(candidates, session)
	}
	server.liveMu.RUnlock()
	recipients := make([]*connectionSession, 0, len(candidates))
	for _, session := range candidates {
		if session.liveUIN.Load() != 0 && session.liveUIN.Load() != actorUIN && session.routingSectionID() == sectionID {
			recipients = append(recipients, session)
		}
	}
	server.sendChatNotifications(recipients, result, build)
}

func (server *Server) broadcastDirectNotification(actorUIN, destinationUIN uint32, result string, build func(recipientPacket []byte) ([]byte, error)) {
	if destinationUIN == actorUIN {
		return
	}
	server.sendUINNotification(destinationUIN, result, build)
}

// sendUINNotification is the profile-subsystem equivalent of a direct push.
// Unlike broadcastDirectNotification it intentionally permits delivery back
// to the current actor, which is required when a list response is followed by
// one FRIEND_INFO update per entry.
func (server *Server) sendUINNotification(destinationUIN uint32, result string, build func(recipientPacket []byte) ([]byte, error)) {
	if destinationUIN == 0 || build == nil {
		return
	}
	server.liveMu.RLock()
	recipients := make([]*connectionSession, 0, 1)
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == destinationUIN {
			recipients = append(recipients, session)
			break
		}
	}
	server.liveMu.RUnlock()
	server.sendChatNotifications(recipients, result, build)
}

func (server *Server) sendChatNotifications(recipients []*connectionSession, result string, build func(recipientPacket []byte) ([]byte, error)) {
	for _, recipient := range recipients {
		template := recipient.packetTemplate()
		if len(template) == 0 {
			continue
		}
		packet, err := build(template)
		if err != nil {
			server.log(logEvent{Level: "error", Event: "chat_notification_build_failed", ConnectionID: recipient.connectionID, Result: result, ErrorContext: err.Error()})
			continue
		}
		server.enqueueTCP(recipient.connection, recipient.connectionID, recipient.localAddress, recipient.remoteAddress, packet, result)
	}
}

// projectRoomMatch places every live room member onto the same authoritative
// match identity. Previously only the owner connection received CurrentGameID,
// which made every later event from a second client fail battle lookup.
func (server *Server) projectRoomMatch(roomID uint16, gameID, mapID uint32) {
	server.projectRoomMatchPlayers(roomID, gameID, mapID, nil)
}

// projectRoomMatchFromLockedSession is the in-dispatch variant. The TCP
// dispatcher serializes the actor under actor.mu, so attempting to lock that
// same session again deadlocks after the room has already transitioned to
// PhaseInMatch. That left the lobby advertising an active match while neither
// START_GAME nor GAME_BEGIN could be written to the clients.
func (server *Server) projectRoomMatchFromLockedSession(actor *connectionSession, roomID uint16, gameID, mapID uint32, playerIDs map[uint16]struct{}) {
	server.projectRoomMatchSessions(actor, roomID, gameID, mapID, playerIDs)
}

func (server *Server) projectRoomMatchPlayers(roomID uint16, gameID, mapID uint32, playerIDs map[uint16]struct{}) {
	server.projectRoomMatchSessions(nil, roomID, gameID, mapID, playerIDs)
}

func (server *Server) projectRoomMatchSessions(lockedActor *connectionSession, roomID uint16, gameID, mapID uint32, playerIDs map[uint16]struct{}) {
	if roomID == 0 || gameID == 0 || mapID == 0 {
		return
	}
	server.startRoomCoinNotices(roomID, gameID)
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 {
			candidates = append(candidates, session)
		}
	}
	server.liveMu.RUnlock()
	for _, member := range candidates {
		if member == lockedActor {
			_, selected := playerIDs[member.Profile.PlayerID]
			if playerIDs != nil && !selected {
				continue
			}
			member.CurrentGameID = gameID
			member.CurrentStageGameID = gameID
			member.CurrentMapID = mapID
			server.startCarriedPetRound(member, gameID)
			continue
		}
		playerID := member.routingPlayerID()
		_, selected := playerIDs[playerID]
		if playerIDs != nil && !selected {
			continue
		}
		member.applyOrEnqueueProjection(sessionProjection{
			kind: sessionProjectionStartMatch, roomID: roomID,
			gameID: gameID, stageGameID: gameID, mapID: mapID,
		})
		server.startCarriedPetRound(member, gameID)
	}
}

// projectRoomAdventureStage advances only the client-facing gameplay identity.
// The stable match ID remains unchanged so battle lookup, room ownership and
// settlement continue to describe one multi-stage adventure.
func (server *Server) projectRoomAdventureStageFromLockedSession(lockedActor *connectionSession, roomID uint16, matchGameID, stageGameID, mapID uint32, playerIDs map[uint16]struct{}) {
	if roomID == 0 || matchGameID == 0 || stageGameID == 0 || mapID == 0 {
		return
	}
	if battle, err := server.adventureBattle(matchGameID); err == nil {
		battle.PublishWireStage(matchGameID, stageGameID)
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 {
			candidates = append(candidates, session)
		}
	}
	server.liveMu.RUnlock()
	for _, member := range candidates {
		if member == lockedActor {
			_, selected := playerIDs[member.Profile.PlayerID]
			if member.CurrentGameID != matchGameID || playerIDs != nil && !selected {
				continue
			}
			member.CurrentStageGameID = stageGameID
			member.CurrentMapID = mapID
			continue
		}
		playerID := member.routingPlayerID()
		_, selected := playerIDs[playerID]
		if playerIDs != nil && !selected {
			continue
		}
		member.applyOrEnqueueProjection(sessionProjection{
			kind: sessionProjectionAdvanceStage, roomID: roomID,
			gameID: matchGameID, stageGameID: stageGameID, mapID: mapID,
		})
	}
}

// broadcastMatchNotification re-envelopes a server notification for each
// recipient. The payload is identical, while the outer identity and transport
// correlation always come from that recipient's own authenticated packet.
func (server *Server) broadcastMatchNotification(roomID uint16, actorUIN uint32, result string, notification []byte) {
	server.broadcastMatchNotificationToPlayers(roomID, actorUIN, result, notification, nil)
}

func (server *Server) broadcastMatchNotificationToPlayers(roomID uint16, actorUIN uint32, result string, notification []byte, playerIDs map[uint16]struct{}) {
	if len(notification) == 0 {
		return
	}
	server.broadcastRoomNotificationWhere(roomID, actorUIN, result, func(session *connectionSession) bool {
		if session.spectatingRoomID.Load() == uint32(roomID) {
			return true
		}
		if playerIDs == nil {
			return true
		}
		_, ok := playerIDs[uint16(session.livePlayerID.Load())]
		return ok
	}, func(recipient []byte) ([]byte, error) {
		return game.RebindLocalServerNotification(recipient, notification)
	})
}

// broadcastGlobalNotification sends one native system message to every live
// authenticated session. It deliberately does not use section chat or bugles.
func (server *Server) broadcastGlobalNotification(message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	const prefix = "【系统公告】"
	if !strings.HasPrefix(message, prefix) {
		message = prefix + message
	}

	server.liveMu.RLock()
	var recipients []*connectionSession
	for _, session := range server.liveSessions {
		uin := session.liveUIN.Load()
		if uin == 0 {
			continue
		}
		recipients = append(recipients, session)
	}
	server.liveMu.RUnlock()

	if len(recipients) == 0 {
		return
	}

	server.sendChatNotifications(recipients, "system_broadcast", func(recipientPacket []byte) ([]byte, error) {
		return game.BuildLocalSystemMessageNotification(recipientPacket, message)
	})
}

// BroadcastGlobalNotification is the GM-facing all-online system broadcast.
func (server *Server) BroadcastGlobalNotification(message string) {
	server.broadcastGlobalNotification(message)
}

// uniqueLiveSessions returns one session per logged-in account: a duplicated
// client can hold more than one connection, and a broadcast must not render the
// same line twice on it. The snapshot is taken under the live lock and never
// covers a send.
func (server *Server) uniqueLiveSessions() []*connectionSession {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	recipients := make([]*connectionSession, 0, len(server.liveSessions))
	seen := make(map[uint32]bool, len(server.liveSessions))
	for _, session := range server.liveSessions {
		uin := session.liveUIN.Load()
		if uin == 0 || seen[uin] {
			continue
		}
		seen[uin] = true
		recipients = append(recipients, session)
	}
	return recipients
}

// recipientPlayerID is the DestinationPlayerID for a per-recipient room system
// line. The known-good single-render precedent (the match-start rejection
// prompt) addresses the recipient's own player ID; the broadcast selector
// 0xffff instead makes the client feed the packet to more than one UI target,
// so staff announcements use the recipient's live player ID here.
func recipientPlayerID(session *connectionSession) uint16 {
	if id := session.livePlayerID.Load(); id != 0 && id <= 0xFFFF {
		return uint16(id)
	}
	return game.RoomChatSystemSourcePlayerID
}
