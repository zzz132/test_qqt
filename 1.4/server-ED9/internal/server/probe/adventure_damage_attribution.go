package probe

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const adventureDamagePrefix = "QQT_ADAMAGE1|"
const adventureDamageFinishWait = 1500 * time.Millisecond

// This audit is optional. Unreadable/changed DATs disable only the damage
// bonus; they never reject ordinary exploration or change the native HP stream.
func (server *Server) freezeAdventureDamageStage(session *connectionSession, battle *match.AdventureBattle, rule mapdata.AdventureStageRule) {
	if session == nil || battle == nil || server.contest(session.CurrentGameID) != nil || server.contestPlanForRoom(session.RoomID) != nil {
		return
	}
	npcs, _, err := mapdata.LoadAdventureDamageNPCs(server.config.ClientRoot, rule)
	var nonce [16]byte
	if err == nil {
		_, err = rand.Read(nonce[:])
	}
	if err == nil {
		hp := make([]uint16, len(npcs))
		for i, npc := range npcs {
			hp[i] = npc.MaxHP
		}
		if session.adventureDamageVersion.Load() == 2 {
			err = battle.ConfigureAdventureThreatStage(hex.EncodeToString(nonce[:]), battle.WireStageGameID(), rule.MapID, hp)
		} else {
			err = battle.ConfigureAdventureDamageStage(hex.EncodeToString(nonce[:]), battle.WireStageGameID(), rule.MapID, hp)
		}
	}
	if err != nil {
		battle.InvalidateAdventureDamage()
		server.log(logEvent{Level: "debug", Event: "adventure_damage_unavailable", RoomID: fmt.Sprint(session.RoomID), ErrorContext: "ordered NPC snapshot unavailable"})
	}
}

func (server *Server) adventureDamageArmPrefix(session *connectionSession, template []byte, battle *match.AdventureBattle) []byte {
	if session == nil || battle == nil || !session.adventureDamageReady.Load() {
		return nil
	}
	binding, ok := battle.DamageBinding()
	if !ok || !battle.DamageTokenAuthority(binding.Token, recipientPlayerID(session), session.liveUIN.Load()) {
		return nil
	}
	owners := make([]string, len(binding.Owners))
	for i, p := range binding.Owners {
		owners[i] = strconv.Itoa(int(p))
	}
	text := fmt.Sprintf("%sA|%s|%d|%d|%d|%s", adventureDamagePrefix, binding.Token, binding.WireGameID, binding.MapID, binding.NPCCount, strings.Join(owners, ","))
	if binding.Version == 2 {
		if session.adventureDamageVersion.Load() != 2 {
			return nil
		}
		text += "|2"
	}
	packet, err := game.BuildLocalRawSectionChatNotification(template, text)
	if err != nil {
		return nil
	}
	battle.MarkDamageStageArmed(binding.Token)
	return packet
}

func (server *Server) adventureDamagePrefixForGame(session *connectionSession, template []byte, gameID uint32) []byte {
	battle, err := server.adventureBattle(gameID)
	if err != nil {
		return nil
	}
	return server.adventureDamageArmPrefix(session, template, battle)
}

func (server *Server) sendAdventureDamageSeal(roomID uint16, battle *match.AdventureBattle, clear bool) {
	binding, ok := battle.RequestAdventureDamageSeal(clear)
	if !ok {
		return
	}
	server.sendAdventureDamageSealBinding(roomID, battle, binding)
}

func (server *Server) sendAdventureDamageSealBinding(roomID uint16, battle *match.AdventureBattle, binding match.AdventureDamageBinding) {
	room, exists := server.worldState().Room(roomID)
	if !exists {
		return
	}
	current, err := server.adventureBattle(room.Snapshot().ActiveGameID)
	if err != nil || current != battle || !battle.DamageTokenAuthority(binding.Token, binding.Arbitrator, binding.UIN) {
		return
	}
	for _, peer := range server.liveRoomRoutingSessions(roomID) {
		if peer.liveUIN.Load() != binding.UIN || recipientPlayerID(peer) != binding.Arbitrator || !peer.adventureDamageReady.Load() {
			continue
		}
		template := peer.packetTemplate()
		if len(template) == 0 {
			continue
		}
		packet, err := game.BuildLocalRawSectionChatNotification(template, adventureDamagePrefix+"Q|"+binding.Token)
		if err == nil {
			server.enqueueTCP(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, packet, "qqt_adventure_damage_seal_request")
		}
	}
}

