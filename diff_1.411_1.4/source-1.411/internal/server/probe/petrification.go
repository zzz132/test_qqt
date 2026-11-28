package probe

import (
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func (s *Server) initializePetrification(data game.GameBeginData, m mapdata.CompetitiveMap) {
	b, err := s.competitiveBattle(data.GameID)
	if err != nil {
		return
	}
	if b.BossID() != "ghost_griffin" && b.BossID() != "great_nian" {
		return
	}
	var roster []battleengine.Participant
	for _, p := range data.Players {
		roster = append(roster, battleengine.Participant{PlayerID: p.PlayerID, TeamID: p.TeamID})
	}
	cells := func(in []mapdata.CompetitiveCell) []battleengine.Cell {
		var out []battleengine.Cell
		for _, c := range in {
			out = append(out, battleengine.Cell{Row: int16(c.Row), Col: int16(c.Col)})
		}
		return out
	}
	spawned, err := battleengine.PlaceNativeSpawns(data.SpawnSeed, battleengine.NativeSpawnFree, cells(m.SpawnGroupA), cells(m.SpawnGroupB), roster)
	if err != nil {
		s.log(logEvent{Level: "warn", Event: "petrification_scope_failed", GameID: data.GameID, ErrorContext: err.Error()})
		return
	}
	positions := make(map[uint16][2]uint16)
	for _, p := range spawned {
		positions[p.PlayerID] = [2]uint16{uint16(p.Spawn.Col)*40 + 20, uint16(p.Spawn.Row)*40 + 20}
	}
	b.ConfigurePetrification(positions)
	s.log(logEvent{Level: "info", Event: "petrification_scope_initialized", GameID: data.GameID, Result: fmt.Sprintf("map=%d positions=%d", data.MapID, len(positions))})
}

func (s *Server) petrificationPrefix(id uint32, recipient *connectionSession, template []byte) []byte {
	if recipient == nil || !recipient.petrificationReady.Load() {
		return nil
	}
	b, err := s.competitiveBattle(id)
	if err != nil {
		return nil
	}
	wire, m, nonce := b.PetrificationIdentity()
	if nonce == "" {
		return nil
	}
	p, _ := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PETRIFY|A|%s|%d|%d", nonce, wire, m))
	return p
}

func (s *Server) handlePetrificationCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	r := protocolMessageResult{handled: true, response: response, result: "qqt_petrification_rejected"}
	if (len(args) == 8 || len(args) == 9) && args[1] == "freeze" {
		return s.handlePetrificationFreeze(session, response, args)
	}
	if len(args) == 9 && args[1] == "slide" {
		return s.handlePetrificationSlide(session, response, args)
	}
	if len(args) == 12 && args[1] == "diag" {
		return s.handlePetrificationDiagnostic(session, response, args)
	}
	if (len(args) != 3 && len(args) != 4) || args[1] != "sync" || (len(args) == 4 && args[3] != "3") || s.validateMatchInputConnection(session) != nil || session.UIN == 0 {
		return r
	}
	echo, err := strconv.ParseUint(args[2], 10, 32)
	if err != nil {
		return r
	}
	session.petrificationReady.Store(true)
	session.petrificationSlide.Store(len(args) == 4)
	room, id := session.RoomID, session.CurrentGameID
	r.result = "qqt_petrification_clock"
	r.postResponse = func() {
		s.sendChatNotifications([]*connectionSession{session}, "qqt_petrification_clock", func(t []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(t, fmt.Sprintf("QQT_PETRIFY|S|%d|%d", echo, time.Now().UnixMilli()))
		})
		if id != 0 {
			if prefix := s.petrificationPrefix(id, session, session.packetTemplate()); len(prefix) > 0 {
				s.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, prefix, "qqt_petrification_arm")
				s.sendPetrifications(room, id)
			}
		}
	}
	return r
}

// All I/O is deferred until the sender's session lock is released. There is
// no peer acknowledgement barrier and no match-end or reward wait.
func (s *Server) preparePetrification(session *connectionSession, skill game.NPCUseSkillEvent) func() {
	return s.preparePetrificationObservation(session.RoomID, session.CurrentGameID, session.Profile.PlayerID, 0, skill, "request_play")
}

