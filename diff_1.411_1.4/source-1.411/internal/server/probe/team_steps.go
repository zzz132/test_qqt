package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const teamStepThresholdQ uint64 = 5 * 40 * 1024
const teamStepReportWait = 8 * time.Second

type teamStepRegistry struct {
	mu      sync.Mutex
	stages  map[uint32]*teamStepStage
	byNonce map[string]*teamStepStage
}
type teamStepMember struct {
	UIN      uint32 `json:"uin"`
	PlayerID uint16 `json:"player_id"`
	session  *connectionSession
	capable  bool
}
type teamStepReport struct {
	Complete  bool   `json:"complete"`
	DistanceQ uint64 `json:"distance_q1024"`
	Samples   uint32 `json:"samples"`
	FirstTick uint32 `json:"first_tick"`
	LastTick  uint32 `json:"last_tick"`
}
type teamStepStage struct {
	Nonce          string                    `json:"incident"`
	GameID         uint32                    `json:"game_id"`
	StageID        uint32                    `json:"stage_id"`
	MapID          uint32                    `json:"map_id"`
	RoomID         uint16                    `json:"room_id"`
	Members        []teamStepMember          `json:"roster"`
	BossID         uint16                    `json:"boss_id"`
	DeathTime      uint32                    `json:"death_time"`
	Reports        map[uint32]teamStepReport `json:"reports"`
	TotalQ         uint64                    `json:"total_q1024"`
	Policy         string                    `json:"policy"`
	bosses         []uint16
	created        time.Time
	deadline       time.Time
	rosterComplete bool
	cut            bool
	judgeQueued    bool
	finalizing     bool
	decided        bool
	attempts       int
}

func teamStepBossTypes(rule mapdata.AdventureStageRule) []uint16 {
	var ids []uint16
	for _, group := range rule.NPCDropGroups {
		if len(group.CombatProfiles) == 0 {
			continue
		}
		allBoss := true
		for _, profile := range group.CombatProfiles {
			if !profile.IsBoss {
				allBoss = false
			}
		}
		if allBoss {
			ids = append(ids, group.BossID)
		}
	}
	return ids
}

// Called only by the serialized successful start/transition path. Freeze the
// account AND owning connection for every native roster slot before play.
func (server *Server) prepareTeamStepStage(actor *connectionSession, data game.GameBeginData, bosses []uint16) *teamStepStage {
	if (!server.config.EnableTeamStepBossRule || server.config.EnableGameplayCompatibilityMode) || len(bosses) == 0 || len(bosses) > 16 || len(data.Players) == 0 || len(data.Players) > 8 {
		return nil
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		server.log(logEvent{Level: "error", Event: "team_step_rule_unknown", ErrorContext: "nonce unavailable"})
		return nil
	}
	stage := &teamStepStage{Nonce: hex.EncodeToString(entropy[:]), GameID: actor.CurrentGameID, StageID: data.GameID, MapID: data.MapID, RoomID: actor.RoomID,
		bosses: append([]uint16(nil), bosses...), Reports: make(map[uint32]teamStepReport), created: time.Now(), rosterComplete: true, Policy: "team-grid-path-under-5-v1"}
	sort.Slice(stage.bosses, func(i, j int) bool { return stage.bosses[i] < stage.bosses[j] })
	sessions := server.liveRoomRoutingSessions(actor.RoomID)
	for _, player := range data.Players {
		var owner *connectionSession
		if player.PlayerID == actor.Profile.PlayerID {
			owner = actor
		}
		for _, peer := range sessions {
			if uint16(peer.livePlayerID.Load()) == player.PlayerID {
				if owner != nil && owner != peer {
					stage.rosterComplete = false
				}
				owner = peer
			}
		}
		member := teamStepMember{PlayerID: player.PlayerID, session: owner}
		if owner == nil {
			stage.rosterComplete = false
		} else {
			member.UIN = owner.liveUIN.Load()
			if owner == actor {
				member.UIN = actor.UIN
			}
			member.capable = owner.teamStepsReady.Load()
			if member.UIN == 0 || !member.capable {
				stage.rosterComplete = false
			}
		}
		for _, previous := range stage.Members {
			if previous.UIN == member.UIN || previous.PlayerID == member.PlayerID {
				stage.rosterComplete = false
			}
		}
		stage.Members = append(stage.Members, member)
	}
	server.teamSteps.mu.Lock()
	defer server.teamSteps.mu.Unlock()
	if server.teamSteps.stages == nil {
		server.teamSteps.stages = make(map[uint32]*teamStepStage)
		server.teamSteps.byNonce = make(map[string]*teamStepStage)
	}
	for key, old := range server.teamSteps.stages {
		if time.Since(old.created) > 35*time.Minute || old.decided && time.Since(old.deadline) > time.Minute {
			delete(server.teamSteps.stages, key)
			delete(server.teamSteps.byNonce, old.Nonce)
		}
	}
	if len(server.teamSteps.stages) >= 4096 {
		return nil
	} // fail Unknown, never evict a live cut
	if server.teamSteps.stages[data.GameID] != nil {
		return nil
	}
	server.teamSteps.stages[data.GameID] = stage
	server.teamSteps.byNonce[stage.Nonce] = stage
	return stage
}

