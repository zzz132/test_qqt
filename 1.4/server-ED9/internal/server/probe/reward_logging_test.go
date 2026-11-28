package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type rewardLogRecord struct {
	Level   string `json:"level"`
	Event   string `json:"event"`
	Account string `json:"account_id"`
	GameID  uint32 `json:"game_id"`
	Result  string `json:"result"`
}

func decodeRewardLogs(t *testing.T, buffer *bytes.Buffer) []rewardLogRecord {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(buffer.String(), "\n"), "\n")
	records := make([]rewardLogRecord, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record rewardLogRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

func findRewardLogs(records []rewardLogRecord, event string) []rewardLogRecord {
	matched := make([]rewardLogRecord, 0, 1)
	for _, record := range records {
		if record.Event == event {
			matched = append(matched, record)
		}
	}
	return matched
}

func uniqueRewardLog(t *testing.T, records []rewardLogRecord, event string) rewardLogRecord {
	t.Helper()
	matched := findRewardLogs(records, event)
	if len(matched) != 1 {
		t.Fatalf("%s records = %d, want 1; records=%+v", event, len(matched), records)
	}
	return matched[0]
}

// rewardReceiptField returns the value that follows key in a settlement receipt
// rendered as key_<value>_... segments.
func rewardReceiptField(t *testing.T, result, key string) string {
	t.Helper()
	index := strings.Index(result, key)
	if index < 0 {
		t.Fatalf("receipt %q lacks %q", result, key)
	}
	rest := result[index+len(key):]
	if end := strings.IndexByte(rest, '_'); end >= 0 {
		return rest[:end]
	}
	return rest
}

func newRewardLogSettlementServer(t *testing.T, logLevel string) (*Server, *connectionSession, *bytes.Buffer) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const uin uint32 = 1_200_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 575
	if err := store.Save(context.Background(), uin, profile); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	server := &Server{playerStore: store, logWriter: logs}
	server.config.LogLevel = logLevel
	session := &connectionSession{UIN: uin, Profile: profile, CurrentGameID: 42}
	// The commit path requires the real started-match settlement gate.
	attachStartedCompetitiveMatch(t, server, session, 42)
	return server, session, logs
}

