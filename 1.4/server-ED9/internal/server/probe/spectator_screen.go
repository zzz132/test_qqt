package probe

// Live spectators see only a participant's 600x520 battle viewport. The
// original client has no late-join scene snapshot, so this separate channel
// relays rendered frames without creating a player, peer or match participant.
import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"net"
	"strconv"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/persistence"
)

const screenMaxJPEG = 60000
const spectatorFrameInterval = time.Second / 10

type spectatorScreenGrant struct {
	owner                  *connectionSession
	uin                    uint32
	roomID                 uint16
	gameID                 uint32
	publish                bool
	source                 *spectatorScreenGrant
	lastSeen               time.Time
	frameAt                time.Time
	lastUpload             time.Time // next upload deadline; allows small network jitter
	frame                  []byte
	rewardAvailability     *match.RewardAvailability
	rewardProofAt          time.Time
	sceneProbeAt           time.Time
	sceneJPEGOnly          bool
	scene                  *scenePublisher
	sequence               uint32
	authority              string
	firstFramePublished    bool
	firstFrameDelivered    bool
	revokedReason          string
	transportFailureLogged bool
	contest                *contestRuntime
	replay                 *contests.Replay
	replayStart            time.Time
	replayLength           uint32
	replayScene            *contests.SceneStream
	archivedSceneSequence  uint32
}

func (server *Server) screenGrantValid(g *spectatorScreenGrant) bool {
	return server.screenGrantFailure(g) == ""
}

