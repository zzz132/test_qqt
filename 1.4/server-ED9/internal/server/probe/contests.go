package probe

// Event commands use the authenticated primary connection. The server owns
// admission, clocks, attempts, published results and yesterday's rewards.
import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Give the existing telemetry channel time to drain after GAME_OVER. This
// changes delivery grace only: native ticks past 300000 are never scored.
const contestDamageFlushMinimum = 2 * time.Second
const contestDamageFlushGrace = 8 * time.Second

// Match the data archive's finite event budget; never retain an unbounded
// duplicate/prefix ledger for a single authenticated publisher.
const contestMaximumDamageHits = 500000

type contestPlan struct {
	UIN          uint32
	Kind         contests.Kind
	MapID        uint32
	PreparedAt   time.Time
	combatTier   *byte
	combatPoints uint32
	combatHP     uint32
	combatRole   byte
}

func (p *contestPlan) clientMap() uint32 {
	if p.Kind == contests.Damage {
		return contests.DamageClientMapID
	}
	return p.MapID
}

type contestRuntime struct {
	mu                sync.Mutex
	id                string
	kind              contests.Kind
	uin               uint32
	mapID             uint32
	result            contests.Result
	gameID            uint32
	roomID            uint16
	battle            *match.AdventureBattle
	archive           *contests.Archive
	serverData        *contests.ServerDataArchive
	dataGeometry      map[uint32]contests.ServerDataGeometry
	dataFailed        bool
	dataError         string
	videoFailed       bool
	acceptedNPCDeaths map[string]bool
	owner             *connectionSession
	complete          bool
	finished          bool
	damageSequence    uint32
	damageTick        uint32
	damageHits        []contestDamageHit
	nativeClock       bool
	finishingAt       time.Time
	finishStatus      string
	attested          bool
	finishSnapshot    *persistence.ContestFinish
	finishRetries     uint32
	recordingProbeAt  time.Time // First video negotiation attempt, retained across publisher tickets.
	recordingProbe    atomic.Pointer[time.Time]
	screenState       atomic.Pointer[contestScreenState]
}

type contestDamageHit struct {
	tick, amount uint32
	total        uint64
}

// Screen requests hold a global transport lock. They must never wait for the
// private run mutex, which also protects slow archive sealing and validation.
// Publish an immutable projection before those operations, without weakening
// the independent session/membership/ticket checks in screenGrantFailure.
type contestScreenState struct {
	kind        contests.Kind
	finishingAt time.Time
	finished    bool
}

func (r *contestRuntime) publishScreenStateLocked() {
	r.screenState.Store(&contestScreenState{kind: r.kind, finishingAt: r.finishingAt, finished: r.finished})
}

func (r *contestRuntime) screenFinishing(now time.Time) bool {
	if r.mu.TryLock() {
		r.publishScreenStateLocked()
		r.mu.Unlock()
	}
	state := r.screenState.Load()
	if state == nil || state.finished || state.finishingAt.IsZero() {
		return false
	}
	grace := 3 * time.Second
	if state.kind == contests.Damage {
		grace = contestDamageFlushGrace
	}
	return now.Sub(state.finishingAt) < grace
}

func (r *contestRuntime) viewportFallbackReady(now time.Time) bool {
	first := now
	// Keep the existing protected timestamp for diagnostics and legacy callers,
	// but only take this lock when immediately available. An earlier probe can
	// shorten the deadline; no reconnect, material packet or queued finish can
	// move it forwards.
	if r.mu.TryLock() {
		if !r.recordingProbeAt.IsZero() && r.recordingProbeAt.Before(first) {
			first = r.recordingProbeAt
		}
		if published := r.recordingProbe.Load(); published != nil && published.Before(first) {
			first = *published
		}
		r.recordingProbeAt = first
		r.mu.Unlock()
	}
	for {
		published := r.recordingProbe.Load()
		if published != nil && !first.Before(*published) {
			first = *published
			break
		}
		if r.recordingProbe.CompareAndSwap(published, &first) {
			break
		}
	}
	return now.Sub(first) >= 2*time.Second
}