func (s *Server) preparePetrificationObservation(room uint16, id uint32, sender, boss uint16, skill game.NPCUseSkillEvent, transport string) func() {
	if skill.SkillID != 2 {
		return nil
	}
	b, err := s.competitiveBattle(id)
	if err != nil {
		return nil
	}
	if _, _, nonce := b.PetrificationIdentity(); nonce == "" {
		return nil
	}
	nativeSlide := true
	for _, peer := range s.liveRoomRoutingSessions(room) {
		if !peer.petrificationSlide.Load() {
			nativeSlide = false
			break
		}
	}
	_, existing := b.Petrifications(time.Now())
	for _, cast := range existing {
		if !cast.NativeSlide {
			nativeSlide = false
		}
	}
	p, reason := b.BeginPetrificationObservedWithSlide(sender, boss, skill.ObjectID, skill.Time, time.Now(), nativeSlide)
	if reason != "accepted" {
		if reason != "duplicate_tick" && reason != "target_already_active" && reason != "terminal" {
			return func() {
				s.logQQT4MatchInputRejection(&s.matchInputRejections, &qqt4MatchInputRejection{kind: petrificationSkillInput, cause: fmt.Errorf("petrification %s source=%s sender=%d boss=%d target=%d tick=%d", reason, transport, sender, boss, skill.ObjectID, skill.Time)}, logEvent{Level: "warn", Event: "petrification_cast_rejected", RoomID: fmt.Sprint(room), GameID: id, Result: reason})
			}
		}
		return nil
	}
	return func() {
		s.log(logEvent{Level: "info", Event: "petrification_cast_accepted", RoomID: fmt.Sprint(room), GameID: id, Result: fmt.Sprintf("source=%s sender=%d boss=%d target=%d tick=%d sequence=%d warning_ms=%d stone_ms=%d native_slide=%t", transport, sender, p.Boss, p.Target, p.CastTime, p.Sequence, match.PetrifyWarningMS, p.EndAt-p.StartAt, p.NativeSlide)})
		s.sendPetrifications(room, id)
		s.watchPetrification(room, id, b, p.EndAt)
	}
}

// Call only after the WHOLE authenticated batch has passed validation. Prepare
// state under battle.mu; defer all logging/network work until sender locks end.
func (s *Server) preparePetrificationPackages(room uint16, id uint32, sender uint16, packets []game.GameplayDataPackage, transport string) func() {
	var after func()
	for _, packet := range packets {
		after = appendPostResponse(after, s.preparePetrificationPackage(room, id, sender, packet, transport))
	}
	return after
}

// Ordinary movement packets take this scan without allocating a package list.
func (s *Server) preparePetrificationPackage(room uint16, id uint32, sender uint16, packet game.GameplayDataPackage, transport string) func() {
	var after func()
	for _, message := range packet.Messages {
		if message.DataID != game.NotifyNPCUseSkill {
			continue
		}
		skill, err := game.ParseNPCUseSkillEvent(game.GameEvent{Schema: game.NotifyNPCUseSkill, Body: message.Data})
		if err != nil {
			continue
		}
		boss := packet.PlayerID
		if boss < 20000 {
			boss = 0
		}
		after = appendPostResponse(after, s.preparePetrificationObservation(room, id, sender, boss, skill, transport))
	}
	return after
}