func (server *Server) screenGrantFailure(g *spectatorScreenGrant) string {
	if g == nil || g.owner == nil || g.owner.transportClosed.Load() || g.owner.moderationKicked.Load() ||
		g.owner.liveUIN.Load() != g.uin {
		return "session_unavailable"
	}
	if g.revokedReason != "" {
		return g.revokedReason
	}
	if g.replay != nil {
		if g.owner.liveRoomID.Load() != 0 {
			return "viewer_joined_room"
		}
		return ""
	}
	if g.publish && g.contest != nil && g.contest.screenFinishing(time.Now()) {
		return ""
	}
	state, ok := server.worldState().Room(g.roomID)
	if !ok {
		return "room_missing"
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID != g.gameID {
		return "match_changed_or_ended"
	}
	if g.publish {
		membership, _, valid := server.confirmedPlayerRoom(g.owner)
		if !valid || membership.RoomID != g.roomID || uint16(g.owner.liveRoomID.Load()) != g.roomID {
			return "source_room_membership_changed"
		}
		return ""
	}
	if _, _, joined := server.confirmedPlayerRoom(g.owner); joined || g.owner.liveRoomID.Load() != 0 {
		return "viewer_joined_room"
	}
	if reason := server.screenGrantFailure(g.source); reason != "" {
		return "source_" + reason
	}
	return ""
}

func screenLogEvent(g *spectatorScreenGrant, event, result string) logEvent {
	record := logEvent{Level: "info", Event: event, ConnectionID: g.owner.connectionID, AccountID: fmt.Sprint(g.uin), RoomID: fmt.Sprint(g.roomID), GameID: g.gameID, Result: result}
	if g.source != nil {
		record.TargetAccountID = fmt.Sprint(g.source.uin)
	}
	return record
}

// Called only with screenMu held. Tickets are deliberately never logged.
func (server *Server) revokeScreenGrant(ticket string, g *spectatorScreenGrant, reason string) {
	delete(server.screenGrants, ticket)
	if g.publish {
		g.rewardAvailability.Suspend(time.Now())
	}
	g.revokedReason, g.frame = reason, nil
	event := screenLogEvent(g, "spectator_grant_ended", "ended")
	if g.replay != nil {
		g.replay.Close()
		event.Event = "contest_replay_ended"
	}
	event.RejectReason = reason
	server.log(event)
}

func (server *Server) pruneScreenGrants(now time.Time) {
	for ticket, grant := range server.screenGrants {
		reason := server.screenGrantFailure(grant)
		if reason == "" && now.Sub(grant.lastSeen) > 20*time.Second {
			reason = "heartbeat_timeout"
		}
		if reason != "" {
			server.revokeScreenGrant(ticket, grant, reason)
		}
	}
}

// Called under the primary session's lock. The mutex below never locks any
// other session: live identity, room and connection state are atomic.
func (server *Server) executeSpectatorScreenCommand(session *connectionSession, args []string) string {
	uin := session.UIN
	reply := func(body string) string { return fmt.Sprintf("QQT_SPECTATE|%d|%s", uin, body) }
	if uin == 0 || session.liveUIN.Load() != uin || len(args) < 2 {
		return reply("ERR|请先登录。")
	}
	if args[1] == "status" {
		allowed := 0
		if _, err := server.patrolWatchAuthority(uin); err == nil {
			allowed = 1
		}
		return reply(fmt.Sprintf("CAP|%d", allowed))
	}
	requestedRoom := uint16(0)
	reject := func(reason, message string) string {
		if args[1] == "watch" {
			server.log(logEvent{Level: "warn", Event: "spectator_watch_rejected", AccountID: fmt.Sprint(uin),
				RoomID: fmt.Sprint(requestedRoom), SessionRoomID: roomIDPointer(uint16(session.liveRoomID.Load())), Result: "rejected", RejectReason: reason})
		}
		return reply("ERR|" + message)
	}
	if args[1] == "watch" {
		if len(args) == 3 {
			if value, err := featureUint(args[2], 16); err == nil {
				requestedRoom = uint16(value)
			}
		}
		server.log(logEvent{Level: "info", Event: "spectator_watch_requested", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(requestedRoom), Result: "requested"})
	}
	server.screenMu.Lock()
	defer server.screenMu.Unlock()
	now := time.Now()
	server.pruneScreenGrants(now)
	if args[1] == "off" {
		for ticket, grant := range server.screenGrants {
			if grant.owner == session {
				server.revokeScreenGrant(ticket, grant, "user_exit")
			}
		}
		return reply("END|已退出旁观。")
	}
	grant := &spectatorScreenGrant{owner: session, uin: uin, lastSeen: now}
	if args[1] == "source" {
		if session.RoomID == 0 || session.CurrentGameID == 0 {
			return reply("ERR|对局画面尚未就绪。")
		}
		grant.roomID = session.RoomID
		membership, snapshot, ok := server.confirmedPlayerRoom(session)
		if !ok || membership.RoomID != session.RoomID || snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID != session.CurrentGameID {
			return reply("ERR|对局已结束。")
		}
		grant.gameID, grant.publish = snapshot.ActiveGameID, true
		grant.rewardAvailability = server.matchRewardAvailability(grant.gameID, session.Profile.PlayerID)
		if server.spectatorRewardChecksEnabled() && grant.rewardAvailability == nil {
			return reply("ERR|对局观战校验尚未就绪，请稍后重试。")
		}
		grant.contest = server.contest(grant.gameID)
	} else if args[1] == "watch" && len(args) == 3 {
		authority, err := server.patrolWatchAuthority(uin)
		if err != nil {
			return reject("permission_denied", "该账号没有旁观权限。")
		}
		if _, _, joined := server.confirmedPlayerRoom(session); joined || session.RoomID != 0 || session.CurrentGameID != 0 {
			return reject("viewer_in_room", "请先退出自己的房间和对局。")
		}
		roomID, err := featureUint(args[2], 16)
		if err != nil || roomID == 0 {
			return reject("invalid_room_id", "房间号无效。")
		}
		state, ok := server.worldState().Room(uint16(roomID))
		if !ok {
			return reject("room_missing", "该房间不存在，请重新查询玩家当前房间。")
		}
		snapshot := state.Snapshot()
		if snapshot.Phase != roomstate.PhaseInMatch {
			return reject("room_not_in_match", "只能旁观已经开局的房间。")
		}
		for _, candidate := range server.screenGrants {
			if !candidate.publish || candidate.roomID != uint16(roomID) || !server.screenGrantValid(candidate) || now.Sub(candidate.lastSeen) > 3*time.Second {
				continue
			}
			// Prefer the room owner, then a stable connected participant.
			if grant.source == nil || candidate.uin < grant.source.uin || uint16(candidate.owner.livePlayerID.Load()) == snapshot.OwnerID {
				grant.source = candidate
			}
			if uint16(candidate.owner.livePlayerID.Load()) == snapshot.OwnerID {
				break
			}
		}
		if grant.source == nil {
			return reject("no_live_screen_source", "该房间暂无画面，请让参战玩家更新客户端后重新开局。")
		}
		grant.roomID, grant.gameID = uint16(roomID), snapshot.ActiveGameID
		grant.authority = authority
	} else {
		return reject("invalid_request", "旁观请求无效。")
	}
	_, port, err := net.SplitHostPort(session.localAddress)
	if err != nil {
		return reject("screen_address_unavailable", "画面连接地址不可用。")
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return reject("screen_ticket_unavailable", "画面连接暂不可用。")
	}
	if !grant.publish {
		if err := server.playerStore.RecordPatrolAction(context.Background(), persistence.ModerationAction{
			ActorUIN: uin, ActorAuthority: grant.authority, Action: "spectator_request", RoomID: grant.roomID,
			TargetUIN: grant.source.uin, Reason: "旁观请求已授权，等待首帧；不占座"}); err != nil {
			return reject("audit_failed", "旁观记录失败。")
		}
	}
	if server.screenGrants == nil {
		server.screenGrants = make(map[string]*spectatorScreenGrant)
	}
	for ticket, old := range server.screenGrants {
		if old.owner == session {
			server.revokeScreenGrant(ticket, old, "replaced")
		}
	}
	ticket := hex.EncodeToString(secret)
	server.screenGrants[ticket] = grant
	mode := "VIEW"
	if grant.publish {
		mode = "SOURCE"
		server.log(screenLogEvent(grant, "spectator_source_authorized", "source_ready"))
	} else {
		server.log(screenLogEvent(grant, "spectator_watch_authorized", "waiting_for_first_frame"))
	}
	return reply(mode + "|" + ticket + "|" + port + "|" + strconv.Itoa(int(grant.roomID)))
}

// QSV1 uses the listener's existing big-endian length framing. Every request
// carries a 256-bit ticket bound to a live, authenticated primary connection
// and the same remote host; never accept UIN alone as authentication.
func (server *Server) spectatorScreenReply(remote string, data []byte) []byte {
	fail := func() []byte { return []byte{'E'} }
	if len(data) < 73 || len(data) > 73+screenMaxJPEG || int(binary.BigEndian.Uint32(data)) != len(data) {
		return fail()
	}
	server.screenMu.Lock()
	locked := true
	var capturedRun *contestRuntime
	var capturedJPEG []byte
	var capturedScene []byte
	var capturedMaterials map[string][]byte
	defer func() {
		if locked {
			server.screenMu.Unlock()
		}
		if capturedRun != nil {
			if len(capturedScene) > 0 {
				server.contestCaptureScene(capturedRun, capturedScene, capturedMaterials)
			} else {
				server.contestCapture(capturedRun, time.Now(), capturedJPEG)
			}
		}
	}()
	now := time.Now()
	server.pruneScreenGrants(now)
	grant := server.screenGrants[string(data[9:73])]
	if grant == nil || remoteHost(remote) != remoteHost(grant.owner.remoteAddress) {
		return fail()
	}
	grant.lastSeen = now
	switch data[8] {
	case 'G':
		reply := server.sceneReceiveLocked(grant, now, data)
		if grant.contest != nil && grant.contest.archive != nil && grant.contest.archive.AcceptsScene() && grant.scene != nil && grant.scene.sequence != grant.archivedSceneSequence {
			capturedRun = grant.contest
			capturedScene = append([]byte(nil), grant.scene.frame...)
			capturedMaterials = map[string][]byte{}
			for _, key := range grant.scene.references {
				capturedMaterials[key] = grant.scene.assets[key].compressed
			}
			grant.archivedSceneSequence = grant.scene.sequence
		}
		return reply
	case 'Q', 'P':
		if !grant.publish || (data[8] == 'Q' && len(data) != 73) {
			return fail()
		}
		if data[8] == 'Q' {
			refreshSpectatorRewards(grant, now)
		}
		demand := server.sceneDemandLocked(grant, now)
		if demand == 'I' {
			grant.frame = nil
			return []byte{'I'}
		}
		if data[8] == 'P' {
			if now.Add(5 * time.Millisecond).Before(grant.lastUpload) {
				return []byte{demand}
			}
			if grant.lastUpload.IsZero() || now.Sub(grant.lastUpload) > spectatorFrameInterval {
				grant.lastUpload = now
			}
			grant.lastUpload = grant.lastUpload.Add(spectatorFrameInterval)
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data[73:]))
			if err != nil || cfg.Width != 600 || cfg.Height != 520 {
				grant.rewardAvailability.Suspend(now)
				grant.rewardProofAt = time.Time{}
				return fail()
			}
			if rewardProofDue(grant, now) {
				// Decode only a periodic proof outside the global spectator lock.
				// Revalidate the ticket after decoding; off/replacement must win.
				proofAt := now
				locked = false
				server.screenMu.Unlock()
				_, proofErr := jpeg.Decode(bytes.NewReader(data[73:]))
				server.screenMu.Lock()
				locked = true
				now = time.Now()
				if server.screenGrants[string(data[9:73])] != grant || !server.screenGrantValid(grant) {
					return fail()
				}
				if proofErr != nil {
					grant.rewardAvailability.Suspend(now)
					grant.rewardProofAt = time.Time{}
					return fail()
				}
				grant.rewardProofAt = proofAt
			}
			refreshSpectatorRewards(grant, now)
			grant.frame = append(grant.frame[:0], data[73:]...)
			grant.frameAt = now
			grant.sequence++
			if grant.contest != nil && grant.contest.archive != nil && (!grant.contest.archive.NegotiatingFormat() || grant.contest.viewportFallbackReady(now)) {
				capturedRun = grant.contest
				capturedJPEG = append([]byte(nil), data[73:]...)
			}
			if !grant.firstFramePublished {
				grant.firstFramePublished = true
				server.log(screenLogEvent(grant, "spectator_source_first_frame", "frame_received"))
			}
		}
		return []byte{server.sceneDemandLocked(grant, now)}
	case 'V':
		if grant.publish || len(data) != 77 {
			return fail()
		}
		if grant.replay != nil {
			replay := grant.replay
			if replay.SceneFormat() {
				if binary.BigEndian.Uint32(data[73:])&0x80000000 == 0 {
					return fail()
				}
				if grant.replayScene == nil {
					grant.replayScene = contests.NewSceneStream(replay)
				}
				stream := grant.replayScene
				server.screenMu.Unlock()
				locked = false
				var response []byte
				var err error
				if replay.ServerDataFormat() {
					response, err = stream.DataChunkAt(now, grant.replayLength, binary.BigEndian.Uint32(data[73:])&0x7fffffff)
				} else {
					response, err = stream.ChunkAt(now, grant.replayLength)
				}
				if err != nil {
					return fail()
				}
				return response
			}
			elapsed := now.Sub(grant.replayStart).Milliseconds()
			if elapsed < 0 {
				elapsed = 0
			}
			if elapsed > int64(grant.replayLength) {
				elapsed = int64(grant.replayLength)
			}
			server.screenMu.Unlock()
			locked = false
			seq, frame, err := replay.Frame(uint32(elapsed))
			if err != nil {
				return fail()
			}
			if len(frame) == 0 {
				return []byte{'W'}
			}
			return append(binary.BigEndian.AppendUint32([]byte{'F'}, seq), frame...)
		}
		// Revoking the stored role terminates the current view, too.
		if _, err := server.patrolWatchAuthority(grant.uin); err != nil {
			server.revokeScreenGrant(string(data[9:73]), grant, "permission_revoked")
			return fail()
		}
		source := grant.source
		if now.Sub(source.lastSeen) > 3*time.Second {
			server.revokeScreenGrant(string(data[9:73]), grant, "source_heartbeat_timeout")
			return fail()
		}
		if len(source.frame) == 0 || now.Sub(source.frameAt) > 2*time.Second || source.sequence == binary.BigEndian.Uint32(data[73:])&0x7fffffff {
			return []byte{'W'}
		}
		result := []byte{'F'}
		result = binary.BigEndian.AppendUint32(result, source.sequence)
		return append(result, source.frame...)
	case 'D':
		if !grant.publish || grant.contest == nil || len(data) != 85 {
			return fail()
		}
		r := grant.contest
		seq, tick, damage := binary.BigEndian.Uint32(data[73:77]), binary.BigEndian.Uint32(data[77:81]), binary.BigEndian.Uint32(data[81:85])
		server.screenMu.Unlock()
		locked = false
		if server.contestDamage(r, seq, tick, damage, now) {
			return []byte{'A'}
		}
		return fail()
	default:
		return fail()
	}
}

