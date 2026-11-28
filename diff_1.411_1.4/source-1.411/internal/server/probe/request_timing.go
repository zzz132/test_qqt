package probe

import (
	"database/sql"
	"strings"
	"time"

	"qqtang/internal/server/persistence"
)

type requestTimingReport struct {
	Operation          string    `json:"operation"`
	StartedUTC         time.Time `json:"started_utc"`
	ElapsedMS          float64   `json:"elapsed_ms"`
	OnlinePlayers      int       `json:"online_players,omitempty"`
	Returned           int       `json:"returned_count"`
	ProfileLoads       int       `json:"profile_loads,omitempty"`
	GlobalDBWaitCount  int64     `json:"global_db_wait_count_delta"`
	GlobalDBWaitMS     float64   `json:"global_db_wait_ms_delta"`
	GlobalDBWaitScope  string    `json:"global_db_wait_scope"`
	LobbyReadPoolSize  int       `json:"lobby_read_pool_size,omitempty"`
	LobbyReadWaitCount int64     `json:"lobby_read_global_db_wait_count_delta,omitempty"`
	LobbyReadWaitMS    float64   `json:"lobby_read_global_db_wait_ms_delta,omitempty"`
}

type requestTimingSample struct {
	server                  *Server
	connectionID, operation string
	started                 time.Time
	before                  sql.DBStats
	lobbyRead               *persistence.LobbyReadView
	beforeLobby             sql.DBStats
	force                   bool
	online, returned, loads int
}

func (server *Server) beginRequestTiming(session *connectionSession, id, operation string, firstBit uint32) *requestTimingSample {
	sample := &requestTimingSample{server: server, connectionID: id, operation: operation, started: time.Now()}
	if server.playerStore != nil {
		sample.before = server.playerStore.DiagnosticDBStats()
		sample.lobbyRead = server.playerStore.LobbyReadView()
		if sample.lobbyRead != nil {
			sample.beforeLobby = sample.lobbyRead.Stats()
		}
	}
	if session != nil {
		sample.force = session.lobbyDiagnosticBits.Or(firstBit)&firstBit == 0
	}
	return sample
}

func (sample *requestTimingSample) finish() {
	elapsed := time.Since(sample.started)
	if sample.server.logWriter == nil || !sample.force && elapsed < 250*time.Millisecond {
		return
	}
	after := sample.before
	if sample.server.playerStore != nil {
		after = sample.server.playerStore.DiagnosticDBStats()
	}
	// These counters cover all concurrent database users in this time window;
	// they are correlation data, not waiting attributed to this request alone.
	report := &requestTimingReport{
		Operation: sample.operation, StartedUTC: sample.started.UTC(), ElapsedMS: float64(elapsed) / float64(time.Millisecond),
		OnlinePlayers: sample.online, Returned: sample.returned, ProfileLoads: sample.loads,
		GlobalDBWaitCount: after.WaitCount - sample.before.WaitCount,
		GlobalDBWaitMS:    float64(after.WaitDuration-sample.before.WaitDuration) / float64(time.Millisecond),
		GlobalDBWaitScope: "main_player_store_pool",
	}
	if sample.lobbyRead != nil {
		afterLobby := sample.lobbyRead.Stats()
		report.LobbyReadPoolSize = afterLobby.MaxOpenConnections
		report.LobbyReadWaitCount = afterLobby.WaitCount - sample.beforeLobby.WaitCount
		report.LobbyReadWaitMS = float64(afterLobby.WaitDuration-sample.beforeLobby.WaitDuration) / float64(time.Millisecond)
	}
	sample.server.log(logEvent{Level: "info", Event: "lobby_request_timing", ConnectionID: sample.connectionID, RequestTiming: report})
}

func initialLobbyReplyBit(result string) uint32 {
	switch {
	case result == "qqt_login_success":
		return 16
	case strings.HasPrefix(result, "qqt_room_list_"):
		return 32
	case strings.HasPrefix(result, "qqt_player_list_"):
		return 64
	default:
		return 0
	}
}