func (s *Server) watchPetrification(room uint16, id uint32, b *match.CompetitiveBattle, end uint64) {
	s.runAfter(250*time.Millisecond, func() {
		current, err := s.competitiveBattle(id)
		if err != nil || current != b {
			return
		}
		state, ok := s.worldState().Room(room)
		if !ok || state.Snapshot().ActiveGameID != id {
			return
		}
		s.sendPetrifications(room, id)
		if uint64(time.Now().UnixMilli()) < end {
			s.watchPetrification(room, id, b, end)
		}
	})
}
func (s *Server) sendPetrifications(room uint16, id uint32) {
	state, ok := s.worldState().Room(room)
	if !ok || state.Snapshot().ActiveGameID != id {
		return
	}
	b, err := s.competitiveBattle(id)
	if err != nil {
		return
	}
	wire, m, nonce := b.PetrificationIdentity()
	if nonce == "" {
		return
	}
	// One bounded complete snapshot permits terminal/death cancellation and
	// clock recovery without replaying entry. Server sequence never restarts.
	now, active := b.Petrifications(time.Now())
	modern := true
	for _, p := range active {
		if !p.NativeSlide {
			modern = false
		}
	}
	// The larger private F3 record remains below the native 1024-byte TDR
	// buffer even with eight maximal identities and timestamps.
	version := "F2"
	if modern {
		version = "F3"
	}
	line := fmt.Sprintf("QQT_PETRIFY|%s|%s|%d|%d|%d", version, nonce, wire, m, now)
	for _, p := range active {
		// End=start+5000 is part of this protocol revision. Omitting the
		// redundant absolute end keeps all eight targets below 500 bytes.
		confirmed := 0
		if p.PositionConfirmed {
			confirmed = 1
		}
		if modern {
			flags := confirmed
			if p.DirectionConfirmed {
				flags |= 2
			}
			if p.Trapped {
				flags |= 4
			}
			line += fmt.Sprintf("|%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d", p.Sequence, p.Target, p.Boss, p.StartAt, p.X, p.Y, flags, p.Direction, p.SlideElapsed, p.SlideX, p.SlideY)
		} else {
			line += fmt.Sprintf("|%d,%d,%d,%d,%d,%d,%d", p.Sequence, p.Target, p.Boss, p.StartAt, p.X, p.Y, confirmed)
		}
	}
	for _, peer := range s.liveRoomRoutingSessions(room) {
		if !peer.petrificationReady.Load() || peer.liveRoomID.Load() != uint32(room) {
			continue
		}
		peerLine := line
		if modern && !peer.petrificationSlide.Load() {
			peerLine = fmt.Sprintf("QQT_PETRIFY|F2|%s|%d|%d|%d", nonce, wire, m, now)
		}
		s.sendChatNotifications([]*connectionSession{peer}, "qqt_petrification_state", func(t []byte) ([]byte, error) { return game.BuildLocalRawSectionChatNotification(t, peerLine) })
	}
}

func (s *Server) handlePetrificationFreeze(session *connectionSession, response []byte, args []string) protocolMessageResult {
	r := protocolMessageResult{handled: true, response: response, result: "qqt_petrification_freeze_rejected"}
	if s.validateMatchInputConnection(session) != nil || s.validateMatchInputMembership(session) != nil || !session.petrificationReady.Load() {
		return r
	}
	b, err := s.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return r
	}
	wire, mapID, nonce := b.PetrificationIdentity()
	values := make([]uint32, 5)
	for i := range values {
		n, e := strconv.ParseUint(args[i+3], 10, 32)
		if e != nil {
			return r
		}
		values[i] = uint32(n)
	}
	if nonce == "" || args[2] != nonce || values[0] != wire || values[1] != mapID || values[3] >= 1600 || values[4] >= 1600 {
		return r
	}
	// Binding is to this connection's player, never a caller-supplied target.
	accepted := false
	if len(args) == 9 {
		direction, e := strconv.ParseUint(args[8], 10, 8)
		if e == nil && direction <= 3 && session.petrificationSlide.Load() {
			accepted = b.ConfirmPetrificationOrigin(session.routingPlayerID(), values[2], uint16(values[3]), uint16(values[4]), byte(direction), time.Now())
		}
	} else {
		accepted = b.ConfirmPetrificationPosition(session.routingPlayerID(), values[2], uint16(values[3]), uint16(values[4]), time.Now())
	}
	if !accepted {
		return r
	}
	room, id := session.RoomID, session.CurrentGameID
	r.result = "qqt_petrification_freeze_confirmed"
	player := session.Profile.PlayerID
	r.postResponse = func() {
		s.log(logEvent{Level: "info", Event: "petrification_position_confirmed", RoomID: fmt.Sprint(room), GameID: id, Result: fmt.Sprintf("target=%d sequence=%d x=%d y=%d", player, values[2], values[3], values[4])})
		s.sendPetrifications(room, id)
	}
	return r
}