func (r *contestRuntime) failImageRecording() {
	r.videoFailed = true
	// Existing clients without a functioning independent data recorder retain
	// the original strict image/audit failure behavior.
	if r.serverData == nil || r.dataFailed {
		r.complete = false
	}
}

func (server *Server) contest(gameID uint32) *contestRuntime {
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	return server.contestRuns[gameID]
}
func (server *Server) contestPlanForRoom(roomID uint16) *contestPlan {
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	return server.contestRooms[roomID]
}

func (server *Server) releaseContestRoom(roomID uint16, departed *contestPlan) {
	if departed == nil {
		return
	}
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	// The world may already have reused this number; remove only the binding
	// captured before departure, never the next challenge's reservation.
	if server.contestRooms[roomID] == departed {
		delete(server.contestRooms, roomID)
	}
}
func (server *Server) bindContestRoom(session *connectionSession, roomID uint16) {
	server.contestMu.Lock()
	defer server.contestMu.Unlock()
	if server.contestRooms == nil {
		server.contestRooms = make(map[uint16]*contestPlan)
	}
	delete(server.contestRooms, roomID)
	if session.contestPlan == nil {
		return
	}
	p := *session.contestPlan
	server.contestRooms[roomID] = &p
	session.contestPlan = nil
}

func (server *Server) contestRoomSettings(session *connectionSession, settings roomstate.MatchSettings) roomstate.MatchSettings {
	if p := session.contestPlan; p != nil && p.UIN == session.UIN && time.Since(p.PreparedAt) < time.Minute*2 {
		settings.GameType = roomstate.GameTypeAdventure
		settings.Map = roomstate.FixedMapSelection(p.clientMap())
		settings.RandomTeams = false
		// Publish the challenge as a full 1/1 room and enforce solo capacity
		// in World before the adapter has installed its contest-owner binding.
		settings.PlayerLimit = 1
	} else {
		session.contestPlan = nil
	}
	return settings
}

func contestRoomProperties(plan *contestPlan, properties roomstate.Properties) roomstate.Properties {
	if plan != nil {
		properties.Name = "赛事-速通挑战"
		if plan.Kind == contests.Damage {
			properties.Name = "赛事-伤害挑战"
		}
		if plan.Kind == contests.LowTier {
			properties.Name = "赛事-低档通关"
		}
	}
	return properties
}

func (server *Server) validateContestStart(session *connectionSession, snapshot roomstate.Snapshot) error {
	p := server.contestPlanForRoom(snapshot.RoomID)
	if p == nil {
		if snapshot.Settings.Map.Kind == roomstate.MapSelectionFixed && snapshot.Settings.Map.MapID == contests.DamageClientMapID {
			return fmt.Errorf("伤害挑战地图请从赛事入口开始")
		}
		return nil
	}
	if p.UIN != session.UIN || len(snapshot.Members) != 1 || snapshot.Settings.GameType != roomstate.GameTypeAdventure ||
		snapshot.Settings.Map.Kind != roomstate.MapSelectionFixed || snapshot.Settings.Map.MapID != p.clientMap() || !session.contestReady.Load() {
		return fmt.Errorf("赛事挑战仅允许已更新客户端的房主单人开始，不可更换挑战地图")
	}
	if server.playerStore == nil {
		return fmt.Errorf("赛事存储不可用")
	}
	if p.Kind.DailyAttempts() > 0 {
		used, err := server.playerStore.ContestAttemptsForKind(context.Background(), session.UIN, p.Kind, time.Now())
		if err != nil {
			return err
		}
		if used >= p.Kind.DailyAttempts() {
			return persistence.ErrContestAttemptsExhausted
		}
	}
	return nil
}