func (server *Server) handleAdventureDamageCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_adventure_damage_control"}
	if session == nil || session.UIN == 0 || session.liveUIN.Load() != session.UIN || len(args) < 2 || len(args) > 3 || server.validateMatchInputConnection(session) != nil {
		return result
	}
	if len(args) == 2 {
		if !inRoom {
			return result
		}
		return server.handleAdventureDamageRecord(session, response, args[1])
	}
	// ready uses a separate whitespace argument; report/footer are one bounded
	// ASCII argument. Neither path reuses compatibility-mode arbitrator bypass.
	if args[1] == "ready" && (args[2] == "1" || args[2] == "2") {
		// Capability is connection scoped and may be declared before GAME_BEGIN.
		// It neither opens a game nor changes non-adventure behaviour. A future
		// stage still needs the full independent report/footer to earn a bonus.
		if inRoom {
			member, state, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
			if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID || (state.Phase != roomstate.PhasePreparing && state.Phase != roomstate.PhaseInMatch) {
				return result
			}
		} else if session.RoomID != 0 {
			return result
		}
		session.adventureDamageReady.Store(true)
		if args[2] == "2" {
			session.adventureDamageVersion.Store(2)
		} else {
			session.adventureDamageVersion.Store(1)
		}
		battle, err := server.adventureBattle(session.CurrentGameID)
		if err != nil || server.contest(session.CurrentGameID) != nil {
			return result
		}
		result.response = append(server.adventureDamageArmPrefix(session, response, battle), response...)
		return result
	}
	return result
}