// Replay failures stay distinct so a missing original, a damaged original and
// a permission problem are not collapsed into a false "complete" replay.
func contestReplayFailureMessage(err error) string {
	var selection *contests.ReplaySelectionError
	if !errors.As(err, &selection) || len(selection.Failures) == 0 {
		return "录像缺失或校验失败，无法回看"
	}
	reasons := map[string]bool{}
	for _, failure := range selection.Failures {
		if failure.Reason == contests.ReplayFailurePermission {
			return "录像文件无权读取，无法回看"
		}
		if failure.Reason == contests.ReplayFailureUnavailable {
			return "录像文件暂时无法读取，请稍后重试"
		}
		reasons[failure.Reason] = true
	}
	switch {
	case len(reasons) == 1 && reasons[contests.ReplayFailureMissing]:
		return "录像文件缺失，无法回看"
	case len(reasons) == 1 && reasons[contests.ReplayFailureIncomplete]:
		return "录像尚未录制完整，无法回看"
	case len(reasons) == 1 && reasons[contests.ReplayFailureCorrupt]:
		return "录像文件校验失败，无法回看"
	default:
		return "录像缺失或校验失败，无法回看"
	}
}

func (server *Server) createContestReplay(session *connectionSession, result contests.Result) string {
	return server.createContestReplayContext(context.Background(), session, result)
}