func marshalRewardLogEvent(t *testing.T, event logEvent) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := json.NewEncoder(&buffer).Encode(event); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// TestCompetitiveSettlementReceiptInfoCompactAndDebugDetails runs the real
// committed settlement path (temp SQLite) at both log levels. Info must keep one
// compact receipt whose values match the durable profile, while the multiplier,
// scene and pattern breakdown exists only as a debug detail record.
func TestCompetitiveSettlementReceiptInfoCompactAndDebugDetails(t *testing.T) {
	infoServer, infoSession, infoLogs := newRewardLogSettlementServer(t, "info")
	if err := infoServer.commitCompetitiveSettlement(infoSession, competitiveSettlementCommit{Result: game.GameResultWin, MoneyReward: 50}, "hall"); err != nil {
		t.Fatal(err)
	}
	if infoSession.Profile.GameInfo.Money != 625 {
		t.Fatalf("info settlement balance = %d, want 625", infoSession.Profile.GameInfo.Money)
	}
	infoRecords := decodeRewardLogs(t, infoLogs)
	compact := uniqueRewardLog(t, infoRecords, "competitive_profile_result_committed")
	if compact.Level != "info" {
		t.Fatalf("committed receipt level = %q, want info", compact.Level)
	}
	if compact.Account != fmt.Sprint(infoSession.UIN) || compact.GameID != infoSession.CurrentGameID {
		t.Fatalf("committed receipt identity = account %q game %d", compact.Account, compact.GameID)
	}
	if got, want := rewardReceiptField(t, compact.Result, "outcome_"), fmt.Sprint(game.GameResultWin); got != want {
		t.Fatalf("receipt outcome = %q, want %q (%s)", got, want, compact.Result)
	}
	if got, want := rewardReceiptField(t, compact.Result, "points_applied_"), fmt.Sprint(infoSession.Profile.GameInfo.Point); got != want {
		t.Fatalf("receipt applied points = %q, want committed total %q (%s)", got, want, compact.Result)
	}
	if got, want := rewardReceiptField(t, compact.Result, "points_total_"), fmt.Sprint(infoSession.Profile.GameInfo.Point); got != want {
		t.Fatalf("receipt total points = %q, want profile %q (%s)", got, want, compact.Result)
	}
	if got := rewardReceiptField(t, compact.Result, "money_final_"); got != "50" {
		t.Fatalf("receipt money final = %q, want 50 (%s)", got, compact.Result)
	}
	if got, want := rewardReceiptField(t, compact.Result, "balance_"), fmt.Sprint(infoSession.Profile.GameInfo.Money); got != want {
		t.Fatalf("receipt balance = %q, want profile %q (%s)", got, want, compact.Result)
	}
	if got := rewardReceiptField(t, compact.Result, "cap_"); got == "" {
		t.Fatalf("receipt lost the point cap marker: %s", compact.Result)
	}
	if got := rewardReceiptField(t, compact.Result, "gm_"); got != "1.00" {
		t.Fatalf("receipt GM multiplier = %q, want 1.00 (%s)", got, compact.Result)
	}
	for _, verbose := range []string{"points_outcome_base_", "points_pre_effect_", "base_allowed_", "equipment_percent_", "pet_percent_", "pet_double_", "win_multiplier_", "money_base_", "patterns_", "native_base_", "scene_"} {
		if strings.Contains(compact.Result, verbose) {
			t.Fatalf("info receipt still carries verbose marker %q: %s", verbose, compact.Result)
		}
	}
	if records := findRewardLogs(infoRecords, "competitive_profile_result_committed_details"); len(records) != 0 {
		t.Fatalf("info stream emitted detail record: %+v", records)
	}
	if records := findRewardLogs(infoRecords, "competitive_reward_receipt"); len(records) != 0 {
		t.Fatalf("info stream emitted duplicate receipt: %+v", records)
	}
	for _, record := range infoRecords {
		if record.Level == "debug" {
			t.Fatalf("info stream emitted debug record: %+v", record)
		}
	}

	debugServer, debugSession, debugLogs := newRewardLogSettlementServer(t, "debug")
	if err := debugServer.commitCompetitiveSettlement(debugSession, competitiveSettlementCommit{Result: game.GameResultWin, MoneyReward: 50}, "hall"); err != nil {
		t.Fatal(err)
	}
	debugRecords := decodeRewardLogs(t, debugLogs)
	debugCompact := uniqueRewardLog(t, debugRecords, "competitive_profile_result_committed")
	if debugCompact.Result != compact.Result {
		t.Fatalf("compact receipt differs by log level:\ninfo  %s\ndebug %s", compact.Result, debugCompact.Result)
	}
	if debugSession.Profile.GameInfo.Money != infoSession.Profile.GameInfo.Money || debugSession.Profile.GameInfo.Point != infoSession.Profile.GameInfo.Point {
		t.Fatalf("settlement result depends on log level: money %d/%d points %d/%d",
			infoSession.Profile.GameInfo.Money, debugSession.Profile.GameInfo.Money,
			infoSession.Profile.GameInfo.Point, debugSession.Profile.GameInfo.Point)
	}
	details := uniqueRewardLog(t, debugRecords, "competitive_profile_result_committed_details")
	if details.Level != "debug" {
		t.Fatalf("detail record level = %q, want debug", details.Level)
	}
	for _, verbose := range []string{"points_outcome_base_", "points_pre_effect_", "base_allowed_", "equipment_percent_", "pet_percent_", "pet_double_chance_", "pet_double_applied_", "win_multiplier_", "money_base_", "money_final_", "balance_", "patterns_", "native_base_", "scene_", "cap_", "gm_"} {
		if !strings.Contains(details.Result, verbose) {
			t.Fatalf("debug detail record lost %q: %s", verbose, details.Result)
		}
	}
	receipt := uniqueRewardLog(t, debugRecords, "competitive_reward_receipt")
	if receipt.Level != "debug" {
		t.Fatalf("pre/post receipt level = %q, want debug", receipt.Level)
	}

	// Same scenario, old defaults: two info records, the second carrying the
	// full breakdown. Producing both through the real encoder keeps the
	// comparison to the record body rather than hand-counted strings.
	now := time.Now().UTC()
	oldCommitted := marshalRewardLogEvent(t, logEvent{Time: now, Level: "info", Event: compact.Event,
		ConnectionID: "", AccountID: compact.Account, GameID: compact.GameID, Result: details.Result})
	oldReceipt := marshalRewardLogEvent(t, logEvent{Time: now, Level: "info", Event: receipt.Event,
		AccountID: receipt.Account, GameID: receipt.GameID, Result: receipt.Result})
	newCommitted := marshalRewardLogEvent(t, logEvent{Time: now, Level: "info", Event: compact.Event,
		AccountID: compact.Account, GameID: compact.GameID, Result: compact.Result})
	oldBytes, newBytes := len(oldCommitted)+len(oldReceipt), len(newCommitted)
	if newBytes*100 > oldBytes*60 {
		t.Fatalf("info log bytes = %d, old same-scenario bytes = %d (want <= 60%%)", newBytes, oldBytes)
	}
	t.Logf("settlement info log bytes: old=%d (committed=%d receipt=%d) new=%d reduction=%.1f%%",
		oldBytes, len(oldCommitted), len(oldReceipt), newBytes, 100*(1-float64(newBytes)/float64(oldBytes)))
}