func (stage *teamStepStage) armRecord() string {
	ids := make([]string, len(stage.bosses))
	for i, id := range stage.bosses {
		ids[i] = strconv.Itoa(int(id))
	}
	return fmt.Sprintf("QQT_TEAM_STEPS|ARM|%s|%d|%d|%d|%s", stage.Nonce, stage.GameID, stage.StageID, stage.MapID, strings.Join(ids, ","))
}
func (stage *teamStepStage) capableSession(session *connectionSession) bool {
	if stage == nil {
		return false
	}
	for _, member := range stage.Members {
		if member.session == session && member.capable {
			return true
		}
	}
	return false
}
func teamStepPrefix(stage *teamStepStage, session *connectionSession, template []byte) []byte {
	if !stage.capableSession(session) {
		return nil
	}
	packet, err := game.BuildLocalRawSectionChatNotification(template, stage.armRecord())
	if err != nil {
		return nil
	}
	return packet
}

// One ordered write per recipient: the native receive callback arms the counter
// before that recipient can process GAME_BEGIN or NEXTMAP. No new socket or
// per-tick network messages, and no machine records sent to old clients.
func (server *Server) broadcastTeamStepMatchNotification(stage *teamStepStage, roomID uint16, actorUIN uint32, result string, notification []byte, players map[uint16]struct{}, difficulties ...*adventureDifficultyStage) {
	var difficulty *adventureDifficultyStage
	if len(difficulties) > 0 {
		difficulty = difficulties[0]
	}
	if stage == nil && difficulty == nil {
		server.broadcastMatchNotificationToPlayers(roomID, actorUIN, result, notification, players)
		return
	}
	server.broadcastRoomNotificationWhere(roomID, actorUIN, result, func(session *connectionSession) bool {
		if session.spectatingRoomID.Load() == uint32(roomID) {
			return true
		}
		if players == nil {
			return true
		}
		_, ok := players[uint16(session.livePlayerID.Load())]
		return ok
	}, func(template []byte) ([]byte, error) {
		rebound, err := game.RebindLocalServerNotification(template, notification)
		if err != nil {
			return nil, err
		}
		// The transport template identifies the recipient, not the actor.
		inspection, inspectErr := game.InspectLocalPacket(template)
		if inspectErr != nil {
			return nil, inspectErr
		}
		var target *connectionSession
		if stage != nil {
			for _, member := range stage.Members {
				if member.UIN == inspection.EnvelopeUIN {
					target = member.session
					break
				}
			}
		}
		if target == nil {
			for _, peer := range server.liveRoomRoutingSessions(roomID) {
				if peer.liveUIN.Load() == inspection.EnvelopeUIN {
					target = peer
					break
				}
			}
		}
		var prefix []byte
		if state, ok := server.worldState().Room(roomID); ok {
			gameID := state.Snapshot().ActiveGameID
			prefix = server.matchPetsPrefix(gameID, template)
			prefix = append(prefix, server.blastWavePrefix(gameID, target, template)...)
			prefix = append(prefix, server.adventurePetEggPrefix(gameID, template)...)
			prefix = append(prefix, server.adventureDamagePrefixForGame(target, template, gameID)...)
		}
		prefix = append(prefix, teamStepPrefix(stage, target, template)...)
		prefix = append(prefix, difficulty.prefix(target, template)...)
		return append(prefix, rebound...), nil
	})
}