// Version-two requests bound checksum IO to their request lifetime. The old
// helper retains its original response shape and background-context behavior.
func (server *Server) createContestReplayContext(ctx context.Context, session *connectionSession, result contests.Result) string {
	fail := func(value string) string { return eventRecord(session.UIN, "ERR", eventText(value)) }
	// Both classes can be complete at once. Open the original archive first;
	// a damaged/missing original may fall back to the explicitly labelled
	// server-data schematic, but the digest and file always come from the same
	// class. ReplaySHA256() keeps its ranking/cache semantics and is not used
	// to choose the playback source here.
	selection, err := contests.SelectReplayContext(ctx, server.playerStore.ContestArchiveRoot(), result)
	if err != nil {
		if ctx.Err() != nil {
			return fail("录像读取超时或已取消，请重试")
		}
		return fail(contestReplayFailureMessage(err))
	}
	replay := selection.Replay
	if selection.Source == contests.ReplaySourceServerData && len(selection.Fallbacks) > 0 && server.logWriter != nil {
		failure := selection.Fallbacks[0]
		server.log(logEvent{Level: "warn", Event: "contest_replay_schematic_fallback", AccountID: fmt.Sprint(session.UIN), MapID: result.MapID, Result: string(selection.Source), RejectReason: failure.Reason, ErrorContext: failure.Err.Error()})
	}
	_, port, err := net.SplitHostPort(session.localAddress)
	if err != nil {
		replay.Close()
		return fail("录像连接地址不可用")
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		replay.Close()
		return fail("录像连接不可用")
	}
	now := time.Now()
	ticket := hex.EncodeToString(secret)
	server.screenMu.Lock()
	defer server.screenMu.Unlock()
	if ctx.Err() != nil {
		replay.Close()
		return fail("录像读取超时或已取消，请重试")
	}
	server.pruneScreenGrants(now)
	for key, old := range server.screenGrants {
		if old.owner == session {
			server.revokeScreenGrant(key, old, "replaced")
		}
	}
	if server.screenGrants == nil {
		server.screenGrants = make(map[string]*spectatorScreenGrant)
	}
	length := result.RecordingMS
	if length == 0 {
		length = result.ElapsedMS
	}
	server.screenGrants[ticket] = &spectatorScreenGrant{owner: session, uin: session.UIN, lastSeen: now, replay: replay, replayStart: now, replayLength: length}
	if replay.ServerDataFormat() {
		return eventRecord(session.UIN, "VIEW", ticket, port, length, eventText(result.Nickname), contests.ServerDataReplayFormat)
	}
	return eventRecord(session.UIN, "VIEW", ticket, port, length, eventText(result.Nickname))
}

