package probe

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// This opt-in observes server acceptance/construction, never native dispatch,
// application, rendering or complete gameplay simulation. No verifier is set.
type NativeDataHookConfig struct {
	Enabled        bool                          `json:"enabled,omitempty"`
	Directory      string                        `json:"directory,omitempty"`
	SourceRevision string                        `json:"source_revision,omitempty"`
	Resources      []contests.NativeDataResource `json:"resources,omitempty"`
	QueueDepth     int                           `json:"queue_depth,omitempty"`
	MaxActive      int                           `json:"max_active,omitempty"`
	DiskLimitMB    int                           `json:"disk_limit_mb,omitempty"`
}

type nativeDataPreparedStage struct{ init contests.NativeDataStageInit }

func nativeAdventureRoster(players []match.AdventureParticipant) []contests.NativeDataPlayer {
	result := make([]contests.NativeDataPlayer, 0, len(players))
	for _, p := range players {
		result = append(result, contests.NativeDataPlayer{UIN: p.UIN, PlayerID: p.PlayerID, RoleID: p.RoleID, TeamID: uint16(p.TeamID)})
	}
	return result
}
func nativeCompetitiveRoster(players []match.CompetitiveParticipant) []contests.NativeDataPlayer {
	result := make([]contests.NativeDataPlayer, 0, len(players))
	for _, p := range players {
		result = append(result, contests.NativeDataPlayer{UIN: p.UIN, PlayerID: p.PlayerID, RoleID: p.RoleID, TeamID: uint16(p.TeamID)})
	}
	return result
}

func (server *Server) prepareNativeDataStage(roomID uint16, gameID uint32, data game.GameBeginData, roster []contests.NativeDataPlayer) *nativeDataPreparedStage {
	if server.nativeDataHooks == nil {
		return nil
	}
	wire, err := data.MarshalNetworkBinary()
	init := contests.NativeDataStageInit{Key: contests.NativeDataStageKey{GameID: gameID, StageGameID: data.GameID, RoomID: roomID, MapID: data.MapID},
		GameBeginWire: wire, ServerCombat: data.ServerAdventureCombat, Roster: roster, StartedAt: time.Now().UTC(),
		SourceRevision: server.config.NativeDataHooks.SourceRevision, Resources: server.config.NativeDataHooks.Resources}
	if err != nil {
		init.GameBeginWire = nil
	}
	return &nativeDataPreparedStage{init: init}
}

func (server *Server) beginNativePreparedStage(stage *nativeDataPreparedStage, envelopes ...[]byte) {
	if server.nativeDataHooks == nil || stage == nil {
		return
	}
	init := stage.init
	// These are exact PREPARED envelopes, not native object bodies or evidence
	// that a socket/client applied them. Schema remains unknown (0); do not set
	// InitialExtensionsCaptured, whose verifier meaning is stronger than this.
	for _, wire := range envelopes {
		if len(wire) != 0 {
			init.InitialExtensions = append(init.InitialExtensions, contests.NativeDataExtension{Wire: wire})
		}
	}
	var id string
	server.nativeDataHooks.mu.Lock()
	if e := server.nativeDataHooks.active[init.Key.GameID]; e != nil {
		id = e.id
	}
	server.nativeDataHooks.mu.Unlock()
	if id == "" {
		if run := server.contest(init.Key.GameID); run != nil {
			id = run.id // existing immutable server contest identity, never a packet
		}
	}
	if id == "" {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return
		}
		id = hex.EncodeToString(random[:])
	}
	_ = server.nativeDataHooks.BeginPublishedStage(id, init)
}

func (server *Server) sealNativePublishedStage(gameID uint32, roomID uint16, wireID uint32, outcome string) {
	if server.nativeDataHooks == nil {
		return
	}
	_ = server.nativeDataHooks.SealStage(gameID, roomID, wireID, contests.NativeDataTerminal{Outcome: outcome})
}
func (server *Server) recordNativeAcceptedWire(roomID uint16, wireID uint32, wire contests.NativeDataAcceptedWire) {
	if server.nativeDataHooks != nil {
		_ = server.nativeDataHooks.AppendAcceptedWire(roomID, wireID, wire)
	}
}

func (server *Server) initNativeDataHooks() {
	cfg := server.config.NativeDataHooks
	if !cfg.Enabled {
		return
	} // No directory/stat/file operation in default mode.
	depth, maxActive := cfg.QueueDepth, cfg.MaxActive
	if depth == 0 {
		depth = 128
	}
	if maxActive == 0 {
		maxActive = 3
	}
	disk, diskErr := newNativeHookDiskBudget(cfg)
	open := func(id string) (*contests.NativeDataRun, error) {
		if diskErr != nil {
			return nil, diskErr
		}
		if err := disk.reserve(id); err != nil {
			return nil, err
		}
		// Nil verifier is intentional and keeps NativeDataComplete=false.
		return contests.NewNativeDataRun(disk.root, id, contests.NativeDataOptions{QueueDepth: 64, MaxStageBytes: nativeHookStageBytes, MaxStages: nativeHookMaxStages})
	}
	onClosed := func(id string, report nativeDataHookReport, err error) {
		if disk != nil {
			disk.finish(id, report)
		}
		first := report.FirstError
		if first == "" && err != nil {
			first = err.Error()
		}
		server.log(logEvent{Level: "info", Event: "native_server_witness_closed", Result: fmt.Sprintf("accepted_%d_rejected_%d_native_complete_false", report.AcceptedHooks, report.RejectedHooks), ErrorContext: first})
	}
	r, err := newNativeDataHookRegistry(depth, maxActive, open, onClosed)
	if err != nil {
		if disk != nil {
			disk.closeOwnedLock()
		}
		server.log(logEvent{Level: "warn", Event: "native_server_witness_disabled", ErrorContext: err.Error()})
		return
	}
	if disk != nil {
		r.onShutdown = disk.closeOwnedLock
		r.onRecovery = disk.persistRecovery
	}
	server.nativeDataHooks = r
}
