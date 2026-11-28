package probe

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"qqtang/internal/game/clientintegrity15"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type integrity15Scope struct {
	UIN             uint32
	RoomID          uint16
	GameID, StageID uint32
	Security        *adventureLoginSecurity
}

// All accesses occur under the owning connection's normal session mutex.
type integrity15Binding struct {
	Scope              integrity15Scope
	Producer           string
	Challenge          string
	BindingSHA256      string
	MonitorPolicy      bool   // Frozen at READY; a pending monitor can never become a ban.
	MonitorScopeSHA256 string // No producer; only record-only durable identity.
	Modules            []clientintegrity15.ModuleIdentity
	LastSequence       uint32
	LastPayload        string
	LastEvent          string
	LastStatus         string
	DeliveryEpoch      atomic.Uint64 // Monitor notice lifetime; writer predicates never take session.mu.
}

func isIntegrity15Command(content string) bool {
	command, recognized := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return recognized && len(args) >= 2 && args[0] == "integrity15" && (args[1] == "ready" || args[1] == "report" || args[1] == "scope")
}

func (server *Server) currentIntegrity15Scope(session *connectionSession) (integrity15Scope, bool) {
	return server.currentIntegrity15ScopeWithGrantCheck(session, false)
}

// Monitor pre-commit checks must not wait for authMu while holding a SQLite
// writer. The legacy direct transaction still takes authMu before SQLite.
// A contended nonblocking check rejects this attempt without ACK/sequence or
// quota consumption; the same pending report may retry.
func (server *Server) currentIntegrity15ScopeWithGrantCheck(session *connectionSession, nonblocking bool) (integrity15Scope, bool) {
	if session == nil || session.connectionID == "" || session.UIN == 0 || server.validateMatchInputConnection(session) != nil ||
		session.liveUIN.Load() != session.UIN || session.Profile.PlayerID == 0 {
		return integrity15Scope{}, false
	}
	security := session.adventureSecurity.Load()
	if security == nil {
		return integrity15Scope{}, false
	}
	if nonblocking {
		if !server.authMu.TryLock() {
			return integrity15Scope{}, false
		}
	} else {
		server.authMu.Lock()
	}
	current := server.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(session.remoteAddress), UIN: session.UIN}]
	server.authMu.Unlock()
	if current != security || security.identity == ([16]byte{}) {
		return integrity15Scope{}, false
	}
	scope := integrity15Scope{UIN: session.UIN, RoomID: session.RoomID, Security: security}
	member, snapshot, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if session.RoomID == 0 {
		presence, err := server.worldState().LobbyPresence(sessionWorldUIN(session), session.Profile.SectionID)
		if joined || err != nil || presence.PlayerID != session.Profile.PlayerID || session.CurrentGameID != 0 {
			return integrity15Scope{}, false
		}
		return scope, true
	}
	if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID ||
		session.liveRoomID.Load() != uint32(session.RoomID) {
		return integrity15Scope{}, false
	}
	if snapshot.Phase == roomstate.PhasePreparing && snapshot.ActiveGameID == 0 && session.CurrentGameID == 0 {
		return scope, true
	}
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 || snapshot.ActiveGameID != session.CurrentGameID {
		return integrity15Scope{}, false
	}
	scope.GameID, scope.StageID = snapshot.ActiveGameID, snapshot.ActiveGameID
	server.battleMu.RLock()
	adventure := server.battles[scope.GameID]
	competitive := server.competitiveBattles[scope.GameID]
	server.battleMu.RUnlock()
	if adventure != nil {
		if !adventure.HasParticipant(session.Profile.PlayerID) || !adventure.OriginalRewardParticipant(session.Profile.PlayerID, scope.UIN) {
			return integrity15Scope{}, false
		}
		scope.StageID = adventure.WireStageGameID()
	} else if competitive == nil || !competitive.HasParticipant(session.Profile.PlayerID) {
		return integrity15Scope{}, false
	} else if err := validateCompetitiveGameOverParticipant(session, competitive); err != nil {
		return integrity15Scope{}, false
	}
	return scope, scope.StageID != 0
}