func eventText(value string) string {
	b, _ := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(value))
	return hex.EncodeToString(b)
}
func eventRecord(uin uint32, fields ...any) string {
	parts := []string{"QQT_EVENT", strconv.FormatUint(uint64(uin), 10)}
	for _, field := range fields {
		parts = append(parts, fmt.Sprint(field))
	}
	return strings.Join(parts, "|")
}

func (server *Server) sendContestMessages(session *connectionSession, messages []string) {
	if session == nil || !session.contestReady.Load() {
		return
	}
	for _, message := range messages {
		value := message
		server.sendChatNotifications([]*connectionSession{session}, "qqt_event_private_state", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, value)
		})
	}
}

func (server *Server) contestStatus(session *connectionSession) []string {
	return server.contestAccountStatus(session.UIN)
}

func (server *Server) contestAccountStatus(uin uint32) []string {
	ctx := context.Background()
	now := time.Now()
	used, err := server.playerStore.ContestAttempts(ctx, uin, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取挑战次数失败"))}
	}
	bonus, err := server.playerStore.ContestCourageBonus(ctx, uin, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取赛事加成失败"))}
	}
	speed, err := server.playerStore.ContestSelection(ctx, uin, contests.Speedrun, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取赛事状态失败"))}
	}
	damage, err := server.playerStore.ContestSelection(ctx, uin, contests.Damage, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取赛事状态失败"))}
	}
	lowUsed, err := server.playerStore.ContestAttemptsForKind(ctx, uin, contests.LowTier, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取低档挑战次数失败"))}
	}
	low, err := server.playerStore.ContestSelection(ctx, uin, contests.LowTier, now)
	if err != nil {
		return []string{eventRecord(uin, "ERR", eventText("读取低档挑战状态失败"))}
	}
	// Keep STATUS byte compatible; new clients consume the additional kind-specific record.
	messages := []string{eventRecord(uin, "STATUS", used, bonus, speed, damage), eventRecord(uin, "ALLOWANCE", contests.LowTier, lowUsed, low)}
	for _, kind := range []contests.Kind{contests.Speedrun, contests.Damage, contests.LowTier} {
		messages = append(messages, server.contestPersonalMessages(uin, kind, now)...)
	}
	return messages
}