// Claim a cut while still on the room actor. I/O and sanctions run only after
// unlock. The first known BOSS death suffices: path totals can only increase.
func (server *Server) prepareTeamStepBossDeath(session *connectionSession, death game.PlayerDeathEvent) func() {
	if !server.config.EnableTeamStepBossRule || server.config.EnableGameplayCompatibilityMode {
		return nil
	}
	server.teamSteps.mu.Lock()
	stage := server.teamSteps.stages[session.CurrentStageGameID]
	if stage == nil || stage.GameID != session.CurrentGameID || stage.RoomID != session.RoomID || stage.MapID != session.CurrentMapID || stage.cut {
		server.teamSteps.mu.Unlock()
		return nil
	}
	known := false
	for _, id := range stage.bosses {
		if id == death.PlayerID {
			known = true
		}
	}
	if !known {
		server.teamSteps.mu.Unlock()
		return nil
	}
	stage.cut = true
	stage.BossID = death.PlayerID
	stage.DeathTime = death.ClientTime
	stage.deadline = time.Now().Add(teamStepReportWait)
	server.teamSteps.mu.Unlock()
	return func() {
		server.runAfter(0, func() {
			server.requestTeamStepReports(stage)
			server.runAfter(teamStepReportWait, func() { server.decideTeamStepStage(stage, true) })
		})
	}
}

func (server *Server) requestTeamStepReports(stage *teamStepStage) {
	line := fmt.Sprintf("QQT_TEAM_STEPS|FREEZE|%s|%d|%d", stage.Nonce, stage.BossID, stage.DeathTime)
	for _, member := range stage.Members {
		if member.capable && member.session != nil {
			server.sendChatNotifications([]*connectionSession{member.session}, "qqt_team_step_freeze", func(template []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(template, line)
			})
		}
	}
}

func (server *Server) handleTeamStepCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_team_steps_rejected"}
	if session == nil || server.validateMatchInputConnection(session) != nil || session.UIN == 0 {
		return result
	}
	if len(args) == 2 && args[1] == "ready" {
		session.teamStepsReady.Store(true)
		uin := session.UIN
		result.result = "qqt_team_steps_ready"
		result.postResponse = func() {
			server.sendChatNotifications([]*connectionSession{session}, "qqt_team_steps_ready", func(template []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_TEAM_STEPS|READY|%d", uin))
			})
		}
		return result
	}
	if (!server.config.EnableTeamStepBossRule || server.config.EnableGameplayCompatibilityMode) || len(args) != 11 || args[1] != "report" || len(args[2]) != 32 {
		return result
	}
	values := make([]uint64, 8)
	for i, text := range args[3:] {
		v, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			return result
		}
		values[i] = v
	}
	boss, at, pid := uint16(values[0]), uint32(values[1]), uint16(values[2])
	if values[0] > 65535 || values[2] > 65535 || values[3] > 1 || values[4] > teamStepThresholdQ || values[7] < values[6] || values[7] > 24*60*60*1000 {
		return result
	}
	report := teamStepReport{Complete: values[3] == 1, DistanceQ: values[4], Samples: uint32(values[5]), FirstTick: uint32(values[6]), LastTick: uint32(values[7])}
	if report.Complete && (report.Samples == 0 || report.FirstTick != 0) {
		return result
	}
	server.teamSteps.mu.Lock()
	stage := server.teamSteps.byNonce[args[2]]
	if stage == nil || !stage.cut || stage.decided || stage.finalizing || time.Now().After(stage.deadline) || stage.BossID != boss || stage.DeathTime != at {
		server.teamSteps.mu.Unlock()
		return result
	}
	memberOK := false
	for _, member := range stage.Members {
		if member.UIN == session.UIN && member.PlayerID == pid && member.session == session && member.capable {
			memberOK = true
		}
	}
	if !memberOK {
		server.teamSteps.mu.Unlock()
		return result
	}
	if previous, exists := stage.Reports[session.UIN]; exists {
		if previous != report {
			stage.rosterComplete = false
		}
	} else {
		stage.Reports[session.UIN] = report
	}
	queueDecision := len(stage.Reports) == len(stage.Members) && !stage.judgeQueued
	if queueDecision {
		stage.judgeQueued = true
	}
	server.teamSteps.mu.Unlock()
	result.result = "qqt_team_steps_recorded"
	if queueDecision {
		result.postResponse = func() { server.runAfter(0, func() { server.decideTeamStepStage(stage, false) }) }
	}
	return result
}