func (server *Server) sendIntegrity15Notice(session *connectionSession, scope integrity15Scope, content string) {
	if session.liveUIN.Load() != scope.UIN || session.adventureSecurity.Load() != scope.Security {
		return
	}
	tag, err := scope.Security.replay.SignIntegrity15Notice(scope.Security.identity, content)
	if err != nil {
		return
	}
	content += "|" + tag
	server.sendChatNotifications([]*connectionSession{session}, "qqt_integrity15_control", func(template []byte) ([]byte, error) {
		// The existing raw system-control envelope is private to this recipient
		// and has the same native receiver in both lobby and room contexts.
		return game.BuildLocalRawSectionChatNotification(template, content)
	})
}

// Called only from postResponse after the dispatcher's session lock is released.
// Direct-policy notices retain their existing path; monitor notices recheck
// complete ownership/scope/binding before taking a packet/signature snapshot.
func (server *Server) sendIntegrity15MonitorNotice(session *connectionSession, scope integrity15Scope, binding *integrity15Binding, sequence uint32, content string) {
	if session == nil || binding == nil {
		return
	}
	session.mu.Lock()
	if session.integrity15 != binding || !binding.MonitorPolicy || binding.Scope != scope || binding.LastSequence != sequence || !server.memoryMonitorScopeCurrent(session, scope) {
		session.mu.Unlock()
		return
	}
	epoch := binding.DeliveryEpoch.Load()
	tag, err := scope.Security.replay.SignIntegrity15Notice(scope.Security.identity, content)
	if err != nil {
		session.mu.Unlock()
		return
	}
	connection, id, local, remote := session.connection, session.connectionID, session.localAddress, session.remoteAddress
	template := session.packetTemplate()
	packet, err := game.BuildLocalRawSectionChatNotification(template, content+"|"+tag)
	session.mu.Unlock()
	if err != nil || len(template) == 0 {
		return
	}
	server.enqueueTCPIfCurrent(connection, id, local, remote, packet, "qqt_integrity15_monitor_control", func() bool {
		if session.liveUIN.Load() != scope.UIN || session.liveRoomID.Load() != uint32(scope.RoomID) || session.adventureSecurity.Load() != scope.Security ||
			session.transportClosed.Load() || session.moderationKicked.Load() || binding.DeliveryEpoch.Load() != epoch {
			return false
		}
		_, err := scope.Security.replay.SignIntegrity15Notice(scope.Security.identity, content)
		return err == nil
	})
	// Queue acceptance is not delivery. A world/stage change after this locked
	// snapshot is not made atomic with the eventual network write.
}