// Lists are paged and private. Replay access is intentionally open to other
// logged-in players, without granting the patrol-only live spectator role.
func (server *Server) executeContestCommand(session *connectionSession, args []string) []string {
	reply := func(fields ...any) []string { return []string{eventRecord(session.UIN, fields...)} }
	bad := func(message string) []string { return reply("ERR", eventText(message)) }
	if len(args) < 2 || session.UIN == 0 || server.playerStore == nil {
		return bad("赛事暂不可用")
	}
	if args[1] == "sync" {
		if !session.contestReads.allow(time.Now()) {
			return bad("读取过于频繁，请稍后刷新")
		}
		session.contestReady.Store(true)
		return server.contestStatus(session)
	}
	if !session.contestReady.Load() {
		return nil
	}
	if contestLegacyRead(args[1]) && !session.contestReads.allow(time.Now()) {
		return bad("读取过于频繁，请稍后刷新")
	}
	switch args[1] {
	case "list2":
		return server.contestListMessages(session, args)
	case "replay2":
		return server.contestReplayMessagesV2(session, args)
	case "status":
		return server.contestStatus(session)
	case "maps":
		if server.mapCatalog == nil {
			return bad("探险地图尚未就绪")
		}
		messages := reply("MAPS")
		for _, id := range server.mapCatalog.SelectableIDs() {
			m, _ := server.mapCatalog.Map(id)
			messages = append(messages, eventRecord(session.UIN, "MAP", id, eventText(m.Name)))
		}
		messages = append(messages, eventRecord(session.UIN, "MAPEND"))
		return messages
	case "prepare":
		if len(args) != 4 || session.CurrentGameID != 0 || session.RoomID != 0 {
			return bad("请先退出房间和对局，再开始单人挑战")
		}
		kind := contests.Kind(args[2])
		id, err := strconv.ParseUint(args[3], 10, 32)
		if err != nil || !kind.Valid() || server.mapCatalog == nil {
			return bad("挑战地图无效")
		}
		if kind == contests.Damage {
			if uint32(id) != contests.DamageMapID {
				return bad("伤害挑战固定为永冬之巅第二关")
			}
			if _, ok := server.mapCatalog.Map(contests.DamageClientMapID); !ok {
				return bad("伤害挑战地图未安装")
			}
		} else {
			if _, ok := server.mapCatalog.SelectableMap(uint32(id)); !ok {
				return bad("请选择探险路线的第一关")
			}
			used, err := server.playerStore.ContestAttemptsForKind(context.Background(), session.UIN, kind, time.Now())
			if err != nil || used >= kind.DailyAttempts() {
				return bad("今天该赛事的三次机会已用完或读取失败")
			}
			if id >= 1800 && id <= 1804 && !profileOwnsActiveItem(session.Profile, lostForestFeatherItemID) {
				return bad("迷失森林挑战需要1个精灵之羽，正式开局时扣除")
			}
		}
		session.contestPlan = &contestPlan{UIN: session.UIN, Kind: kind, MapID: uint32(id), PreparedAt: time.Now()}
		return reply("ARMED", kind, id)
	case "cancel":
		session.contestPlan = nil
		return reply("CANCEL")
	case "current":
		r := server.contest(session.CurrentGameID)
		if r == nil {
			return reply("NONE")
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return reply("BEGIN", r.result.ID, r.result.Kind, r.result.MapID)
	case "attest":
		if len(args) != 6 || !contests.ValidID(args[2]) {
			return bad("记录确认无效")
		}
		sequence, err := strconv.ParseUint(args[3], 10, 32)
		total, err2 := strconv.ParseUint(args[4], 10, 64)
		lost, err3 := strconv.ParseUint(args[5], 10, 32)
		if err != nil || err2 != nil || err3 != nil {
			return bad("记录确认无效")
		}
		server.contestMu.Lock()
		var run *contestRuntime
		for _, r := range server.contestRuns {
			if r.owner == session && r.id == args[2] {
				run = r
				break
			}
		}
		server.contestMu.Unlock()
		if run == nil {
			return nil
		}
		run.mu.Lock()
		if run.finished || run.finishSnapshot != nil {
			run.mu.Unlock()
			return nil
		}
		// Ticketed damage and the control-channel summary can arrive in different
		// orders. An old, exact prefix neither certifies newer hits nor destroys
		// a newer certification. Conflicting/lost/future claims remain invalid.
		prefix, known := uint64(0), sequence == 0
		if sequence > 0 && sequence <= uint64(len(run.damageHits)) {
			prefix, known = run.damageHits[sequence-1].total, true
		}
		state := "stale"
		if !known || lost != 0 || total != prefix {
			run.attested = false
			run.complete = false
			state = "rejected"
		} else if uint32(sequence) == run.damageSequence {
			run.attested = true
			state = "matched"
		}
		server.contestServerDataRecord(run, "attestation", contests.ServerDataAttestation{UIN: session.UIN, Sequence: uint32(sequence), Total: total, Lost: uint32(lost)})
		run.mu.Unlock()
		// Keep the old hint receipt. New clients stop retries only on an exact,
		// correlated ACK2; successful local sending alone proves no receipt.
		return append(reply("ACK", args[2]), reply("ACK2", args[2], sequence, total, lost, state)...)
	case "select":
		if len(args) != 3 {
			return bad("请选择一份已结束的挑战")
		}
		if err := server.playerStore.SelectContest(context.Background(), session.UIN, args[2], time.Now()); err != nil {
			return bad("只能发布自己今天的结算，历史记录仍会保留")
		}
		return append(reply("SELECTED", args[2]), server.contestStatus(session)...)
	case "history", "board":
		if len(args) != 5 && !(args[1] == "history" && len(args) == 6) {
			return bad("列表请求无效")
		}
		kind := contests.Kind(args[2])
		mapID, err := strconv.ParseUint(args[3], 10, 32)
		page, err2 := strconv.Atoi(args[4])
		if err != nil || err2 != nil || !kind.Valid() || page < 0 || page > 100000 {
			return bad("列表请求无效")
		}
		var results []contests.Entry
		if args[1] == "history" {
			target := session.UIN
			if len(args) == 6 {
				value, err := strconv.ParseUint(args[5], 10, 32)
				if err != nil || value == 0 {
					return bad("玩家账号无效")
				}
				target = uint32(value)
			}
			rows, err := server.playerStore.ContestHistory(context.Background(), target, kind, page)
			if err != nil {
				return bad("挑战历史读取失败")
			}
			for _, row := range rows {
				results = append(results, contests.Entry{Result: row})
			}
		} else {
			rows, err := server.playerStore.ContestLeaderboard(context.Background(), persistence.ContestDay(time.Now()), kind, uint32(mapID))
			if err != nil {
				return bad("排行榜读取失败")
			}
			begin := page * 10
			if begin < len(rows) {
				end := begin + 10
				if end > len(rows) {
					end = len(rows)
				}
				results = rows[begin:end]
			}
		}
		messages := reply("LIST", args[1], page, len(results))
		for _, entry := range results {
			r := entry.Result
			pending := 0
			if entry.PendingFirstPlace {
				pending = 1
			}
			messages = append(messages, eventRecord(session.UIN, "ROW", entry.Rank, r.ID, r.UIN, eventText(r.Nickname), r.MapID, r.ElapsedMS, r.ClearedStages, r.Damage, r.Status, r.InformationComplete, r.VideoComplete, pending, r.StartedAt.In(time.FixedZone("CST", 8*3600)).Format("01-02 15:04")))
			if r.Kind == contests.LowTier {
				messages[len(messages)-1] += fmt.Sprintf("|%d", r.CombatHP)
			}
		}
		return messages
	case "replay":
		if len(args) != 3 || session.CurrentGameID != 0 || session.RoomID != 0 {
			return bad("请先回到大厅再观看录像")
		}
		result, err := server.playerStore.ContestResult(context.Background(), args[2])
		if err != nil || !result.Finished() || result.ArchiveSHA256 == "" {
			return bad("这次挑战暂无可回看的录像")
		}
		return []string{server.createContestReplay(session, result)}
	}
	return bad("赛事请求无效")
}

func (server *Server) startContest(session *connectionSession, battle *match.AdventureBattle, data game.GameBeginData) error {
	p := server.contestPlanForRoom(session.RoomID)
	if p == nil {
		return nil
	}
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	metadata, err := json.Marshal(struct {
		Schema       int                `json:"schema"`
		ReplayFormat string             `json:"replay_format"`
		RuleVersion  string             `json:"rule_version"`
		Kind         contests.Kind      `json:"kind"`
		MapID        uint32             `json:"map_id"`
		ClientMapID  uint32             `json:"client_map_id"`
		Game         game.GameBeginData `json:"game"`
	}{1, contests.NegotiatedReplayFormat, contests.CurrentRuleVersion, p.Kind, p.MapID, p.clientMap(), data})
	if err != nil {
		return err
	}
	now := time.Now()
	result := contests.Result{ID: hex.EncodeToString(secret), UIN: session.UIN, Nickname: session.Profile.Nickname, Kind: p.Kind, MapID: p.MapID, CurrentMapID: data.MapID, StartedAt: now, Status: "running", RuleVersion: contests.CurrentRuleVersion, Metadata: metadata, ServerDataStatus: "recording"}
	if len(data.Players) == 1 {
		result.CombatRole = data.Players[0].RoleID
	}
	if p.Kind == contests.LowTier {
		server.contestMu.Lock()
		if p.combatTier != nil {
			tier := *p.combatTier
			result.CombatTier = &tier
		}
		result.CombatHP, result.CombatPoints = p.combatHP, p.combatPoints
		result.CombatRole = p.combatRole
		server.contestMu.Unlock()
		if err := result.Validate(); err != nil {
			return err
		}
		if len(data.Players) != 1 || data.Players[0].ExtPoint != result.CombatPoints || data.Players[0].RoleID != result.CombatRole {
			return fmt.Errorf("low-tier start attributes differ from locked record")
		}
	}
	archive, err := contests.NewArchive(server.playerStore.ContestArchiveRoot(), result.ID, metadata)
	if err != nil {
		return err
	}
	if _, err = server.playerStore.StartContest(context.Background(), result); err != nil {
		archive.Close(0)
		return err
	}
	r := &contestRuntime{id: result.ID, kind: result.Kind, uin: result.UIN, mapID: result.MapID, result: result, gameID: session.CurrentGameID, roomID: session.RoomID, battle: battle, archive: archive, owner: session, complete: true}
	r.publishScreenStateLocked()
	server.startContestServerData(r, data)
	server.contestMu.Lock()
	if server.contestRuns == nil {
		server.contestRuns = make(map[uint32]*contestRuntime)
	}
	server.contestRuns[session.CurrentGameID] = r
	server.contestMu.Unlock()
	server.log(logEvent{Level: "info", Event: "contest_started", AccountID: fmt.Sprint(r.uin), RoomID: fmt.Sprint(r.roomID), GameID: r.gameID, Result: fmt.Sprintf("%s_map_%d_client_%d", r.kind, r.mapID, data.MapID)})
	return nil
}

func (r *contestRuntime) elapsed() uint32 {
	value := r.battle.ElapsedMilliseconds()
	if r.result.Kind == contests.Damage && value > uint32(contests.DamageDuration/time.Millisecond) {
		value = uint32(contests.DamageDuration / time.Millisecond)
	}
	return value
}

// The score clock freezes on the final kill, but the recording keeps its
// real timeline through loot grace. A frozen score must not compress ten
// seconds of later frames into a single instant in the replay.
func (r *contestRuntime) recordingElapsed() uint32 {
	end := time.Now()
	if !r.finishingAt.IsZero() {
		end = r.finishingAt
	}
	elapsed := end.Sub(r.result.StartedAt).Milliseconds()
	if elapsed < 0 {
		return 0
	}
	if r.kind == contests.Damage && elapsed > 300000 {
		elapsed = 300000
	}
	if elapsed > int64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(elapsed)
}
func (server *Server) contestJournal(gameID uint32, kind string, value any) {
	r := server.contest(gameID)
	if r == nil {
		return
	}
	data, err := json.Marshal(struct {
		Kind  string `json:"kind"`
		Value any    `json:"value"`
	}{kind, value})
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.finishSnapshot != nil {
		return
	}
	if err != nil || r.archive.Event(r.recordingElapsed(), data) != nil {
		r.failImageRecording()
	}
	server.contestServerDataRecord(r, kind, value)
}
func (server *Server) advanceContest(gameID, mapID uint32, data game.GameBeginData) {
	r := server.contest(gameID)
	if r == nil {
		return
	}
	r.mu.Lock()
	if !r.finished && r.finishSnapshot == nil {
		r.result.ClearedStages++
		r.result.CurrentMapID = mapID
	}
	r.mu.Unlock()
	server.contestJournal(gameID, "stage", data)
}

func (server *Server) contestCapture(r *contestRuntime, now time.Time, jpeg []byte) {
	if r == nil || r.archive == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.finishSnapshot != nil || r.archive.SceneFormat() {
		return
	}
	if err := r.archive.Frame(r.recordingElapsed(), jpeg); err != nil {
		r.failImageRecording()
	}
}

// Telemetry describes individual observed BOSS damage, never an editable
// aggregate. Sequence, match identity and the five-minute server clock bound
// every report. Recorded native time must track wall time; gaps invalidate
// certification. The information stream and rendered video remain evidence.
func (server *Server) contestDamage(r *contestRuntime, sequence, tick, amount uint32, now time.Time) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.finishSnapshot != nil || r.result.Kind != contests.Damage || now.After(r.result.StartedAt.Add(contests.DamageDuration+contestDamageFlushGrace)) || tick > 300000 || sequence == 0 || amount == 0 || amount > 10_000_000 {
		return false
	}
	if sequence <= r.damageSequence {
		if sequence <= uint32(len(r.damageHits)) {
			hit := r.damageHits[sequence-1]
			if hit.tick == tick && hit.amount == amount {
				return true
			}
		}
		r.complete, r.attested = false, false
		return false
	}
	if sequence != r.damageSequence+1 || sequence > contestMaximumDamageHits || (r.nativeClock && tick < r.damageTick) {
		r.complete = false
		return false
	}
	if r.nativeClock && tick-r.damageTick > uint32(contests.DamageDuration/time.Millisecond)+3000 {
		r.complete = false
		return false
	}
	r.nativeClock = true
	r.damageSequence = sequence
	r.damageTick = tick
	r.result.Damage += uint64(amount)
	r.damageHits = append(r.damageHits, contestDamageHit{tick, amount, r.result.Damage})
	// A summary certifies exactly its sequence and total, not future hits.
	r.attested = false
	hit := struct {
		Sequence uint32 `json:"sequence"`
		Tick     uint32 `json:"tick_ms"`
		Damage   uint32 `json:"damage"`
	}{sequence, tick, amount}
	data, _ := json.Marshal(hit)
	if r.archive.Event(r.recordingElapsed(), data) != nil {
		r.failImageRecording()
		if r.serverData == nil || r.dataFailed {
			return false
		}
	}
	server.contestServerDataRecord(r, "damage", hit)
	return true
}