func (server *Server) decideTeamStepStage(stage *teamStepStage, expired bool) {
	if server.config.EnableGameplayCompatibilityMode {
		server.teamSteps.mu.Lock()
		stage.decided, stage.judgeQueued = true, false
		server.teamSteps.mu.Unlock()
		return
	}
	server.teamSteps.mu.Lock()
	stage.judgeQueued = false
	if stage.decided || stage.finalizing || !stage.cut {
		server.teamSteps.mu.Unlock()
		return
	}
	if !expired && len(stage.Reports) < len(stage.Members) {
		server.teamSteps.mu.Unlock()
		return
	}
	complete := stage.rosterComplete && len(stage.Reports) == len(stage.Members)
	var total uint64
	for _, member := range stage.Members {
		r, ok := stage.Reports[member.UIN]
		if !ok || !r.Complete {
			complete = false
		}
		total += r.DistanceQ
	}
	stage.TotalQ = total
	if !complete || total >= teamStepThresholdQ {
		stage.decided = true
		server.teamSteps.mu.Unlock()
		event, description := "team_step_rule_pass", "at_least_5_cells"
		if !complete {
			event, description = "team_step_rule_unknown", "incomplete_coverage_no_ban"
		}
		server.log(logEvent{Level: "info", Event: event, GameID: stage.GameID, MapID: stage.MapID, RoomID: fmt.Sprint(stage.RoomID), Result: fmt.Sprintf("stage_%d_total_q1024_%d_%s", stage.StageID, total, description)})
		return
	}
	stage.finalizing = true
	stage.attempts++
	evidence, _ := json.Marshal(stage)
	uins := make([]uint32, len(stage.Members))
	for i, member := range stage.Members {
		uins[i] = member.UIN
	}
	server.teamSteps.mu.Unlock()
	players, err := server.players()
	var receipt persistence.TeamStepBanReceipt
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		receipt, err = players.ApplyTeamStepBan(ctx, persistence.TeamStepBan{Incident: stage.Nonce, UINs: uins, Evidence: evidence}, time.Now())
		cancel()
	}
	server.teamSteps.mu.Lock()
	stage.finalizing = false
	if err == nil || stage.attempts >= 3 {
		stage.decided = true
	}
	attempts := stage.attempts
	server.teamSteps.mu.Unlock()
	if err != nil {
		server.log(logEvent{Level: "error", Event: "team_step_rule_commit_failed", GameID: stage.GameID, ErrorContext: err.Error()})
		if attempts < 3 {
			server.runAfter(250*time.Millisecond, func() { server.decideTeamStepStage(stage, true) })
		}
		return
	}
	// Commit first. Expiry is durable and not extended by retransmission/restart.
	// Kick/revoke includes shop/navigation connections as well as the match socket.
	for _, uin := range uins {
		server.log(logEvent{Level: "warn", Event: "team_step_rule_banned", AccountID: fmt.Sprint(uin), GameID: stage.GameID, MapID: stage.MapID, RoomID: fmt.Sprint(stage.RoomID), Result: fmt.Sprintf("stage_%d_total_q1024_%d_until_%d_incident_%s", stage.StageID, total, receipt.BannedUntil, stage.Nonce)})
		server.gmAccountBanned(uin)
	}
}