func (server *Server) handleAdventureDamageRecord(session *connectionSession, response []byte, record string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_adventure_damage_record"}
	if len(record) > 480 || !session.adventureDamageReady.Load() || server.validateMatchInputConnection(session) != nil {
		return result
	}
	member, state, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID || state.ActiveGameID != session.CurrentGameID || (state.Phase != roomstate.PhaseInMatch && state.Phase != roomstate.PhaseSettling) {
		return result
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil || server.contest(session.CurrentGameID) != nil {
		return result
	}
	f := strings.Split(record, "|")
	if len(f) < 2 || !battle.DamageTokenAuthority(f[1], session.Profile.PlayerID, session.UIN) {
		return result
	}
	token := f[1]
	message := ""
	reason := uint32(4)
	parse := func(s string, bits int) (uint64, bool) {
		v, e := strconv.ParseUint(s, 10, bits)
		return v, e == nil && strconv.FormatUint(v, 10) == s
	}
	if f[0] == "H" && len(f) == 6 {
		seq, o1 := parse(f[2], 32)
		part, o2 := parse(f[3], 8)
		total, o3 := parse(f[4], 8)
		raw, e := hex.DecodeString(f[5])
		if o1 && o2 && o3 && e == nil && hex.EncodeToString(raw) == f[5] {
			var ack bool
			ack, reason = battle.SubmitAdventureDamageFragment(token, uint32(seq), int(part), int(total), raw)
			if ack {
				message = fmt.Sprintf("%sK|%s|%d", adventureDamagePrefix, token, seq)
			}
		}
	} else if f[0] == "Z" && len(f) == 5 && f[4] == "0" {
		last, o1 := parse(f[2], 32)
		flags, o2 := parse(f[3], 32)
		if o1 && o2 {
			var known bool
			known, reason = battle.SealAdventureDamage(token, uint32(last), uint32(flags))
			if reason == 0 {
				message = fmt.Sprintf("%sS|%s|%d|%d", adventureDamagePrefix, token, last, signupBit(known))
			}
		}
	}
	if reason != 0 {
		battle.InvalidateAdventureDamage()
		message = fmt.Sprintf("%sX|%s|%d", adventureDamagePrefix, token, reason)
	}
	if message != "" {
		packet, e := game.BuildLocalRawSectionChatNotification(response, message)
		if e == nil {
			if reason != 0 {
				last, _ := battle.AdventureDamageLastSequence(token)
				closed, err := game.BuildLocalRawSectionChatNotification(response, fmt.Sprintf("%sS|%s|%d|0", adventureDamagePrefix, token, last))
				if err == nil {
					packet = append(packet, closed...)
				}
			}
			result.response = append(packet, response...)
		}
	}
	return result
}

func (server *Server) observeAdventureDamageEvent(session *connectionSession, wire uint32, event game.GameEvent) {
	if session == nil || session.CurrentGameID == 0 || event.UIN != session.UIN || session.liveUIN.Load() != session.UIN {
		return
	}
	if server.validateMatchInputConnection(session) != nil || server.validateMatchInputMembership(session) != nil {
		return
	}
	battle, e := server.adventureBattle(session.CurrentGameID)
	if e != nil || server.contest(session.CurrentGameID) != nil {
		return
	}
	battle.ObserveAdventureDamageEvent(session.Profile.PlayerID, session.UIN, wire, event)
}

func (server *Server) observeAdventureDamagePackages(session *connectionSession, packages []game.GameplayDataPackage) {
	for _, packet := range packages {
		for _, message := range packet.Messages {
			if message.DataID <= 65535 {
				server.observeAdventureDamageEvent(session, packet.GameID, game.GameEvent{Schema: uint16(message.DataID), Body: message.Data, UIN: session.UIN})
			}
		}
	}
}

func (server *Server) acceptsAdventureDamageHP(session *connectionSession, objectID uint16) bool {
	if session == nil || server.validateMatchInputConnection(session) != nil || server.validateMatchInputMembership(session) != nil {
		return false
	}
	battle, e := server.adventureBattle(session.CurrentGameID)
	if e != nil || !battle.HasNativeNPCEntity(objectID) || !battle.IsArbitrator(session.Profile.PlayerID) || !battle.OriginalRewardParticipant(session.Profile.PlayerID, session.UIN) {
		return false
	}
	_, ok := battle.DamageBinding()
	return ok && server.contest(session.CurrentGameID) == nil
}

func (server *Server) adventureDamageFinishing(session *connectionSession) bool {
	if session == nil {
		return false
	}
	battle, e := server.adventureBattle(session.CurrentGameID)
	return e == nil && battle.AdventureDamageFinishing()
}

type adventureDamageCompletion struct {
	room          uint16
	game, wire    uint32
	token         string
	battle        *match.AdventureBattle
	roomState     *roomstate.State
	base          game.GameOverData
	deadline      time.Time
	retryDeadline time.Time
	retryFailures uint32 // Only accessed by the original room actor.
	// settlementOwner keeps this audit continuation's reward claim stable
	// across its own retries, so a retry cannot look like a new terminal.
	settlementOwner string
	// recipients freezes the exact transaction set of this audit terminal, so
	// an exhausted retry probes the same per-stage events the write claimed.
	recipients    []roomSettlementRecipient
	started, done atomic.Bool
}

// The caller is on the room actor, possibly holding its own session lock.
// Returned scheduling work performs no wait there. Duplicate terminal input
// shares one pending continuation and cannot commit a second reward.
func (server *Server) deferAdventureDamageCompletion(session *connectionSession, battle *match.AdventureBattle, base game.GameOverData) (func(), bool) {
	if !battle.AdventureDamagePending() || !battle.BeginAdventureDamageFinish() {
		return nil, false
	}
	binding, ok := battle.DamageBinding()
	if !ok {
		return nil, false
	}
	base.Results = append([]game.GameResultData(nil), base.Results...)
	if base.CodexAt.IsZero() {
		base.CodexAt = time.Now()
	}
	room, _ := server.worldState().Room(session.RoomID)
	owner := server.newRoomSettlementOwner(session.RoomID, session.CurrentGameID)
	x := &adventureDamageCompletion{room: session.RoomID, game: session.CurrentGameID, wire: binding.WireGameID, token: binding.Token, battle: battle, roomState: room, base: base, deadline: time.Now().Add(adventureDamageFinishWait), retryDeadline: time.Now().Add(roomSettlementRetryTimeout), settlementOwner: owner}
	actual, _ := server.adventureDamageCompletions.LoadOrStore(x.game, x)
	pending := actual.(*adventureDamageCompletion)
	return func() {
		if pending.started.CompareAndSwap(false, true) {
			server.sendAdventureDamageSeal(pending.room, pending.battle, damageGameOverWon(pending.base))
			server.runAfter(0, func() { server.pollAdventureDamageCompletion(pending) })
		}
	}, true
}

func damageGameOverWon(data game.GameOverData) bool {
	for _, r := range data.Results {
		if r.Result == game.GameResultWin {
			return true
		}
	}
	return false
}

func (server *Server) pollAdventureDamageCompletion(p *adventureDamageCompletion) {
	again := false
	retryDelay := 50 * time.Millisecond
	err := runRoomActor(server, p.room, "adventure-damage-finish", func() error {
		if p.done.Load() {
			return nil
		}
		battle, e := server.adventureBattle(p.game)
		state, exists := server.worldState().Room(p.room)
		valid := e == nil && battle == p.battle && exists && state == p.roomState
		if valid {
			snap := state.Snapshot()
			binding, ok := battle.DamageBinding()
			valid = snap.ActiveGameID == p.game && (snap.Phase == roomstate.PhaseInMatch || snap.Phase == roomstate.PhaseSettling) && ok && binding.Token == p.token && binding.WireGameID == p.wire
		}
		if !valid {
			cleanup := &roomActorCompletion{roomID: p.room, gameID: p.game, room: p.roomState, adventure: &adventureRoomSettlementCommit{Battle: p.battle, SettlementOwner: p.settlementOwner}, retry: roomCompletionRetry{deadline: p.retryDeadline}}
			cleanup.retry.failures.Store(p.retryFailures) // Leaving cannot renew the same failed settlement's budget.
			cleanupErr := server.retireAbandonedRoomResultOnRoomActor(cleanup)
			p.done.Store(true)
			server.adventureDamageCompletions.CompareAndDelete(p.game, p)
			return cleanupErr
		}
		if p.retryFailures != 0 && !time.Now().Before(p.retryDeadline) {
			return fmt.Errorf("adventure room settlement retry scheduling budget exhausted")
		}
		if battle.AdventureDamagePending() && time.Now().Before(p.deadline) {
			again = true
			return nil
		}
		if battle.AdventureDamagePending() {
			battle.InvalidateAdventureDamage()
			server.rejectAdventureDamageTimeout(p.room, battle, p.token)
		}
		members := server.liveRoomMatchSessions(p.room, p.game)
		if len(members) == 0 {
			p.done.Store(true)
			server.adventureDamageCompletions.CompareAndDelete(p.game, p)
			server.removeAdventureBattle(p.game)
			return nil
		}
		data := p.base
		data.Results = append([]game.GameResultData(nil), p.base.Results...)
		for i := range data.Results {
			data.Results[i].Fields = append([]game.GameResultField(nil), p.base.Results[i].Fields...)
		}
		server.applyAdventurePetCourageBonus(&data, members, battle)
		display := server.adventureRewardDisplay(data, battle)
		type finalPacket struct {
			recipient *connectionSession
			uin       uint32
			playerID  uint32
			roomEpoch uint64
			bytes     []byte
		}
		var outbound []finalPacket
		for _, member := range members {
			template := member.packetTemplate()
			if len(template) == 0 {
				continue
			}
			packet, e := game.BuildLocalGameOverPushForRecipient(template, p.room, server.nextGameDataSequence(), display)
			if e == nil {
				outbound = append(outbound, finalPacket{member, member.liveUIN.Load(), member.livePlayerID.Load(), member.udpRendezvousRoomEpoch.Load(), packet})
			}
		}
		// A visible GAME_OVER enables the client's next Ready. Complete the
		// authoritative transition first so that first Ready cannot be lost in
		// the old match. The already encoded result belongs to the old game.
		commit := adventureRoomSettlementCommit{GameOver: data, Battle: battle, SettlementOwner: p.settlementOwner, Recipients: &p.recipients}
		if e := server.completeAdventureRoomMatchOnRoomActor(members[0], members[0].connectionID, commit); e != nil {
			if retryableRoomRewardWrite(e) {
				p.retryFailures++
				if p.retryFailures < roomSettlementRetryAttempts && time.Now().Before(p.retryDeadline) {
					again, retryDelay = true, roomSettlementRetryDelay(p.retryFailures)
					return nil
				}
			}
			return e
		}
		for _, out := range outbound {
			peer, uin, playerID, epoch := out.recipient, out.uin, out.playerID, out.roomEpoch
			server.enqueueTCPIfCurrent(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, out.bytes, "qqt_adventure_damage_final_result", func() bool {
				return !peer.transportClosed.Load() && !peer.moderationKicked.Load() && peer.liveUIN.Load() == uin && uin != 0 && peer.liveRoomID.Load() == uint32(p.room) && peer.livePlayerID.Load() == playerID && peer.udpRendezvousRoomEpoch.Load() == epoch
			})
		}
		p.done.Store(true)
		server.adventureDamageCompletions.CompareAndDelete(p.game, p)
		return nil
	})
	if err != nil {
		// This audit terminal returned from its last write without a proven
		// outcome. End the polling loop, but keep the same claim and probe the
		// exact frozen receipts: finalize-only when paid, deny when proven
		// unpaid, Unresolved when the answer is unknown. Never leave the game
		// Claimed/Settling with no convergence path.
		server.log(logEvent{Level: "error", Event: "adventure_damage_completion_failed", RoomID: fmt.Sprint(p.room), ErrorContext: err.Error()})
		p.done.Store(true)
		server.adventureDamageCompletions.CompareAndDelete(p.game, p)
		// A frozen recipient set proves a database attempt exists. Its outcome
		// must be probed even when this last error is a scheduling/deadline
		// error: the previous transaction may already have committed. Only a
		// continuation with no frozen recipient provably never wrote.
		if len(p.recipients) != 0 {
			server.finishAdventureDamageCompletionRecovery(p)
		} else {
			p.battle.EndAdventureDamageFinish()
			server.denyAdventureDamageCompletionWithoutWrite(p)
		}
		return
	}
	if again {
		server.runAfter(retryDelay, func() { server.pollAdventureDamageCompletion(p) })
	}
}

// finishAdventureDamageCompletionRecovery converges the real adventure damage
// terminal through the same durable receipt probe as every other room terminal.
func (server *Server) finishAdventureDamageCompletionRecovery(p *adventureDamageCompletion) {
	if p == nil || p.battle == nil {
		return
	}
	commit := adventureRoomSettlementCommit{GameOver: p.base, Battle: p.battle, SettlementOwner: p.settlementOwner}
	plan := server.roomResultReconcilePlan(p.room, p.game, p.settlementOwner, p.recipients, nil, &commit, false, "")
	server.reconcileExhaustedRoomSettlement(plan)
}

// denyAdventureDamageCompletionWithoutWrite closes an audit terminal that
// failed before its first database write (prepare/setup error). That is a
// proven non-commitment, so the same owner abandons the claim, voids unpaid
// escrow and retires only the captured battle. It is not Unresolved: no
// transaction returned an unknown answer.
func (server *Server) denyAdventureDamageCompletionWithoutWrite(p *adventureDamageCompletion) {
	if p == nil || p.battle == nil {
		return
	}
	lease, err := server.beginRoomSettlementWrite(p.game, p.settlementOwner, server.currentSettlementRoom(p.room))
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_damage_completion_deny_failed", RoomID: fmt.Sprint(p.room), GameID: p.game, ErrorContext: err.Error()})
		return
	}
	lease.Abandon(server.currentSettlementRoom(p.room), "damage_completion_failed_before_write")
	commit := adventureRoomSettlementCommit{Battle: p.battle, SettlementOwner: p.settlementOwner}
	server.finishDeniedRoomSettlementCleanup(server.roomResultReconcilePlan(p.room, p.game, p.settlementOwner, nil, nil, &commit, false, ""))
}

func (server *Server) rejectAdventureDamageTimeout(roomID uint16, battle *match.AdventureBattle, token string) {
	last, ok := battle.AdventureDamageLastSequence(token)
	if !ok {
		return
	}
	for _, peer := range server.liveRoomRoutingSessions(roomID) {
		if !battle.DamageTokenAuthority(token, recipientPlayerID(peer), peer.liveUIN.Load()) {
			continue
		}
		template := peer.packetTemplate()
		x, e := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("%sX|%s|5", adventureDamagePrefix, token))
		if e != nil {
			continue
		}
		s, e := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("%sS|%s|%d|0", adventureDamagePrefix, token, last))
		if e != nil {
			continue
		}
		server.enqueueTCP(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, append(x, s...), "qqt_adventure_damage_timeout_closed")
	}
}