func (server *Server) handleSpectatorScreenFrame(connection net.Conn, remote string, data []byte) bool {
	server.transportTraffic.record(time.Now(), trafficSpectatorTCP, transportLaneReport{InputPackets: 1, InputBytes: uint64(len(data) + 4)})
	payload := server.spectatorScreenReply(remote, data)
	frame := make([]byte, 4, len(payload)+4)
	binary.BigEndian.PutUint32(frame, uint32(len(payload)+4))
	frame = append(frame, payload...)
	if err := connection.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		server.recordScreenTransportFailure(remote, data, "write_deadline_failed", err.Error())
		return false
	}
	for len(frame) != 0 {
		n, err := connection.Write(frame)
		delta := transportLaneReport{}
		if n > 0 && n <= len(frame) {
			delta.OutputWrites, delta.OutputBytes = 1, uint64(n)
		}
		if err != nil || n <= 0 || n > len(frame) {
			delta.WriteErrors = 1
		}
		server.transportTraffic.record(time.Now(), trafficSpectatorTCP, delta)
		if err != nil || n <= 0 || n > len(frame) {
			detail := "write returned no bytes"
			if err != nil {
				detail = err.Error()
			}
			server.recordScreenTransportFailure(remote, data, "frame_write_failed", detail)
			return false
		}
		frame = frame[n:]
	}
	if payload[0] == 'F' {
		server.recordScreenFrameDelivery(remote, data, binary.BigEndian.Uint32(payload[1:5]))
	}
	return payload[0] != 'E'
}