// TestCompetitiveRoomSettlementReceiptCompactsInfo covers the party settlement
// path, which writes the same receipt shape per prepared member.
func TestCompetitiveRoomSettlementReceiptCompactsInfo(t *testing.T) {
	logs := &bytes.Buffer{}
	server := &Server{logWriter: logs}
	server.config.LogLevel = "info"
	base := game.DefaultPlayerProfile()
	base.GameInfo.Money = 575
	committed := base
	committed.GameInfo.Money = 625
	committed.GameInfo.Point = 50
	session := &connectionSession{UIN: 1_200_002, Profile: base}
	server.applyCompetitiveRoomSettlementProfiles([]preparedCompetitiveRoomSettlement{{
		petRound:    application.PetRoundSettlement{GameID: 77},
		session:     session,
		uin:         session.UIN,
		settlement:  competitiveSettlementCommit{Result: game.GameResultWin, MoneyReward: 50, PointCap: 300},
		baseProfile: base,
		profile:     committed,
		progression: game.ProgressionChange{AppliedPoints: 50},
	}}, nil)
	records := decodeRewardLogs(t, logs)
	receipt := uniqueRewardLog(t, records, "competitive_profile_result_committed")
	if receipt.Level != "info" || receipt.Account != fmt.Sprint(session.UIN) || receipt.GameID != 77 {
		t.Fatalf("room settlement receipt = %+v", receipt)
	}
	if got, want := rewardReceiptField(t, receipt.Result, "money_final_"), "50"; got != want {
		t.Fatalf("room receipt money = %q, want %q (%s)", got, want, receipt.Result)
	}
	if got, want := rewardReceiptField(t, receipt.Result, "balance_"), "625"; got != want {
		t.Fatalf("room receipt balance = %q, want %q (%s)", got, want, receipt.Result)
	}
	if got, want := rewardReceiptField(t, receipt.Result, "cap_"), "300"; got != want {
		t.Fatalf("room receipt cap = %q, want %q (%s)", got, want, receipt.Result)
	}
	if strings.Contains(receipt.Result, "equipment_percent_") || strings.Contains(receipt.Result, "patterns_") {
		t.Fatalf("room info receipt is not compact: %s", receipt.Result)
	}
	if len(findRewardLogs(records, "competitive_profile_result_committed_details")) != 0 ||
		len(findRewardLogs(records, "competitive_reward_receipt")) != 0 {
		t.Fatalf("room info stream emitted duplicate records: %+v", records)
	}
}

// TestBossCoinPickupLogsAreDebugOnly keeps the per-pickup sugar records off the
// default stream without changing what is credited.
func TestBossCoinPickupLogsAreDebugOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		level  string
		detail bool
	}{{"info", "info", false}, {"debug", "debug", true}} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, _, battle := newBossCoinUDPFixture(t)
			logs := &bytes.Buffer{}
			server.logWriter = logs
			server.config.LogLevel = tc.level
			_, ciphertext := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
			server.observeBossCoinUDPPickups(owner, 7, ciphertext)
			if got := battle.SceneRewards()[2].Money; got != 100 {
				t.Fatalf("UDP coin credited %d, want 100", got)
			}
			records := decodeRewardLogs(t, logs)
			matched := findRewardLogs(records, "competitive_boss_coin_udp_recorded")
			if !tc.detail {
				if len(matched) != 0 {
					t.Fatalf("info stream emitted per-pickup detail: %+v", matched)
				}
				for _, record := range records {
					if record.Level == "debug" {
						t.Fatalf("info stream emitted debug record: %+v", record)
					}
				}
				return
			}
			if len(matched) != 1 || matched[0].Level != "debug" {
				t.Fatalf("debug per-pickup detail = %+v", matched)
			}
			if !strings.Contains(matched[0].Result, "pickups_1_money_100_pending_settlement_player_2_item_") {
				t.Fatalf("debug per-pickup detail lost receipts: %s", matched[0].Result)
			}
		})
	}
}

// TestBossCoinTCPPickupLogIsDebugOnly covers the reliable copy that reaches the
// same exactly-once accounting.
func TestBossCoinTCPPickupLogIsDebugOnly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		level  string
		detail bool
	}{{"info", "info", false}, {"debug", "debug", true}} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, _, battle := newBossCoinUDPFixture(t)
			logs := &bytes.Buffer{}
			server.logWriter = logs
			server.config.LogLevel = tc.level
			batch, _ := coinUDPBatch(t, 77, 1, 2, game.NotifyPlayerGetItem, 101)
			result := sendReliableBossRuleEvent(t, server, owner, 1, game.NotifyPlayerGetItem, batch.Entries[0].Package.Messages[0].Data)
			if !result.handled || len(result.response) == 0 {
				t.Fatalf("reliable coin receipt = %+v", result)
			}
			if got := battle.SceneRewards()[2].Money; got != 100 {
				t.Fatalf("TCP coin credited %d, want 100", got)
			}
			records := decodeRewardLogs(t, logs)
			matched := findRewardLogs(records, "competitive_boss_coin_tcp_recorded")
			if !tc.detail {
				if len(matched) != 0 {
					t.Fatalf("info stream emitted per-pickup detail: %+v", matched)
				}
				return
			}
			if len(matched) != 1 || matched[0].Level != "debug" ||
				!strings.Contains(matched[0].Result, "player_2_item_") {
				t.Fatalf("debug per-pickup detail = %+v", matched)
			}
		})
	}
}
