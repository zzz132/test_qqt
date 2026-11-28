//go:build qqt_effect_test

package probe

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// This opt-in test binary handles untrusted client observations and manual
// simulations. Neither is an authoritative cheat verdict. It has
// no caller-selected target account and no access to moderation or inventories.
// One fixed process-wide slot prevents test announcements from becoming spam.
var qqt4EffectTestBudget struct {
	sync.Mutex
	next  time.Time
	ready time.Time
}

func qqt4EffectTestLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	return err == nil && net.ParseIP(host).IsLoopback()
}

func (server *Server) localEffectTestAllowed(session *connectionSession) bool {
	if server == nil || session == nil || server.config.EnableGameplayCompatibilityMode ||
		session.UIN == 0 || session.liveUIN.Load() != session.UIN ||
		session.moderationKicked.Load() || session.transportClosed.Load() {
		return false
	}
	if server.config.EnableSecurityEffectTest {
		return true
	}
	if os.Getenv("QQT_LOCAL_EFFECTS_TEST") != "1" || !qqt4EffectTestLoopback(session.remoteAddress) || len(server.config.Listeners) == 0 {
		return false
	}
	for _, listener := range server.config.Listeners {
		if !qqt4EffectTestLoopback(listener.Address) {
			return false
		}
	}
	return true
}

func qqt4EffectTestText(kind string, uin uint32) string {
	line := "我正在使用tab外挂穿墙，需要请加我QQ"
	if kind == "kill" {
		line = "我正在使用外挂将各位秒杀，有需要请加我QQ"
	}
	return fmt.Sprintf("【效果测试·系统代发】测试账号%d的模拟台词：%s（%d）。仅测试，不代表检测到作弊。", uin, line, uin)
}