func (server *Server) finishContest(gameID uint32, status string) {
	r := server.contest(gameID)
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.finished || !r.finishingAt.IsZero() {
		r.mu.Unlock()
		return
	}
	finishingAt := time.Now()
	// Readers may already be validating the room's return to waiting. Publish
	// grace before assigning the protected field so they cannot see a gap.
	r.screenState.Store(&contestScreenState{kind: r.kind, finishingAt: finishingAt})
	r.finishingAt = finishingAt
	r.finishStatus = status
	delay := r.result.Kind == contests.Damage
	r.mu.Unlock()
	if delay {
		server.sendContestMessages(r.owner, []string{eventRecord(r.uin, "FLUSH", r.id)})
		server.runAfter(contestDamageFlushMinimum, func() { server.finishContestAfterFlush(gameID) })
	} else {
		server.finalizeContest(gameID)
	}
}

func (server *Server) finishContestAfterFlush(gameID uint32) {
	if !server.finalizeContestAt(gameID, time.Now(), true) {
		server.runAfter(250*time.Millisecond, func() { server.finishContestAfterFlush(gameID) })
	}
}

func (server *Server) finalizeContest(gameID uint32) {
	server.finalizeContestAt(gameID, time.Now(), false)
}

// The readiness check and immutable snapshot share the same lock, so a hit
// cannot invalidate attestation between checking readiness and freezing it.
func (server *Server) finalizeContestAt(gameID uint32, now time.Time, waitForFlush bool) bool {
	r := server.contest(gameID)
	if r == nil {
		return true
	}
	r.mu.Lock()
	if r.finished {
		r.mu.Unlock()
		return true
	}
	r.publishScreenStateLocked()
	if waitForFlush && r.finishSnapshot == nil && r.kind == contests.Damage {
		age := now.Sub(r.finishingAt)
		if age < contestDamageFlushGrace && (age < contestDamageFlushMinimum || !r.attested) {
			r.mu.Unlock()
			return false
		}
	}
	if r.finishSnapshot == nil {
		status := r.finishStatus
		elapsed := r.elapsed()
		if status == "cleared" {
			r.result.ClearedStages++
		}
		if r.kind == contests.Damage && elapsed >= uint32(contests.DamageDuration/time.Millisecond) {
			status = "timeout"
		}
		recordingMS := r.recordingElapsed()
		summary, err := r.archive.Close(recordingMS)
		dataSummary, dataComplete, dataErr := server.closeContestServerData(r, status, elapsed, recordingMS)
		dataStatus := "legacy"
		if r.serverData != nil || r.result.ServerDataStatus != "" {
			dataStatus = "incomplete"
			if dataComplete {
				dataStatus = "complete"
			} else if dataErr != nil {
				dataStatus = "failed"
			}
		}
		r.finishSnapshot = &persistence.ContestFinish{Status: status, ElapsedMS: elapsed, RecordingMS: recordingMS, ClearedStages: r.result.ClearedStages, CurrentMapID: r.result.CurrentMapID, Damage: r.result.Damage, InformationComplete: r.complete && (dataComplete || err == nil && !r.videoFailed) && (r.kind != contests.Damage || r.attested), VideoComplete: err == nil && !r.videoFailed && summary.VideoComplete, ArchiveSHA256: summary.SHA256, ServerDataComplete: dataComplete, ServerDataSHA256: dataSummary.SHA256, ServerDataStatus: dataStatus}
	}
	result, saveErr := server.playerStore.FinishContest(context.Background(), r.id, *r.finishSnapshot, r.finishingAt)
	if saveErr != nil {
		r.finishRetries++
		delay := time.Second << min(r.finishRetries-1, 5)
		r.mu.Unlock()
		server.log(logEvent{Level: "error", Event: "contest_finish_failed", ErrorContext: saveErr.Error(), AccountID: fmt.Sprint(r.uin)})
		server.runAfter(delay, func() { server.finalizeContest(gameID) })
		return true
	}
	r.result = result
	r.finished = true
	r.publishScreenStateLocked()
	owner := r.owner
	r.mu.Unlock()
	server.log(logEvent{Level: "info", Event: "contest_finished", AccountID: fmt.Sprint(result.UIN), RoomID: fmt.Sprint(r.roomID), GameID: r.gameID, Result: fmt.Sprintf("%s_%s_elapsed_%d_damage_%d_info_%t_video_%t", result.Kind, result.Status, result.ElapsedMS, result.Damage, result.InformationComplete, result.VideoComplete)})
	// Notify only after FinishContest commits; failed saves keep retrying above.
	// The client refreshes its list after this receipt, without district relogin.
	messages := []string{contestEndRecord(result)}
	messages = append(messages, server.contestAccountStatus(result.UIN)...)
	server.sendContestMessages(owner, messages)
	server.contestMu.Lock()
	delete(server.contestRuns, gameID)
	server.contestMu.Unlock()
	return true
}