func (server *Server) handleIntegrity15Command(session *connectionSession, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_integrity15_rejected"}
	monitor := server.config.EnableIntegrity15Monitor
	if monitor && server.config.EnableIntegrity15DirectBan {
		result.result = "qqt_integrity15_config_conflict"
		return result
	}
	scopeRequest := len(args) >= 2 && args[1] == "scope"
	if !scopeRequest {
		if !monitor && !server.config.EnableIntegrity15DirectBan {
			result.result = "qqt_integrity15_disabled"
			return result
		}
		if server.playerStore == nil {
			result.result = "qqt_integrity15_disabled"
			if monitor {
				result.result = "qqt_integrity15_storage_unavailable"
			}
			return result
		}
	}
	scope, valid := server.currentIntegrity15Scope(session)
	if !valid || monitor && session.spectatingRoomID.Load() != 0 {
		return result
	}
	if len(args) < 3 {
		return result
	}
	unsignedCommand, commandMAC := strings.Join(args[:len(args)-1], " "), args[len(args)-1]
	if !scope.Security.replay.VerifyIntegrity15Command(scope.Security.identity, unsignedCommand, commandMAC) {
		return result
	}
	args = args[:len(args)-1]
	if len(args) == 4 && args[1] == "scope" {
		uin, parseErr := strconv.ParseUint(args[2], 10, 32)
		nonce, nonceErr := hex.DecodeString(args[3])
		if parseErr != nil || uint32(uin) != scope.UIN || nonceErr != nil || len(nonce) != 16 ||
			len(args[3]) != 32 || session.spectatingRoomID.Load() != 0 {
			return result
		}
		phase := "lobby"
		if scope.GameID != 0 {
			phase = "playing"
		} else if scope.RoomID != 0 {
			phase = "room"
		}
		// A signed issuance snapshot, not a promise that the world cannot change.
		// Client expiry is request-send tick+1500ms; READY/report recheck scope.
		var capabilities uint8
		if server.config.EnableIntegrity15Monitor {
			capabilities |= 1
		}
		if server.config.EnableIntegrity15DirectBan {
			capabilities |= 2
		}
		if server.config.EnableMemoryWindowMonitor {
			capabilities |= 4
		}
		if server.config.EnableMemoryWindowV2Monitor {
			capabilities |= 8
		}
		// Even capabilities=0 is signed. The client then backs off for 60s.
		content := fmt.Sprintf("QQT_I15|%d|SCOPE|%s|%d|%d|%d|1500|%s|%d", scope.UIN, args[3], scope.RoomID, scope.GameID, scope.StageID, phase, capabilities)
		result.result = "qqt_integrity15_scope"
		result.postResponse = func() { server.sendIntegrity15Notice(session, scope, content) }
		return result // No READY, binding/producer/sequence mutation or persistence.
	}
	if len(args) == 13 && args[1] == "ready" {
		producer, e0 := hex.DecodeString(args[3])
		uin, e1 := strconv.ParseUint(args[4], 10, 32)
		gameID, e2 := strconv.ParseUint(args[5], 10, 32)
		stageID, e3 := strconv.ParseUint(args[6], 10, 32)
		stamp1, e4 := strconv.ParseUint(args[8], 16, 32)
		size1, e5 := strconv.ParseUint(args[9], 16, 32)
		stamp2, e6 := strconv.ParseUint(args[11], 16, 32)
		size2, e7 := strconv.ParseUint(args[12], 16, 32)
		modules := []clientintegrity15.ModuleIdentity{{ID: 1, SHA256: args[7], Timestamp: uint32(stamp1), ImageSize: uint32(size1)},
			{ID: 2, SHA256: args[10], Timestamp: uint32(stamp2), ImageSize: uint32(size2)}}
		if e0 != nil || len(producer) != 16 || e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil || e7 != nil ||
			uint32(uin) != scope.UIN || uint32(gameID) != scope.GameID || uint32(stageID) != scope.StageID || !clientintegrity15.KnownModules(args[2], modules) {
			if old := session.integrity15; old != nil {
				old.DeliveryEpoch.Add(1)
			}
			session.integrity15 = nil
			result.result = "qqt_integrity15_unsupported_or_unbound"
			return result
		}
		binding := session.integrity15
		if binding == nil || binding.Scope != scope || binding.Producer != args[3] || binding.MonitorPolicy != monitor {
			var nonce [16]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				result.result = "qqt_integrity15_challenge_unavailable"
				return result
			}
			hash := sha256.Sum256([]byte(fmt.Sprintf("integrity15/%x/%s/%s/%d/%d/%d/%d", scope.Security.identity, session.connectionID, args[3], scope.UIN, scope.RoomID, scope.GameID, scope.StageID)))
			monitorScope := ""
			if monitor {
				scopeHash := sha256.Sum256([]byte(fmt.Sprintf("integrity15-monitor-scope/v1/%x/%s/%d/%d/%d/%d", scope.Security.identity, session.connectionID, scope.UIN, scope.RoomID, scope.GameID, scope.StageID)))
				monitorScope = hex.EncodeToString(scopeHash[:])
			}
			if binding != nil {
				binding.DeliveryEpoch.Add(1)
			}
			binding = &integrity15Binding{Scope: scope, Producer: args[3], Challenge: hex.EncodeToString(nonce[:]), BindingSHA256: hex.EncodeToString(hash[:]), Modules: modules,
				MonitorPolicy: monitor, MonitorScopeSHA256: monitorScope}
			session.integrity15 = binding
		}
		content := fmt.Sprintf("QQT_I15|%d|READY|%s|%d|%d|%s|%s|%d", scope.UIN, binding.Challenge, scope.GameID, scope.StageID,
			clientintegrity15.ManifestSHA256(), binding.Producer, scope.RoomID)
		readySequence := binding.LastSequence
		result.result = "qqt_integrity15_ready"
		result.postResponse = func() {
			if monitor {
				server.sendIntegrity15MonitorNotice(session, scope, binding, readySequence, content)
			} else {
				server.sendIntegrity15Notice(session, scope, content)
			}
		}
		return result
	}
	if len(args) != 9 || args[1] != "report" {
		return result
	}
	binding := session.integrity15
	if binding != nil && binding.MonitorPolicy != monitor {
		binding.DeliveryEpoch.Add(1)
		session.integrity15 = nil
		result.result = "qqt_integrity15_policy_changed"
		return result // No cached ACK, transaction or promotion of old pending evidence.
	}
	uin, e1 := strconv.ParseUint(args[3], 10, 32)
	gameID, e2 := strconv.ParseUint(args[4], 10, 32)
	stageID, e3 := strconv.ParseUint(args[5], 10, 32)
	sequence, e4 := strconv.ParseUint(args[6], 10, 32)
	mask, e5 := strconv.ParseUint(args[7], 16, 16)
	bytes, e6 := hex.DecodeString(args[8])
	if binding == nil || binding.Scope != scope || args[2] != binding.Challenge || e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil ||
		uint32(uin) != scope.UIN || uint32(gameID) != scope.GameID || uint32(stageID) != scope.StageID || sequence == 0 || mask > 0x7fff || len(bytes) != 15 {
		return result
	}
	payload := strings.Join(args[7:], " ")
	duplicate := uint32(sequence) == binding.LastSequence && payload == binding.LastPayload
	if !duplicate && sequence != uint64(binding.LastSequence)+1 {
		return result
	}
	var readings []clientintegrity15.Observation
	for i, value := range bytes {
		readings = append(readings, clientintegrity15.Observation{PointID: uint8(i + 1), Actual: value, Readable: mask&(1<<i) != 0})
	}
	// Exact retries bypass only the new-write rate limit, never durable proof.
	// Unchanged/unreadable/point8 data must not turn into a punitive event.
	if monitor && !duplicate && !session.integrity15MonitorLastWrite.IsZero() &&
		time.Since(session.integrity15MonitorLastWrite) < 3*time.Second {
		points, err := clientintegrity15.Evaluate(true, clientintegrity15.ManifestSHA256(), binding.Modules, readings)
		if err != nil {
			return result
		}
		for _, point := range points {
			if point.Verdict == clientintegrity15.ConfirmedByteChange {
				result.result = "qqt_integrity15_monitor_rate_limited"
				return result // No ACK or sequence consumption; same pending report retries.
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var eventID string
	var confirmed int
	var err error
	monitorCurrent := func() bool {
		return server.memoryMonitorScopeCurrent(session, scope) && scope.Security.replay.VerifyIntegrity15Command(scope.Security.identity, unsignedCommand, commandMAC)
	}
	if monitor {
		// No global authentication mutex spans monitor DB work. A contended
		// commit-time auth TryLock rejects this attempt without seq/ACK.
		beforeCommit := func() error {
			if !monitorCurrent() {
				return fmt.Errorf("integrity15 monitor authority or scope changed")
			}
			return nil
		}
		if err = beforeCommit(); err != nil {
			return result
		}
		receipt, writeErr := server.playerStore.RecordIntegrity15Observation(ctx, persistence.Integrity15ObservationRequest{UIN: scope.UIN, RoomID: scope.RoomID, GameID: scope.GameID,
			StageID: scope.StageID, BindingSHA256: binding.BindingSHA256, ScopeSHA256: binding.MonitorScopeSHA256, ManifestSHA256: clientintegrity15.ManifestSHA256(), Modules: binding.Modules, Readings: readings, BoundOnline: true, RequireExisting: duplicate, BeforeCommit: beforeCommit})
		eventID, confirmed, err = receipt.EventID, receipt.Confirmed, writeErr
		if writeErr == nil && receipt.Created {
			session.integrity15MonitorLastWrite = time.Now()
		}
	} else {
		// Preserve the original direct-policy authMu -> DB transaction boundary.
		// This legacy lock order is not claimed to be removed by the monitor fix.
		server.authMu.Lock()
		grant := accountAuthGrant{RemoteHost: remoteHost(session.remoteAddress), UIN: scope.UIN}
		if server.adventureSecurity[grant] != scope.Security || session.moderationKicked.Load() || session.transportClosed.Load() {
			server.authMu.Unlock()
			return result
		}
		receipt, writeErr := server.playerStore.ApplyIntegrity15Ban(ctx, persistence.Integrity15BanRequest{UIN: scope.UIN, RoomID: scope.RoomID, GameID: scope.GameID,
			StageID: scope.StageID, BindingSHA256: binding.BindingSHA256, ManifestSHA256: clientintegrity15.ManifestSHA256(), Modules: binding.Modules, Readings: readings, BoundOnline: true, RequireExisting: duplicate})
		eventID, confirmed, err = receipt.EventID, receipt.Confirmed, writeErr
		server.authMu.Unlock()
	}
	if err != nil {
		result.result = "qqt_integrity15_persistence_failed"
		server.log(logEvent{Level: "error", Event: "integrity15_transaction_failed", AccountID: fmt.Sprint(scope.UIN), ErrorContext: err.Error()})
		return result // Do not acknowledge or consume the retry sequence.
	}
	if monitor && !monitorCurrent() {
		result.result = "qqt_integrity15_scope_unavailable"
		return result
	}
	status := "no_confirmed_change"
	if confirmed > 0 {
		status = "ban_recorded"
		if monitor {
			status = "monitor_recorded"
		}
	}
	if duplicate {
		if eventID != binding.LastEvent || status != binding.LastStatus {
			result.result = "qqt_integrity15_receipt_invalid"
			return result
		}
		// Persistence has read and fully revalidated the original receipt.
		// Keep retry behavior ACK-only: no sequence/write-clock mutation and no
		// ban helper or post-ACK moderation callback, even after a GM clear.
		content := fmt.Sprintf("QQT_I15|%d|ACK|%s|%d|%s|%s", scope.UIN, binding.Challenge, sequence, status, eventID)
		result.result = "qqt_integrity15_duplicate"
		result.postResponse = func() {
			if monitor {
				server.sendIntegrity15MonitorNotice(session, scope, binding, uint32(sequence), content)
			} else {
				server.sendIntegrity15Notice(session, scope, content)
			}
		}
		return result
	}
	binding.LastSequence, binding.LastPayload = uint32(sequence), payload
	binding.LastEvent, binding.LastStatus = eventID, status
	binding.DeliveryEpoch.Add(1)
	content := fmt.Sprintf("QQT_I15|%d|ACK|%s|%d|%s|%s", scope.UIN, binding.Challenge, sequence, status, eventID)
	result.result = "qqt_integrity15_" + status
	result.postResponse = func() {
		if monitor {
			server.sendIntegrity15MonitorNotice(session, scope, binding, uint32(sequence), content)
			return
		}
		server.sendIntegrity15Notice(session, scope, content)
		if !monitor && confirmed > 0 {
			// GM-cleared tombstones remain authoritative on duplicate receipts.
			profile, err := server.playerStore.Load(context.Background(), scope.UIN)
			if err == nil && profile.BanActive(time.Now()) {
				server.gmAccountBanned(scope.UIN)
			}
		}
	}
	return result
}