func (server *Server) recordScreenTransportFailure(remote string, request []byte, reason, detail string) {
	if len(request) < 73 {
		return
	}
	server.screenMu.Lock()
	defer server.screenMu.Unlock()
	grant := server.screenGrants[string(request[9:73])]
	if grant == nil || grant.transportFailureLogged || remoteHost(remote) != remoteHost(grant.owner.remoteAddress) {
		return
	}
	grant.transportFailureLogged = true
	event := screenLogEvent(grant, "spectator_transport_failed", "transport_failed")
	if grant.replay != nil {
		event.Event = "contest_replay_transport_failed"
	}
	event.Level, event.RejectReason, event.ErrorContext = "warn", reason, detail
	server.log(event)
}

// Sending a whole frame proves transport delivery, not that the native client
// painted it. Emit this once per view only after every framed byte was written.
func (server *Server) recordScreenFrameDelivery(remote string, request []byte, sequence uint32) {
	server.screenMu.Lock()
	defer server.screenMu.Unlock()
	grant := server.screenGrants[string(request[9:73])]
	if grant == nil || grant.publish || grant.replay != nil || grant.source == nil || grant.firstFrameDelivered || remoteHost(remote) != remoteHost(grant.owner.remoteAddress) {
		return
	}
	grant.firstFrameDelivered = true
	event := screenLogEvent(grant, "spectator_first_frame_delivered", "frame_sent")
	event.OuterSequence = sequence
	server.log(event)
	if err := server.playerStore.RecordPatrolAction(context.Background(), persistence.ModerationAction{
		ActorUIN: grant.uin, ActorAuthority: grant.authority, Action: "spectator_frame_delivered", RoomID: grant.roomID,
		TargetUIN: grant.source.uin, Reason: "首帧已发送至巡查连接；客户端显示状态未确认"}); err != nil {
		event.Event, event.Level, event.Result, event.ErrorContext = "spectator_delivery_audit_failed", "warn", "audit_failed", err.Error()
		server.log(event)
	}
}