func (s *Server) handlePetrificationSlide(session *connectionSession, response []byte, args []string) protocolMessageResult {
	r := protocolMessageResult{handled: true, response: response, result: "qqt_petrification_slide_rejected"}
	if s.validateMatchInputConnection(session) != nil || s.validateMatchInputMembership(session) != nil || !session.petrificationSlide.Load() {
		return r
	}
	b, err := s.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return r
	}
	wire, mapID, nonce := b.PetrificationIdentity()
	v := make([]uint32, 6)
	for i := range v {
		n, e := strconv.ParseUint(args[i+3], 10, 32)
		if e != nil {
			return r
		}
		v[i] = uint32(n)
	}
	if nonce == "" || args[2] != nonce || v[0] != wire || v[1] != mapID || v[3] > 10000 || v[4] >= 1600 || v[5] >= 1600 {
		return r
	}
	if !b.ConfirmPetrificationSlide(session.routingPlayerID(), v[2], uint16(v[3]), uint16(v[4]), uint16(v[5]), time.Now()) {
		return r
	}
	r.result = "qqt_petrification_slide_confirmed"
	room, id := session.RoomID, session.CurrentGameID
	r.postResponse = func() { s.sendPetrifications(room, id) }
	return r
}

func validatePetrificationEvent(b *match.CompetitiveBattle, event game.GameEvent) error {
	if b == nil {
		return nil
	}
	blocked := func(id uint16, tick uint32) error {
		if b.PetrificationBlocks(id, tick, time.Now()) {
			return fmt.Errorf("petrified player %d cannot move or place a bubble", id)
		}
		return nil
	}
	switch event.Schema {
	case game.PlayerUseBomb, game.NotifyPlayerUseBomb:
		p, err := game.ParsePlayerUseBombEvent(game.GameEvent{Schema: game.PlayerUseBomb, Body: event.Body})
		if err != nil {
			return err
		}
		return blocked(p.PlayerID, p.ClientTime)
	case game.PlayerMoveSchema:
		p, err := game.ParsePlayerMove(event.Body)
		if err != nil {
			return err
		}
		for _, e := range p.Entries {
			if err := blocked(e.PlayerID, e.Move.TimeStamp); err != nil {
				return err
			}
		}
	}
	return nil
}
func observePetrificationMovement(b *match.CompetitiveBattle, event game.GameEvent) {
	if b == nil || event.Schema != game.PlayerMoveSchema {
		return
	}
	p, err := game.ParsePlayerMove(event.Body)
	if err != nil {
		return
	}
	for _, e := range p.Entries {
		b.ObservePetrificationPosition(e.PlayerID, e.Move.TimeStamp, e.Move.CurrentPosX, e.Move.CurrentPosY, time.Now())
	}
}

func (s *Server) handlePetrificationDiagnostic(session *connectionSession, response []byte, args []string) protocolMessageResult {
	r := protocolMessageResult{handled: true, response: response, result: "qqt_petrification_diagnostic_rejected"}
	if s.validateMatchInputConnection(session) != nil || s.validateMatchInputMembership(session) != nil || !session.petrificationReady.Load() {
		return r
	}
	b, err := s.competitiveBattle(session.CurrentGameID)
	if err != nil {
		return r
	}
	wire, mapID, nonce := b.PetrificationIdentity()
	if nonce == "" || args[2] != nonce {
		return r
	}
	values := make([]uint64, 9)
	for i := range values {
		n, e := strconv.ParseUint(args[i+3], 10, 32)
		if e != nil {
			return r
		}
		values[i] = n
	}
	if values[0] != uint64(wire) || values[1] != uint64(mapID) {
		return r
	}
	now := time.Now()
	if now.Before(session.petrificationDiagnosticNext) {
		return r
	}
	session.petrificationDiagnosticNext = now.Add(5 * time.Second)
	room, uin := session.RoomID, session.UIN
	result := fmt.Sprintf("skill_observed=%d reliable_reported=%d snapshots_received=%d native_talk=%d fallback_talk=%d stone_applied=%d state_skipped=%d", values[2], values[3], values[4], values[5], values[6], values[7], values[8])
	r.result = "qqt_petrification_diagnostic"
	r.postResponse = func() {
		s.log(logEvent{Level: "info", Event: "petrification_client_diagnostic", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(room), GameID: wire, Result: result})
	}
	return r
}