func (server *Server) executeLocalEffectTest(session *connectionSession, args []string) (string, func()) {
	if !server.localEffectTestAllowed(session) {
		return "本服务未开启防挂效果测试。", nil
	}
	source := "manual_simulation"
	var reportedStage uint32
	ready := len(args) > 1 && args[1] == "ready"
	if ready || (len(args) > 1 && args[1] == "report") {
		if (ready && len(args) != 4) || (!ready && (len(args) != 8 || (args[2] != "tab-a" && args[2] != "tab-b" && args[2] != "tab-dinput"))) {
			return "测试上报格式无效。", nil
		}
		i := 3
		if ready {
			i = 2
		}
		stage, e1 := strconv.ParseUint(args[i], 10, 32)
		player, e2 := strconv.ParseUint(args[i+1], 10, 16)
		if e1 != nil || e2 != nil || stage == 0 || uint16(player) != session.routingPlayerID() {
			return "测试上报身份或关卡无效。", nil
		}
		reportedStage = uint32(stage)
		if ready {
			source = "client_ready"
			args = []string{"effect-test", "kill"}
		} else {
			source = "client_signature_" + args[2]
			args = []string{"effect-test", "tab", args[6], args[7], args[5]}
		}
	}
	if len(args) < 2 || (args[1] != "tab" && args[1] != "kill") {
		return "用法：/qqt effect-test kill；或 /qqt effect-test tab X Y 游戏毫秒。仅测试本人。", nil
	}
	kind := args[1]
	if (kind == "kill" && len(args) != 2) || (kind == "tab" && len(args) != 5) {
		return "测试参数无效。", nil
	}
	if kind == "tab" {
		x, e1 := strconv.ParseUint(args[2], 10, 16)
		y, e2 := strconv.ParseUint(args[3], 10, 16)
		_, e3 := strconv.ParseUint(args[4], 10, 32)
		if e1 != nil || e2 != nil || e3 != nil || x >= 40*256 || y >= 40*256 {
			return "测试位置或时间无效。", nil
		}
	}
	state, err := server.sessionRoom(session)
	if err != nil {
		return "请在测试房间内触发。", nil
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 || session.CurrentGameID != snapshot.ActiveGameID {
		return "请先开始一局测试；房间准备阶段不发送游戏效果。", nil
	}
	member := false
	for _, m := range snapshot.Members {
		member = member || m.PlayerID == session.routingPlayerID()
	}
	if !member {
		return "当前测试账号不在本局参与者中。", nil
	}
	uin, roomID, gameID, stageID := session.UIN, session.RoomID, session.CurrentGameID, server.effectTestStage(session)
	if reportedStage != 0 && reportedStage != stageID {
		return "已忽略旧关卡的测试上报。", nil
	}
	reply := "防挂测试上报已接收（测试模式，不自动封号）。"
	if kind == "tab" {
		reply = "TAB样本观察已接收；仅记录，不触发游戏效果或公告。"
	}
	if ready {
		reply = "TAB样本特征采样已连接测试服；仅记录命中，不触发游戏效果或公告。"
	}
	return reply, func() {
		_, _ = callRoomActor(server, roomID, "local-effect-test", func() (struct{}, error) {
			session.mu.Lock()
			defer session.mu.Unlock()
			current, exists := server.worldState().Room(roomID)
			if !exists || !server.localEffectTestAllowed(session) || session.UIN != uin || session.RoomID != roomID ||
				session.CurrentGameID != gameID || server.effectTestStage(session) != stageID {
				return struct{}{}, nil
			}
			now := current.Snapshot()
			if now.Phase != roomstate.PhaseInMatch || now.ActiveGameID != gameID {
				return struct{}{}, nil
			}
			if ready {
				qqt4EffectTestBudget.Lock()
				allowed := !time.Now().Before(qqt4EffectTestBudget.ready)
				if allowed {
					qqt4EffectTestBudget.ready = time.Now().Add(2 * time.Second)
				}
				qqt4EffectTestBudget.Unlock()
				if allowed {
					server.log(logEvent{Level: "info", Event: "security_effect_test_ready", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "client_fingerprint_sampler_ready_no_verdict"})
				}
				return struct{}{}, nil
			}
			qqt4EffectTestBudget.Lock()
			if time.Now().Before(qqt4EffectTestBudget.next) {
				qqt4EffectTestBudget.Unlock()
				return struct{}{}, nil
			}
			qqt4EffectTestBudget.next = time.Now().Add(2 * time.Second)
			qqt4EffectTestBudget.Unlock()
			if kind == "tab" {
				// Client signatures and manual simulations remain observations.
				// Do not turn them into gameplay, public speech or a cheat verdict.
				server.log(logEvent{Level: "info", Event: "security_effect_test", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID), GameID: gameID, Result: source + "_tab_observation_only_no_verdict"})
				return struct{}{}, nil
			}
			peers := server.liveRoomRoutingSessions(roomID)
			text := qqt4EffectTestText(kind, uin)
			channel := "room"
			if len(now.Members) == 1 {
				channel = "bugle"
				server.BroadcastSystemAnnouncement(text)
			} else {
				for _, peer := range peers {
					server.sendChatNotifications([]*connectionSession{peer}, "qqt_effect_test_notice", func(template []byte) ([]byte, error) {
						return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: recipientPlayerID(peer), Content: text})
					})
				}
			}
			server.log(logEvent{Level: "info", Event: "security_effect_test", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID), GameID: gameID, Result: source + "_" + kind + "_" + channel + "_test_only"})
			return struct{}{}, nil
		})
	}
}

// Caller holds session.mu. Resolve adventure stage from the live battle;
// delayed projections must neither accept old stages nor discard current ones.
func (server *Server) effectTestStage(session *connectionSession) uint32 {
	server.battleMu.RLock()
	b := server.battles[session.CurrentGameID]
	server.battleMu.RUnlock()
	if b != nil {
		return b.WireStageGameID()
	}
	return session.gameplayGameID()
}