func contestEndRecord(result contests.Result) string {
	dataComplete := 0
	if result.ServerDataComplete {
		dataComplete = 1
	}
	return eventRecord(result.UIN, "END", result.ID, result.Status, result.ElapsedMS, result.ClearedStages, result.Damage, result.VideoComplete, result.InformationComplete, dataComplete, result.ServerDataStatus)
}

func (server *Server) contestSettlement(gameID uint32, data game.GameOverData) {
	status := "failed"
	for _, result := range data.Results {
		if result.Result == game.GameResultWin {
			status = "cleared"
			break
		}
	}
	server.contestJournal(gameID, "settlement", data)
	server.finishContest(gameID, status)
}

func contestDamageStage(base mapdata.AdventureStageRule) mapdata.AdventureStageRule {
	base.MapID = contests.DamageClientMapID
	base.ExpectedNPCDeaths = 1
	var groups []mapdata.AdventureNPCDropGroup
	for _, group := range base.NPCDropGroups {
		if group.BossID == 30104 {
			group.BossCount = 1
			group.DropCount = 0
			group.DropChance = 0
			group.ExtraMaterialChance = 0
			group.NormalItems = nil
			group.ExtraMaterialItems = nil
			group.PetDrop = nil
			groups = append(groups, group)
		}
	}
	base.NPCDropGroups = groups
	return base
}
