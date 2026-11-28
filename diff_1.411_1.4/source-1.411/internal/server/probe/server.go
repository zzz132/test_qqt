package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"crypto/hmac"
	"qqtang/internal/accountauth"
	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activitycontent"
	"qqtang/internal/game/battleai"
	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/chatfilter"
	"qqtang/internal/game/contests"
	"qqtang/internal/game/craftcatalog"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/functionitem"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/roledata"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/persistence"
	"qqtang/internal/server/registrationip"
	"qqtang/internal/shopauth"
)

const (
	localDirectoryRequestCommand uint16 = 0x0133
	localDirectoryRequestRoute   uint16 = 6
	localDirectoryRequestMarker  uint16 = 0xFFFF
	// Verified captures use 0x00FE on the game/TLS probes and 0x00FD on
	// the HTTP fallback. Directory responses use 0x00FE.
	localDirectoryRequestSectionID      uint16 = 0x00FD
	localDirectoryProbeRequestSectionID uint16 = 0x00FE
)

type Server struct {
	roomCoinNotices            sync.Map // room ID -> one replaceable publication generation
	roomCoinPendingRooms       sync.Map // pending stable game ID -> room ID; cleared on delivery/start
	roomCoinQueueTestHook      func(completedRoomRecipient, uint32, []roomCoinNoticeRow) bool
	competitiveCompletions     sync.Map // game ID -> immutable captured completion
	competitiveCompletionOnce  sync.Once
	competitiveCompletionSlots chan struct{}
	competitiveCompletionWG    sync.WaitGroup
	matchTaskPublications      sync.Map                // completion key -> retry a post-terminal outbox release
	nativeDataHooks            *nativeDataHookRegistry // cold init only; nil by default
	adventureDamageCompletions sync.Map                // stable game ID -> bounded, short-lived audit completion
	activityRounds             sync.Map                // game ID -> *activityRound; each round owns its scene ledger.
	matchStarts                sync.Map                // game ID -> *matchStartDelivery; room actor owns mutations.
	activityContent            *activitycontent.Store
	gmCollectionResetting      sync.Map // uint32 UIN -> temporary manual GM binding gate

	config                  Config
	memoryWindowV2Approvals memoryWindowV2ApprovalRegistry
	dailyAdventure          dailyAdventureState
	registrationIPs         registrationIPState

	adventureDifficultyClock func() time.Time
	// Nil in production; per-server clock seam for admission boundary tests.
	entryClock func() time.Time

	serverLifecycle
	authenticationState

	gameDataSeq           atomic.Uint32
	capture               *capture.Writer
	captureStopped        atomic.Bool
	mapCatalog            *mapdata.Catalog
	adventureRules        *mapdata.AdventureRules
	roleRules             *roledata.Rules
	equipmentCatalog      *equipment.Catalog
	forgeCatalog          *craftcatalog.Catalog
	combineCatalog        *craftcatalog.CombineCatalog
	itemKindsByID         map[uint16]string
	itemNamesByID         map[uint16]string
	itemEffectCatalog     *itemeffect.Catalog
	breakEggCatalog       *functionitem.BreakEggCatalog
	shopCatalog           *shopcatalog.Catalog
	taskCatalog           *taskcatalog.Catalog
	playerStore           *persistence.PlayerStore
	playerService         *application.PlayerService
	world                 *application.World
	petCardsByItem        map[uint16]petcatalog.CardLink
	petCardItemByType     map[uint32]uint16
	petInnateSkillsByType map[uint32][]byte
	petSkillBooksByItem   map[uint16]petcatalog.SkillBookLink
	petSkillItemByID      map[byte]uint16
	petFoodsByItem        map[uint16]petcatalog.FoodLink
	petExperienceTable    []uint32
	logFile               *rotatingLogFile
	logWriter             io.Writer
	logMu                 sync.Mutex
	applicationMu         sync.Mutex
	roomActors            roomActorSystem
	roomReadyTimeouts     roomReadyTimeoutRegistry
	roomLobbyPushes       roomLobbyCoalescer
	roomLobbyCache        roomLobbyDeferredCache
	battleMu              sync.RWMutex
	battles               map[uint32]*match.AdventureBattle
	competitiveBattles    map[uint32]*match.CompetitiveBattle
	settlementMu          sync.Mutex
	settlementGates       map[uint32]*roomSettlementGate
	settlementOwners      atomic.Uint64
	// settlementPruneHook is a per-server test seam (see pruneSettlementGatesLocked).
	settlementPruneHook func(gameID uint32)
	// competitiveFinishTestHook is a per-server test seam for a post-commit
	// actor finalization failure (nil in production).
	competitiveFinishTestHook func() error
	// settlementCleanupHold is a per-server test seam invoked while the
	// void-only cleanup lease holds the game gate. Nil in production.
	settlementCleanupHold func()
	// settlementNoneBeforeAbandon is a per-server test seam invoked after a
	// typed-None resume promotes its evidence and before the gate is abandoned.
	settlementNoneBeforeAbandon func()
	// competitiveWorkerPreClaim is a per-server test seam invoked after the
	// worker froze its plan and before its first gate claim. Nil in production.
	competitiveWorkerPreClaim func()
	// settlementRecoveries holds one small immutable record per Unresolved
	// settlement. It is guarded by settlementMu and bounded by the settlement
	// gate capacity; it never references a battle or a live session.
	settlementRecoveries map[uint32]*roomSettlementRecovery
	// settlementCommitted records the in-process proof that a game's room-wide
	// reward transaction actually returned success. Per-stage receipts alone
	// are not proof: a departure writes the same stage ID before the final
	// settlement runs. Guarded by settlementMu, bounded by the gate capacity.
	settlementCommitted    map[uint32]time.Time
	workbookDeliveries     map[uint32]*workbookDeliveryRound
	competitiveAIMu        sync.Mutex
	competitiveAIPolicy    battleengine.Policy
	competitiveAICloser    io.Closer
	competitiveAIRuntime   map[uint32]*liveCompetitiveAIRuntime
	liveMu                 sync.RWMutex
	screenMu               sync.Mutex
	screenGrants           map[string]*spectatorScreenGrant
	contestMu              sync.Mutex
	contestRuns            map[uint32]*contestRuntime
	contestRooms           map[uint16]*contestPlan
	liveSessions           map[net.Conn]*connectionSession
	tcpSenders             map[net.Conn]*tcpSender
	tcpIngress             tcpIngressState
	requestGuardOnce       sync.Once
	requestGuardState      *requestGuardRuntime
	ipBansMu               sync.RWMutex
	ipBans                 map[string]persistence.IPBan
	roomPeerUDPMu          sync.Mutex
	roomPeerUDPEndpoints   map[roomPeerUDPKey]roomPeerUDPEndpoint
	roomPeerUDPPresence    map[uint32]roomPeerUDPEndpoint
	roomPeerUDPSequences   map[uint32]*roomPeerUDPSequence
	roomPeerUDPSendMu      map[uint32]*sync.Mutex
	roomPeerRelayStats     map[roomPeerRelayDiagnosticKey]roomPeerRelayDiagnostic
	roomPeerPartialTargets atomic.Uint64
	qqt1UDPRecovery        qqt1UDPRecoveryDiagnostics
	roomPeerBandwidth      roomPeerBandwidthCounters
	transportTraffic       transportTrafficCounters
	peerDirectProbes       peerDirectProbeRegistry
	npcIntents             npcIntentRegistry
	roomPeerCompression    roomPeerCompressionRegistry
	roomPeerRejections     roomPeerUDPRejectionDiagnostics
	roomPeerInputBudget    roomPeerInputMinuteBudget
	matchInputRejections   qqt4MatchInputRejectionDiagnostics
	teamSteps              teamStepRegistry
	virtualRoomPeerSeq     map[uint32]uint32
	virtualRoomPeerSendMu  map[uint32]*sync.Mutex
	gmHandler              http.Handler
	gmHTTPServer           *http.Server
	mobileSpectator        *mobileSpectator
	directoryHallPayload   []byte
	gameSectionID          uint16
	sessionPath            string

	roomPeerInputObservation roomPeerInputObservation
	securityRecorder         *securityaudit.Recorder
	securityObserver         *securityaudit.Observer
	securityGeometry         sync.Map
	adventureGuardBoot       string

	// Auxiliary-history retention state: at most one round at a time and at
	// most one failure warning per hour (see runAuxiliaryHistoryMaintenance).
	auxiliaryHistoryRunning    atomic.Bool
	auxiliaryHistoryWarnedUnix atomic.Int64
}

type connectionSession struct {
	inventoryPageItems          []game.ItemInfo // View only; never persisted as ownership.
	inventoryPageNext           time.Time
	inventoryPageVersion        uint64 // Snapshot of accepted non-page notifications.
	inventoryOutboundVersion    atomic.Uint64
	petrificationReady          atomic.Bool
	petrificationSlide          atomic.Bool
	petrificationDiagnosticNext time.Time
	// Scoped to one TCP dispatch. The connection drains this work after its
	// room-actor turn, before reading another packet or completing disconnect.
	departureWork          *departureWork
	departureRewardContext *departureRewardContext
	mu                     sync.Mutex
	contestReady           atomic.Bool
	teamStepsReady         atomic.Bool
	contestReads           contestReadBudget
	activityLandingRejects pickupNoticeLimiter
	petCodexRead           petCodexReadCache
	contestPlan            *contestPlan
	// Revokes this transport for either moderation or a newer district login;
	// it does not by itself ban the durable account.
	moderationKicked atomic.Bool
	// Private UI state is opt-in only after the native receiver is installed.
	// Its transport lock is independent of the actor lock; lobby list polling
	// must not repeatedly enqueue an unchanged full courage balance.
	adventureStateReady      atomic.Bool
	blastWaveReady           atomic.Bool
	adventureIconsReady      atomic.Bool
	roomSignupReady          atomic.Bool
	matchStartReady          atomic.Bool
	petEggsReady             atomic.Bool
	adventureDifficultyReady atomic.Bool
	adventureDamageReady     atomic.Bool
	adventureDamageVersion   atomic.Uint32
	regionReadyStage         atomic.Uint32
	regionControlAt          time.Time
	regionControlCount       uint32
	roomOwnerTransferReady   atomic.Bool
	roomPreview              atomic.Pointer[roomPreviewSubscription]
	roomPetAppearanceReady   atomic.Bool
	roomPetResultsReady      atomic.Bool
	lobbyGameType            atomic.Uint32
	adventureProgressMu      sync.Mutex
	adventureProgressSent    bool
	adventureProgressPoints  int64
	// Deduplicate private point receipts independently of the session actor lock.
	competitivePointsNoticeMu     sync.Mutex
	competitivePointsNoticeGameID uint32
	// Account binding includes non-owning shop/continuation sockets; liveUIN
	// deliberately remains zero on those sockets for single-owner protection.
	boundUIN atomic.Uint32
	// First-login/list timing records are bounded to this socket.
	lobbyDiagnosticBits atomic.Uint32
	// Only lobby continuation candidates publish here. Departure must filter
	// by account and socket purpose before waiting for another session's lock.
	continuationUIN atomic.Uint32
	projectionMu    sync.Mutex
	projections     []sessionProjection
	done            chan struct{}
	transportDone   chan struct{}
	// done stops background senders before departure. cleanupDone additionally
	// waits for room settlement, lobby removal and live-session unregistration.
	cleanupDone chan struct{}
	// Default-on ingress budgets for this socket. Only the connection reader
	// goroutine spends them; the unauthenticated admission slot is released by
	// a completed proof, a live login or a validated spectator ticket, never by
	// a claimed UIN.
	ingress               tcpIngressBudget
	authAdmissionReleased atomic.Bool
	releaseAuthAdmission  func()
	loginAdmission        *districtLoginAdmission
	auxiliary             bool
	continuation          bool
	UIN                   uint32
	Profile               game.PlayerProfile
	// Kept across profile reloads until the client's expired icon is cleared.
	inventoryExpiries map[uint16]game.ItemInfo
	// Only a scalar bonus for this live session is cached, never a full profile
	// or an account history. Explicit card use invalidates it across sockets.
	chatTomeBonusEpoch atomic.Uint64
	chatTomeBonus      chatTomeDailyBonus
	// temporaryPlayerID is the client-visible actor identity. It is allocated
	// while the primary session is online and is never written to the account
	// save. The durable account is identified by UIN instead.
	temporaryPlayerID uint16
	// Role and colour selections survive room changes for the lifetime of the
	// online session. RoleID is mirrored into Profile because legacy wire
	// structures embed it in GAME_INFO; TeamID has no profile field.
	SelectedRoleID     byte
	SelectedTeamID     byte
	CurrentMapID       uint32
	CurrentGameID      uint32
	CurrentStageGameID uint32
	RoomID             uint16
	// detachedRoomID records a room membership already removed by an
	// authoritative between-stage elimination. The native client consumes its
	// GAME_OVER first and sends REQUEST_LEAVE_ROOM only when it closes that
	// scene; the matching response must therefore be built from that later
	// request instead of being pushed unsolicited.
	detachedRoomID uint16
	worldUIN       uint32
	liveUIN        atomic.Uint32
	liveRoomID     atomic.Uint32
	// Invalidates mode-0 return-path proofs when this login leaves/rejoins,
	// including rejoining the same numbered room with the same player identity.
	udpRendezvousRoomEpoch atomic.Uint64
	// spectatingRoomID is a read-only patrol subscription. It never changes
	// World membership, room seats, ready state, match participants, or rewards.
	spectatingRoomID atomic.Uint32
	// livePlayerID is the immutable room-wire identity used while locating a
	// peer. Keeping it atomic avoids re-locking the request actor's session
	// from inside a dispatcher that already owns actor.mu.
	livePlayerID  atomic.Uint32
	liveSectionID atomic.Uint32
	liveKinIndex  atomic.Uint32
	liveRoleID    atomic.Uint32
	// pendingProfile is a lock-free handoff from an auxiliary connection (for
	// example the native shop socket) to the primary game connection.  A
	// dispatcher must never hold one connection's session.mu while waiting for
	// another connection's session.mu: two simultaneous account operations can
	// otherwise form an ABBA deadlock. Production treats it as an invalidation
	// and reloads the durable record at consumption, since these snapshots can
	// be published out of transaction order. Store-free fixtures use its value.
	pendingProfile       atomic.Pointer[game.PlayerProfile]
	lastPacket           atomic.Value
	connection           net.Conn
	connectionID         string
	localAddress         string
	remoteAddress        string
	openedAt             time.Time
	transportClosed      atomic.Bool
	authUIN              uint32
	authNonce            []byte
	authChallengeExpires time.Time
	authNavigationUIN    atomic.Uint32
	authProofUIN         atomic.Uint32
	authShopVersion      uint32
	authShopTime         int64
	authShopTag          []byte
	shopLifecycleMu      sync.Mutex
	shopSecurity         *adventureLoginSecurity
	shopPrimary          *connectionSession
	authLauncherVersion  uint32
	authContentVersion   string
	adventureSecurity    atomic.Pointer[adventureLoginSecurity]
	integrity15          *integrity15Binding // Owning session mutex only; no cross-session reads.
	// Owning-session budget survives READY/new producer/invalid binding resets.
	integrity15MonitorLastWrite time.Time
	// Independent record-only window state; READY never resets connection budgets.
	memoryWindow                *memoryWindowBinding
	memoryWindowV2              *memoryWindowV2Binding
	memoryWindowHealth          *memoryWindowHealthReceipt
	memoryWindowHealthOrdinal   uint64
	memoryWindowHealthLastWrite time.Time
	memoryWindowChangeLastWrite time.Time
}

// sessionProjection is a command sent to one connection actor by the room or
// match authority. Cross-player code appends commands to the recipient's
// mailbox; it never waits for the recipient's session mutex. The recipient
// applies the commands at its next serialized request boundary.
type sessionProjection struct {
	kind        sessionProjectionKind
	roomEpoch   uint64
	roomID      uint16
	gameID      uint32
	stageGameID uint32
	mapID       uint32
}

type sessionProjectionKind byte

const (
	sessionProjectionStartMatch sessionProjectionKind = iota + 1
	sessionProjectionAdvanceStage
	sessionProjectionLeaveRoom
	sessionProjectionCancelMatch
)

func (session *connectionSession) selectedRoleID() byte {
	if session == nil {
		return 0
	}
	if session.SelectedRoleID != 0 {
		return session.SelectedRoleID
	}
	return session.Profile.GameInfo.RoleID
}

func (session *connectionSession) setSelectedRoleID(roleID byte) {
	if session == nil {
		return
	}
	session.SelectedRoleID = roleID
	session.Profile.GameInfo.RoleID = roleID
	session.liveRoleID.Store(uint32(roleID))
}

func (session *connectionSession) selectedTeamID() byte {
	if session == nil || session.SelectedTeamID < game.MinRoomTeamID || session.SelectedTeamID > game.MaxRoomTeamID {
		return game.MinRoomTeamID
	}
	return session.SelectedTeamID
}

func (session *connectionSession) setSelectedTeamID(teamID byte) {
	if session == nil || teamID < game.MinRoomTeamID || teamID > game.MaxRoomTeamID {
		return
	}
	session.SelectedTeamID = teamID
}

// replaceProfile applies a freshly loaded durable profile without allowing a
// shop, pet, craft, or settlement refresh to roll the online character back
// to the non-persisted zero/default value.
func (session *connectionSession) replaceProfile(profile game.PlayerProfile) {
	if session == nil {
		return
	}
	if session.temporaryPlayerID != 0 {
		profile.PlayerID = session.temporaryPlayerID
	}
	roleID := session.selectedRoleID()
	session.trackInventoryExpiries(profile.Inventory)
	session.Profile = profile
	if roleID != 0 {
		session.Profile.GameInfo.RoleID = roleID
		session.SelectedRoleID = roleID
	}
	session.livePlayerID.Store(uint32(session.Profile.PlayerID))
	session.liveSectionID.Store(uint32(session.Profile.SectionID))
	session.liveKinIndex.Store(session.Profile.KinIndex)
	session.liveRoleID.Store(uint32(session.Profile.GameInfo.RoleID))
}

func (session *connectionSession) applyPendingProfile() {
	if session == nil {
		return
	}
	profile := session.pendingProfile.Swap(nil)
	if profile == nil {
		return
	}
	session.replaceProfile(*profile)
}

func (session *connectionSession) enqueueProjection(projection sessionProjection) {
	if session == nil {
		return
	}
	if projection.kind != sessionProjectionLeaveRoom && projection.roomEpoch == 0 {
		projection.roomEpoch = session.udpRendezvousRoomEpoch.Load() + 1
	}
	session.projectionMu.Lock()
	session.projections = append(session.projections, projection)
	session.projectionMu.Unlock()
}

// applyPendingProjections runs only while the recipient connection owns
// session.mu. Commands are deliberately small and idempotent: World/Room is
// authoritative, while these fields are merely the native-client routing
// projection of that state.
func (session *connectionSession) applyPendingProjections() {
	if session == nil {
		return
	}
	session.projectionMu.Lock()
	projections := session.projections
	session.projections = nil
	session.projectionMu.Unlock()
	for _, projection := range projections {
		if projection.roomEpoch != 0 && projection.roomEpoch != session.udpRendezvousRoomEpoch.Load()+1 {
			continue
		}
		switch projection.kind {
		case sessionProjectionStartMatch:
			if session.liveRoomID.Load() != uint32(projection.roomID) || session.liveUIN.Load() == 0 {
				continue
			}
			session.CurrentGameID = projection.gameID
			session.CurrentStageGameID = projection.stageGameID
			session.CurrentMapID = projection.mapID
		case sessionProjectionAdvanceStage:
			if session.liveRoomID.Load() != uint32(projection.roomID) || session.CurrentGameID != projection.gameID {
				continue
			}
			session.CurrentStageGameID = projection.stageGameID
			session.CurrentMapID = projection.mapID
		case sessionProjectionCancelMatch:
			if session.liveRoomID.Load() == uint32(projection.roomID) && session.CurrentGameID == projection.gameID {
				session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 0, 0, 0
			}
		case sessionProjectionLeaveRoom:
			if projection.roomID != 0 && session.liveRoomID.Load() != 0 && session.liveRoomID.Load() != uint32(projection.roomID) {
				continue
			}
			session.RoomID = 0
			session.worldUIN = 0
			session.publishLiveRoomID(0)
			session.CurrentGameID = 0
			session.CurrentStageGameID = 0
			session.CurrentMapID = 0
		}
	}
}

// applyOrEnqueueProjection preserves immediate state for an idle connection
// without ever blocking a busy peer. This is the adapter-facing mailbox edge
// of the room actor model.
func (session *connectionSession) applyOrEnqueueProjection(projection sessionProjection) {
	if session == nil {
		return
	}
	if session.mu.TryLock() {
		session.enqueueProjection(projection)
		session.applyPendingProjections()
		session.mu.Unlock()
		return
	}
	session.enqueueProjection(projection)
}

// routingPlayerID returns the lock-free identity maintained by setUIN and
// replaceProfile.  The TryLock fallback exists only for small focused tests
// that construct sessions directly instead of publishing them through the
// production login path; it never waits on another dispatcher.
func (session *connectionSession) routingPlayerID() uint16 {
	if session == nil {
		return 0
	}
	if playerID := uint16(session.livePlayerID.Load()); playerID != 0 {
		return playerID
	}
	if session.mu.TryLock() {
		playerID := session.Profile.PlayerID
		session.mu.Unlock()
		return playerID
	}
	return 0
}

func (session *connectionSession) routingSectionID() uint16 {
	if session == nil {
		return 0
	}
	if sectionID := uint16(session.liveSectionID.Load()); sectionID != 0 {
		return sectionID
	}
	if session.mu.TryLock() {
		sectionID := session.Profile.SectionID
		session.mu.Unlock()
		return sectionID
	}
	return 0
}

func (session *connectionSession) routingKinIndex() uint32 {
	if session == nil {
		return 0
	}
	if kinIndex := session.liveKinIndex.Load(); kinIndex != 0 {
		return kinIndex
	}
	if session.mu.TryLock() {
		kinIndex := session.Profile.KinIndex
		session.mu.Unlock()
		return kinIndex
	}
	return 0
}

// routingRoleID is the lock-free selected-character projection. Role choice
// is intentionally not persisted, but lobby and friend lists need it to
// resolve role-scoped external equipment for other online players.
func (session *connectionSession) routingRoleID() byte {
	if session == nil {
		return 0
	}
	if roleID := byte(session.liveRoleID.Load()); roleID != 0 {
		return roleID
	}
	if session.mu.TryLock() {
		roleID := session.selectedRoleID()
		session.mu.Unlock()
		return roleID
	}
	return 0
}

// gameplayGameID is the per-stage identity embedded in QQT_DATA_PACKAGE.
// Adventure keeps CurrentGameID stable for the whole room match, while the
// native client requires a fresh wire identity after every NEXT_MAP. Older
// leases and competitive matches legitimately have no separate stage value.
func (session *connectionSession) gameplayGameID() uint32 {
	if session != nil && session.CurrentStageGameID != 0 {
		return session.CurrentStageGameID
	}
	if session == nil {
		return 0
	}
	return session.CurrentGameID
}

type BoundAddress struct {
	Name    string `json:"name"`
	Network string `json:"network"`
	Address string `json:"address"`
}

type logEvent struct {
	TCPDispatchTiming *tcpDispatchTimingReport     `json:"tcp_dispatch_timing,omitempty"`
	RequestTiming     *requestTimingReport         `json:"request_timing,omitempty"`
	WorkbookDelivery  *workbookDeliveryRejection   `json:"workbook_delivery,omitempty"`
	TransportTraffic  *transportTrafficReport      `json:"transport_traffic,omitempty"`
	UDPIngress        *udpIngressReport            `json:"udp_ingress,omitempty"`
	RoomPeerBandwidth *roomPeerBandwidthReport     `json:"room_peer_bandwidth,omitempty"`
	Time              time.Time                    `json:"time"`
	Level             string                       `json:"level"`
	Event             string                       `json:"event"`
	ConnectionID      string                       `json:"connection_id,omitempty"`
	AccountID         string                       `json:"account_id,omitempty"`
	TargetAccountID   string                       `json:"target_account_id,omitempty"`
	RoomID            string                       `json:"room_id,omitempty"`
	SessionRoomID     *uint16                      `json:"session_room_id,omitempty"`
	TargetRoomID      *uint16                      `json:"target_room_id,omitempty"`
	RejectReason      string                       `json:"reject_reason,omitempty"`
	AggregateScope    string                       `json:"aggregate_scope,omitempty"`
	GameID            uint32                       `json:"game_id,omitempty"`
	MapID             uint32                       `json:"map_id,omitempty"`
	MessageID         string                       `json:"message_id,omitempty"`
	MessageLength     int                          `json:"message_length,omitempty"`
	PayloadLength     int                          `json:"payload_length,omitempty"`
	OuterSequence     uint32                       `json:"outer_sequence,omitempty"`
	RouteSequence     uint16                       `json:"route_sequence,omitempty"`
	InnerSequence     uint16                       `json:"inner_sequence,omitempty"`
	Route             uint16                       `json:"route,omitempty"`
	SectionID         uint16                       `json:"section_id,omitempty"`
	Result            string                       `json:"result,omitempty"`
	ErrorContext      string                       `json:"error_context,omitempty"`
	Network           string                       `json:"network,omitempty"`
	LocalAddress      string                       `json:"local_address,omitempty"`
	RemoteAddress     string                       `json:"remote_address,omitempty"`
	QueuePackets      int                          `json:"queue_packets,omitempty"`
	QueueBytes        int                          `json:"queue_bytes,omitempty"`
	OldestPacketMS    int64                        `json:"oldest_packet_ms,omitempty"`
	TankTeamBindings  []competitiveTankTeamBinding `json:"tank_team_bindings,omitempty"`

	RoomPeerInput *roomPeerInputObservationReport `json:"room_peer_input,omitempty"`
}

func New(config Config) (*Server, error) {
	if config.ChatFilter == nil {
		config.ChatFilter = chatfilter.Default()
	}
	if err := config.validateMemoryWindowV2Catalogs(); err != nil {
		return nil, err
	}
	config.MemoryWindowV2ApprovedCatalogs = memoryWindowV2CloneApprovals(config.MemoryWindowV2ApprovedCatalogs)
	if err := config.validateIntegrity15Mode(); err != nil {
		return nil, err
	}
	registrationPolicy, err := registrationip.New(config.RegistrationIP)
	if err != nil {
		return nil, err
	}
	config.applyDiagnosticDefaults()
	if err := config.validateDiagnosticSettings(); err != nil {
		return nil, err
	}
	if err := config.validateTCPIngressSettings(); err != nil {
		return nil, err
	}
	if config.GMSettings == nil {
		var settingsErr error
		if strings.TrimSpace(config.GMSettingsPath) != "" {
			config.GMSettings, settingsErr = gmserver.LoadSettings(config.GMSettingsPath)
		} else {
			config.GMSettings = gmserver.NewSettingsStore("")
		}
		if settingsErr != nil {
			return nil, fmt.Errorf("load GM settings: %w", settingsErr)
		}
	}
	var (
		competitiveAIPolicy       battleengine.Policy
		competitiveAICloser       io.Closer
		competitiveAIBackend      string
		competitiveAIModelVariant string
	)
	defer func() {
		if competitiveAICloser != nil {
			_ = competitiveAICloser.Close()
		}
	}()
	if config.CompetitiveAI.Enabled {
		loaded, err := battleai.LoadDeploymentPolicy(battleai.DeploymentPolicyConfig{
			Backend:           config.CompetitiveAI.Backend,
			ModelPath:         config.CompetitiveAI.ModelPath,
			MetadataPath:      config.CompetitiveAI.MetadataPath,
			SharedLibraryPath: config.CompetitiveAI.SharedLibraryPath,
			IntraOpThreads:    config.CompetitiveAI.IntraOpThreads,
			InterOpThreads:    config.CompetitiveAI.InterOpThreads,
			NativePolicyConfig: battleai.NativePolicyConfig{
				DangerHorizonMS: 3_500,
				DecisionMS:      config.CompetitiveAI.TickMS,
				EnableSearch:    config.CompetitiveAI.SearchEnabled,
				Search: battleengine.SearchConfig{
					TopK: 4, HorizonMS: battleengine.NativeBombFuseMS + 200, DangerHorizonMS: 3_500,
					PriorWeight: 0.35, EliminationValue: 100, TrapValue: 12,
				},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("load competitive AI policy: %w", err)
		}
		competitiveAIPolicy = loaded.Policy
		competitiveAICloser = loaded.Closer
		competitiveAIBackend = loaded.Backend
		competitiveAIModelVariant = loaded.Contract.ModelVariant
	}
	resources, err := loadServerStaticResources(config)
	if err != nil {
		return nil, err
	}
	catalog := resources.mapCatalog
	adventureRules := resources.adventureRules
	roleRules := resources.roleRules
	equipmentCatalog := resources.equipmentCatalog
	forgeCatalog := resources.forgeCatalog
	combineCatalog := resources.combineCatalog
	shopCatalog := resources.shopCatalog
	itemEntries := resources.itemEntries
	directoryHallPayload := resources.directoryHallPayload
	gameSectionID := resources.gameSectionID
	playerRuntime, err := loadServerPlayerRuntime(config, resources)
	if err != nil {
		return nil, err
	}
	playerStore, playerService := playerRuntime.store, playerRuntime.service
	if playerStore != nil {
		if err := playerStore.RecoverMatchTasks(context.Background()); err != nil {
			playerStore.Close()
			return nil, fmt.Errorf("recover match tasks: %w", err)
		}
		// Public lobby projection reads must not occupy the single connection
		// used by account authentication, balances and durable mutations.
		if err := playerStore.EnableLobbyReadPool(context.Background(), localLobbyReadPoolSize); err != nil {
			playerStore.Close()
			return nil, fmt.Errorf("prepare lobby read pool: %w", err)
		}
	}
	if catalog != nil {
		if _, ok := catalog.Map(contests.DamageMapID); ok {
			if err := catalog.AddAdventureStageVariant(contests.DamageClientMapID, contests.DamageMapID); err != nil {
				if playerStore != nil {
					playerStore.Close()
				}
				return nil, err
			}
		}
	}
	var sessionPath string
	var captureWriter *capture.Writer
	if config.CapturePackets {
		timestamp := time.Now().UTC().Format("20060102-150405.000000000")
		sessionPath = filepath.Join(config.CaptureRoot, "session-"+timestamp)
		if err := os.MkdirAll(sessionPath, 0o755); err != nil {
			if playerStore != nil {
				playerStore.Close()
			}
			return nil, fmt.Errorf("create capture session: %w", err)
		}
		captureWriter, err = capture.OpenLimited(filepath.Join(sessionPath, "capture.jsonl"), int64(config.CaptureMaxMB)<<20)
		if err != nil {
			if playerStore != nil {
				playerStore.Close()
			}
			return nil, err
		}
	}
	if playerStore != nil {
		playerStore.SetCompetitiveDailyExperienceLimit(func() uint32 {
			return config.GMSettings.Snapshot().CompetitiveDailyExperienceLimit()
		})
	}
	server := &Server{
		config: config, capture: captureWriter, logWriter: os.Stdout, sessionPath: sessionPath,
		serverLifecycle:     newServerLifecycle(),
		authenticationState: newAuthenticationState(),
		mapCatalog:          catalog, adventureRules: adventureRules, roleRules: roleRules,
		equipmentCatalog: equipmentCatalog, forgeCatalog: forgeCatalog, combineCatalog: combineCatalog, itemKindsByID: resources.itemKindsByID, itemEffectCatalog: resources.itemEffectCatalog, breakEggCatalog: resources.breakEggCatalog, shopCatalog: shopCatalog, taskCatalog: resources.taskCatalog, playerStore: playerStore, playerService: playerService,
		petCardsByItem: resources.petCardsByItem, petSkillBooksByItem: resources.petSkillBooksByItem,
		petCardItemByType: resources.petCardItemByType, petInnateSkillsByType: resources.petInnateSkillsByType,
		petSkillItemByID: resources.petSkillItemByID,
		petFoodsByItem:   resources.petFoodsByItem, petExperienceTable: resources.petExperienceTable,
		battles:               make(map[uint32]*match.AdventureBattle),
		competitiveBattles:    make(map[uint32]*match.CompetitiveBattle),
		competitiveAIPolicy:   competitiveAIPolicy,
		competitiveAIRuntime:  make(map[uint32]*liveCompetitiveAIRuntime),
		world:                 application.NewWorld(),
		registrationIPs:       registrationIPState{policy: registrationPolicy},
		liveSessions:          make(map[net.Conn]*connectionSession),
		roomPeerUDPEndpoints:  make(map[roomPeerUDPKey]roomPeerUDPEndpoint),
		roomPeerUDPPresence:   make(map[uint32]roomPeerUDPEndpoint),
		roomPeerUDPSequences:  make(map[uint32]*roomPeerUDPSequence),
		roomPeerUDPSendMu:     make(map[uint32]*sync.Mutex),
		roomPeerRelayStats:    make(map[roomPeerRelayDiagnosticKey]roomPeerRelayDiagnostic),
		virtualRoomPeerSeq:    make(map[uint32]uint32),
		virtualRoomPeerSendMu: make(map[uint32]*sync.Mutex),
		directoryHallPayload:  directoryHallPayload,
		gameSectionID:         gameSectionID,
	}
	// Every real server requires the encrypted adventure adapter; only narrow
	server.itemNamesByID = itemRegistryNames(itemEntries)
	// manually constructed unit-test Servers keep a nil security registry.
	server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	if server.config.ClientCompatibility.MinimumLauncherVersion < launchercompat.CurrentVersion {
		server.config.ClientCompatibility.MinimumLauncherVersion = launchercompat.CurrentVersion
	}
	if err := server.loadIPBans(); err != nil {
		if captureWriter != nil {
			captureWriter.Close()
		}
		if playerStore != nil {
			playerStore.Close()
		}
		return nil, err
	}
	if err := server.initSecurityObservations(); err != nil {
		if captureWriter != nil {
			_ = captureWriter.Close()
		}
		if playerStore != nil {
			_ = playerStore.Close()
		}
		return nil, err
	}
	securityReady := false
	defer func() {
		if !securityReady {
			_ = server.securityRecorder.Close()
		}
	}()
	if config.GMHTTPAddress != "" {
		gm, gmErr := gmserver.New(playerStore, itemEntries, equipmentCatalog, config.ClientRoot, config.playerProfileForUIN,
			gmserver.WithCredentials(config.GMCredentials), gmserver.WithItemImageAliases(config.ItemImageAliasesPath),
			gmserver.WithAccountOnlineCheck(server.accountOnlineForGM), gmserver.WithOnlineUsers(server.onlineUsersForGM),
			gmserver.WithBroadcast(server.broadcastGlobalNotification),
			gmserver.WithPlayerService(playerService), gmserver.WithSettings(config.GMSettings),
			gmserver.WithChatFilter(config.ChatFilter),
			gmserver.WithActivityContentRoot(filepath.Join(filepath.Dir(config.DatabasePath), "activity-content")),
			gmserver.WithProfileReload(server.gmProfileEditedReload),
			gmserver.WithSecurityObservations(server.querySecurityObservations),
			gmserver.WithCollectionResetBoundary(server.gmCollectionReset),
			gmserver.WithBanEnforcement(server.gmAccountBanned, server.gmIPBanChanged))
		if gmErr != nil {
			_ = server.securityRecorder.Close()
			if captureWriter != nil {
				captureWriter.Close()
			}
			if playerStore != nil {
				playerStore.Close()
			}
			return nil, gmErr
		}
		// GM previews are optional administration data, not a prerequisite for
		// directory/game listeners. A full eager validation walks thousands of
		// small client files and used to consume the launcher's whole readiness
		// window on slow VM disks. Explicit aliases are validated while loading;
		// every remaining image is decoded lazily by the HTTP handler and falls
		// back to a placeholder on failure. Keep that work off the core startup
		// path so server_ready reflects network/database readiness only.
		for _, warning := range gm.ItemImageWarnings() {
			server.log(logEvent{Level: "warn", Event: "gm_item_image_alias_skipped", ErrorContext: warning})
		}
		server.activityContent = gm.ActivityContent()
		if playerStore != nil {
			playerStore.SetContentPetPrice(server.activityContent.SalePrice)
		}
		if equipmentCatalog != nil {
			equipmentCatalog.SetExtension(server.activityContent.Equipment)
		}
		server.gmHandler = gm.Handler()
	}
	if config.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(config.LogFile), 0o755); err != nil {
			if captureWriter != nil {
				captureWriter.Close()
			}
			if playerStore != nil {
				playerStore.Close()
			}
			return nil, fmt.Errorf("create log directory: %w", err)
		}
		server.logFile, err = openRotatingLogFile(config.LogFile, int64(config.LogFileMaxMB)<<20, config.LogFileBackups)
		if err != nil {
			if captureWriter != nil {
				captureWriter.Close()
			}
			if playerStore != nil {
				playerStore.Close()
			}
			return nil, fmt.Errorf("open log file: %w", err)
		}
		server.logWriter = server.logFile
	}
	server.competitiveAICloser = competitiveAICloser
	competitiveAICloser = nil
	if config.CompetitiveAI.Enabled {
		server.log(logEvent{
			Level:        "info",
			Event:        "competitive_ai_backend_loaded",
			Result:       competitiveAIBackend,
			ErrorContext: competitiveAIModelVariant,
		})
	}
	server.initNativeDataHooks() // cold init only after all required setup succeeded
	securityReady = true
	return server, nil
}

func (server *Server) SessionPath() string { return server.sessionPath }

func (server *Server) Addresses() []BoundAddress {
	server.mu.Lock()
	defer server.mu.Unlock()
	return append([]BoundAddress(nil), server.addresses...)
}

func (server *Server) Start(ctx context.Context) error {
	server.mu.Lock()
	if server.started {
		server.mu.Unlock()
		return fmt.Errorf("server already started")
	}
	if server.closed {
		server.mu.Unlock()
		return fmt.Errorf("server already closed")
	}
	// A canceled start must not mutate persisted contest state or bind any
	// listener. Returning before the lifecycle is touched keeps the instance
	// reusable by a caller that retries with a live context.
	if err := ctx.Err(); err != nil {
		server.mu.Unlock()
		return fmt.Errorf("start: %w", err)
	}
	server.started = true
	if server.config.MobileSpectator != nil {
		if err := server.startMobileSpectator(ctx); err != nil {
			server.mu.Unlock()
			_ = server.Close()
			return err
		}
	}
	// Bind every game/admin listener before committing contest interruption.
	// A launch that fails here must leave contests owned by another live
	// instance untouched. Serving is deferred until the cleanup commits, so no
	// game or GM request is accepted against pre-cleanup state.
	type serveFunc func()
	var pendingServes []serveFunc
	for _, listenerConfig := range server.config.Listeners {
		config := listenerConfig
		switch config.Network {
		case "tcp":
			listener, err := net.Listen("tcp", config.Address)
			if err != nil {
				server.mu.Unlock()
				_ = server.Close()
				return fmt.Errorf("listen %s/%s: %w", config.Network, config.Address, err)
			}
			server.closers = append(server.closers, listener)
			server.addresses = append(server.addresses, BoundAddress{Name: config.Name, Network: config.Network, Address: listener.Addr().String()})
			pendingServes = append(pendingServes, func() {
				server.wg.Add(1)
				go server.serveTCP(ctx, listener, config)
			})
		case "udp":
			address, err := net.ResolveUDPAddr("udp", config.Address)
			if err != nil {
				server.mu.Unlock()
				_ = server.Close()
				return fmt.Errorf("resolve UDP %s: %w", config.Address, err)
			}
			connection, err := net.ListenUDP("udp", address)
			if err != nil {
				server.mu.Unlock()
				_ = server.Close()
				return fmt.Errorf("listen udp/%s: %w", config.Address, err)
			}
			// The room relay has one receive loop per listener. A larger kernel
			// backlog absorbs short bursts while other rooms are being routed.
			// Buffer tuning is best-effort because hosts may cap socket sizes.
			if err := connection.SetReadBuffer(4 << 20); err != nil {
				server.log(logEvent{Level: "warn", Event: "udp_read_buffer_tuning_failed", Result: config.Name, ErrorContext: err.Error()})
			}
			if err := connection.SetWriteBuffer(4 << 20); err != nil {
				server.log(logEvent{Level: "warn", Event: "udp_write_buffer_tuning_failed", Result: config.Name, ErrorContext: err.Error()})
			}
			server.closers = append(server.closers, connection)
			server.addresses = append(server.addresses, BoundAddress{Name: config.Name, Network: config.Network, Address: connection.LocalAddr().String()})
			pendingServes = append(pendingServes, func() {
				server.wg.Add(1)
				go server.serveUDP(ctx, connection, config)
			})
		}
	}
	if server.gmHandler != nil {
		listener, err := net.Listen("tcp", server.config.GMHTTPAddress)
		if err != nil {
			server.mu.Unlock()
			_ = server.Close()
			return fmt.Errorf("listen GM HTTP/%s: %w", server.config.GMHTTPAddress, err)
		}
		httpServer := &http.Server{
			Handler: server.requestLimitHTTP(server.gmHandler), ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
			MaxHeaderBytes: 16 << 10,
		}
		server.gmHTTPServer = httpServer
		server.closers = append(server.closers, listener)
		server.addresses = append(server.addresses, BoundAddress{Name: "gm-http", Network: "http", Address: listener.Addr().String()})
		pendingServes = append(pendingServes, func() {
			server.wg.Add(1)
			go func() {
				defer server.wg.Done()
				if err := httpServer.Serve(server.limitedHTTPListenerFor(listener, httpListenerGM)); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
					server.recordError(fmt.Errorf("serve GM HTTP: %w", err))
				}
			}()
		})
	}
	if err := server.startActivityContentHTTP(ctx); err != nil {
		server.mu.Unlock()
		_ = server.Close()
		return fmt.Errorf("listen activity content: %w", err)
	}
	// Commit the restart cleanup only after every possibly failing bind has
	// succeeded, and still before game/admin serving begins. A cancellation
	// observed here aborts without touching contest rows. InterruptContests
	// runs one SQLite transaction that rolls back on cancellation or error, so
	// passing ctx cannot leave a half-applied cleanup; an error still fails
	// the start closed instead of accepting clients.
	if server.playerStore != nil {
		if err := ctx.Err(); err != nil {
			server.mu.Unlock()
			_ = server.Close()
			return fmt.Errorf("start: %w", err)
		}
		if interruptErr := server.playerStore.InterruptContests(ctx, time.Now()); interruptErr != nil {
			server.mu.Unlock()
			_ = server.Close()
			return fmt.Errorf("interrupt contests: %w", interruptErr)
		}
	}
	for _, startServe := range pendingServes {
		startServe()
	}
	startChatIdleRewards := server.playerStore != nil
	if startChatIdleRewards {
		server.wg.Add(3)
	}
	startAdventureMarriageRewards := server.playerStore != nil && server.playerService != nil
	if startAdventureMarriageRewards {
		server.wg.Add(2)
	}
	if server.adventureSecurity != nil {
		server.wg.Add(1)
		go server.runAdventureSecurityCleanup(ctx)
	}
	if !server.config.DisableRoomLobbyLazyUpdates {
		server.wg.Add(1)
		go server.runRoomLobbyCache(ctx)
	}
	if !server.config.RegistrationIP.Disabled && server.config.RegistrationIP.RulesPath != "" {
		server.wg.Add(1)
		go server.runRegistrationIPReload(ctx)
	}
	server.mu.Unlock()
	if startChatIdleRewards {
		go server.runChatIdleRewards(ctx)
		go server.runPetCare(ctx)
		// Bounded auxiliary-history retention shares the player store with the
		// loops above but never runs inside their ticks.
		go server.runAuxiliaryHistoryMaintenance(ctx)
	}
	if startAdventureMarriageRewards {
		go server.runAdventureMarriageRewards(ctx)
		go server.runMatchTaskOutbox(ctx)
	}
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-server.closeDone:
		}
	}()
	for _, address := range server.addresses {
		server.log(logEvent{Level: "info", Event: "listener_started", Result: address.Name, Network: address.Network, LocalAddress: address.Address})
	}
	server.startContestReplayRetention(ctx)
	server.startActivityCleanup()
	if server.config.EnableGameplayCompatibilityMode {
		server.log(logEvent{Level: "info", Event: "gameplay_compatibility_mode_enabled", Result: "native_behavior_checks_and_automatic_penalties_paused_transport_and_accounting_preserved"})
	}
	petSeconds := server.config.PetExperienceSeconds
	if petSeconds == 0 {
		petSeconds = 10
	}
	server.log(logEvent{Level: "info", Event: "workorder_rules_loaded", Result: fmt.Sprintf("competitive_xp_min_ms=%d competitive_short_xp=0 legacy_currency_min_seconds=%d pet_xp_seconds=%d pet_thresholds=%v hunger_seconds=20 mood_seconds=40", competitiveMinimumExperienceMS, server.config.DailyPointRules.MinimumRoundSeconds, petSeconds, server.petExperienceTable)})
	return nil
}

func (server *Server) Wait() error {
	server.wg.Wait()
	server.closeAdventureSecurity()
	closeErr := server.Close()
	server.mu.Lock()
	waitErr := server.firstErr
	server.mu.Unlock()
	if waitErr != nil {
		return waitErr
	}
	return closeErr
}

func (server *Server) Close() error {
	server.closeOnce.Do(func() {
		server.mu.Lock()
		server.closed = true
		server.mu.Unlock()
		server.closeErr = server.closeResources()
		close(server.closeDone)
	})
	<-server.closeDone
	return server.closeErr
}

func (server *Server) closeResources() error {
	var first error
	if server.mobileSpectator != nil {
		if err := server.mobileSpectator.close(); err != nil {
			first = err
		}
	}
	// GM handlers share the player store with match settlement. Stop accepting
	// administrative work and drain active requests before persistence closes.
	if server.gmHTTPServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := server.gmHTTPServer.Shutdown(ctx)
		cancel()
		if err != nil {
			if closeErr := server.gmHTTPServer.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) && first == nil {
				first = closeErr
			}
			if first == nil {
				first = fmt.Errorf("shutdown GM HTTP server: %w", err)
			}
		}
	}
	// Stop accepting room mutations and drain every accepted command before
	// closing the stores and capture writer those commands may still use. This
	// wait deliberately happens without server.mu: command error reporting also
	// uses that mutex, and holding it here would recreate a shutdown deadlock.
	server.roomReadyTimeouts.close()
	server.competitiveCompletionWG.Wait()
	server.roomLobbyPushes.close()
	server.roomLobbyCache.close()
	server.roomActors.close()
	if server.done != nil {
		close(server.done)
	}
	for _, closer := range server.closers {
		if err := closer.Close(); err != nil && !errors.Is(err, net.ErrClosed) && first == nil {
			first = err
		}
	}
	// Listener closure prevents new handlers; close the accepted sockets too so
	// blocked reads cannot keep shutdown alive until their normal idle deadline.
	server.liveMu.RLock()
	connections := make([]net.Conn, 0, len(server.liveSessions))
	for connection := range server.liveSessions {
		connections = append(connections, connection)
	}
	for connection := range server.tcpSenders {
		if _, registered := server.liveSessions[connection]; !registered {
			connections = append(connections, connection)
		}
	}
	server.liveMu.RUnlock()
	for _, connection := range connections {
		server.stopTCP(connection)
	}
	if server.competitiveAICloser != nil {
		if err := server.competitiveAICloser.Close(); err != nil && first == nil {
			first = err
		}
	}
	// Capture, logging and persistence are effects consumed by request and timer
	// goroutines. Keep them open until every producer has observed shutdown and
	// completed its connection-departure cleanup.
	server.wg.Wait()
	if server.nativeDataHooks != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := server.nativeDataHooks.Close(ctx)
		cancel()
		if errors.Is(err, ErrNativeHookRecoveryPending) {
			if first == nil {
				first = err
			}
			server.log(logEvent{Level: "error", Event: "native_server_witness_recovery_pending", ErrorContext: err.Error()})
		} else if err != nil {
			if first == nil {
				first = err
			}
			server.log(logEvent{Level: "warn", Event: "native_server_witness_drain_pending", ErrorContext: err.Error()})
			go server.nativeDataHooks.Close(context.Background())
		}
	}
	if err := server.securityRecorder.Close(); err != nil && first == nil {
		first = err
	}
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 3*time.Second)
	if err := server.drainAdventureMarriageRewards(drainCtx); err != nil {
		server.log(logEvent{Level: "warn", Event: "adventure_marriage_drain_failed", ErrorContext: err.Error()})
		if first == nil {
			first = err
		}
	}
	drainCancel()
	if server.capture != nil {
		if err := server.capture.Close(); err != nil && first == nil {
			first = err
		}
	}
	if server.logFile != nil {
		if err := server.logFile.Close(); err != nil && first == nil {
			first = err
		}
	}
	if server.playerStore != nil {
		if err := server.playerStore.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (server *Server) serveTCP(ctx context.Context, listener net.Listener, config ListenerConfig) {
	defer server.wg.Done()
	var retryDelay time.Duration
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Temporary() {
				if retryDelay == 0 {
					retryDelay = 5 * time.Millisecond
				} else {
					retryDelay = min(2*retryDelay, time.Second)
				}
				if retryDelay == 5*time.Millisecond || retryDelay == time.Second {
					server.log(logEvent{Level: "warn", Event: "tcp_accept_retry", Result: config.Name, ErrorContext: err.Error(), Network: "tcp"})
				}
				timer := time.NewTimer(retryDelay)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return
				case <-server.done:
					timer.Stop()
					return
				}
				continue
			}
			server.recordError(fmt.Errorf("accept %s: %w", config.Name, err))
			return
		}
		retryDelay = 0
		// Bound unauthenticated handshakes and new-socket rate per source
		// before any session, buffer or handler goroutine is allocated.
		releaseAdmission, admitted := server.admitUnauthenticatedConnection(connection.RemoteAddr().String())
		if !admitted {
			_ = connection.Close()
			continue
		}
		if !server.tcpIngress.acquire(server.config.tcpMaxConnections()) {
			_ = connection.Close()
			releaseAdmission()
			if total, emit := server.tcpIngress.reject(time.Now()); emit {
				server.log(logEvent{Level: "warn", Event: "tcp_connection_limit", Result: fmt.Sprintf("max_%d_rejected_total_%d", server.config.tcpMaxConnections(), total), Network: "tcp"})
			}
			continue
		}
		id := fmt.Sprintf("tcp-%08d", server.connection.Add(1))
		server.wg.Add(1)
		go func() {
			defer server.wg.Done()
			defer server.tcpIngress.release()
			server.handleTCP(ctx, connection, config, id, releaseAdmission)
		}()
	}
}

func (server *Server) handleTCP(ctx context.Context, connection net.Conn, config ListenerConfig, id string, releaseAdmission func()) {
	// The admission slot is returned on every exit path, including the IP-ban
	// and registration refusals below. The release closure is idempotent, so a
	// later session-scoped release cannot double-count.
	if releaseAdmission != nil {
		defer releaseAdmission()
	}
	registered := false
	defer func() {
		if !registered {
			_ = connection.Close()
		}
	}()
	local, remote := connection.LocalAddr().String(), connection.RemoteAddr().String()
	if server.ipBanActive(remote, time.Now()) {
		server.logQQT4TCPIngressEvent(qqt4TCPIPBanDiagnostic, false, logEvent{Level: "warn", Event: "connection_ip_ban_rejected", ConnectionID: id, RemoteAddress: remote})
		return
	}
	session := &connectionSession{Profile: server.config.seedPlayerProfile(), done: make(chan struct{}), transportDone: make(chan struct{}), cleanupDone: make(chan struct{}), releaseAuthAdmission: releaseAdmission}
	defer func() {
		// A socket that never proved an account identity returns its handshake
		// slot here whether it was closed by policy or by the client.
		server.releaseSessionAdmission(session)
	}()
	defer close(session.cleanupDone)
	if !server.registerLiveSession(session, connection, id, local, remote) {
		return
	}
	registered = true
	defer server.unregisterLiveSession(connection)
	server.logQQT4TCPIngressEvent(qqt4TCPOpenDiagnostic, false, logEvent{Level: "info", Event: "connection_opened", ConnectionID: id, Network: "tcp", LocalAddress: local, RemoteAddress: remote, Result: config.Name})
	identifiedOnClose := false
	defer func() {
		server.logQQT4TCPIngressEvent(qqt4TCPCloseDiagnostic, identifiedOnClose, logEvent{Level: "info", Event: "connection_closed", ConnectionID: id, Network: "tcp", LocalAddress: local, RemoteAddress: remote, Result: config.Name})
	}()
	if config.Response.OnConnectHex != "" {
		response, _ := hex.DecodeString(config.Response.OnConnectHex)
		if server.takeResponse(config) && !server.writeTCP(connection, id, local, remote, response, "on_connect") {
			return
		}
	}
	buffer := make([]byte, server.config.MaxPacketSize)
	var pending []byte
	idleProbeConfigured := false
	// Bound a silent first packet too. After a complete packet, normal idle
	// time resumes; each subsequent partial frame starts its own fixed budget.
	frameStartedAt := time.Now()
	defer func() {
		identifiedOnClose = qqt4TCPHasIdentifiedSession(session) // Capture before departure clears live identity.
		server.stopTCP(connection)
		close(session.done)
		var departureWork departureWork
		depart := func() error {
			session.mu.Lock()
			defer session.mu.Unlock()
			session.departureWork = &departureWork
			defer func() { session.departureWork = nil }()
			server.handleConnectionDeparture(session, id)
			return nil
		}
		roomID := uint16(session.liveRoomID.Load())
		var departureErr error
		if roomID != 0 {
			departureErr = runRoomActor(server, roomID, "tcp-connection-departure", depart)
		} else {
			departureErr = depart()
		}
		if errors.Is(departureErr, errRoomActorShutdown) {
			// A rejected command can observe shutdown while an older accepted
			// command is still draining. Wait for all executors before completing
			// local/profile cleanup outside the permanently closed mailbox.
			server.roomActors.wait()
			departureErr = depart()
		}
		departureWork.drain()
		if departureErr != nil {
			server.log(logEvent{Level: "error", Event: "room_actor_command_failed", ConnectionID: id, RoomID: fmt.Sprint(roomID), Result: "tcp_connection_departure", ErrorContext: departureErr.Error()})
		}
	}()
	for {
		if session.moderationKicked.Load() || server.ipBanActive(remote, time.Now()) {
			return
		}
		if err := connection.SetReadDeadline(tcpFrameReadDeadline(time.Now(), frameStartedAt, server.config.idleTimeout(), server.config.tcpFrameTimeout())); err != nil {
			server.logQQT4TCPIngressEvent(qqt4TCPDeadlineDiagnostic, qqt4TCPHasIdentifiedSession(session), logEvent{Level: "error", Event: "set_deadline_failed", ConnectionID: id, ErrorContext: err.Error()})
			return
		}
		n, err := connection.Read(buffer)
		if n > 0 {
			receivedAt := time.Now()
			data := append([]byte(nil), buffer[:n]...)
			if config.Response.dynamicQQTSession() {
				if frameStartedAt.IsZero() {
					frameStartedAt = receivedAt
				}
				pending = append(pending, data...)
				for len(pending) >= 4 {
					declared := int(binary.BigEndian.Uint32(pending[:4]))
					if declared < 4 || declared > server.config.MaxPacketSize {
						server.logQQT4TCPIngressEvent(qqt4TCPFrameDiagnostic, qqt4TCPHasIdentifiedSession(session), logEvent{Level: "warn", Event: "tcp_frame_rejected", ConnectionID: id, MessageLength: declared, Result: config.Name, ErrorContext: "declared length is outside 4..max_packet_bytes", Network: "tcp", LocalAddress: local, RemoteAddress: remote})
						return
					}
					if len(pending) < declared {
						break
					}
					frame := append([]byte(nil), pending[:declared]...)
					pending = pending[declared:]
					frameStartedAt = time.Time{}
					// Shop proofs are checked before continuation in handleTCPMessageReceived.
					keepConnection := server.handleTCPMessageReceived(connection, config, session, id, local, remote, frame, receivedAt)
					if !keepConnection {
						return
					}
				}
				// Only a completed frame clears the clock. A new trailing frame
				// gets its read budget when dispatch gives control back to the
				// reader. More bytes of the same partial frame never renew it.
				if len(pending) != 0 && frameStartedAt.IsZero() {
					frameStartedAt = time.Now()
				}
				if len(pending) > server.config.MaxPacketSize {
					server.logQQT4TCPIngressEvent(qqt4TCPFrameDiagnostic, qqt4TCPHasIdentifiedSession(session), logEvent{Level: "warn", Event: "tcp_frame_rejected", ConnectionID: id, MessageLength: len(pending), Result: config.Name, ErrorContext: "buffered partial frame exceeds max_packet_bytes", Network: "tcp", LocalAddress: local, RemoteAddress: remote})
					return
				}
			} else {
				frameStartedAt = time.Time{}
				// Shop proofs are checked before continuation in handleTCPMessageReceived.
				keepConnection := server.handleTCPMessageReceived(connection, config, session, id, local, remote, data, receivedAt)
				if !keepConnection {
					return
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			if errors.Is(err, os.ErrDeadlineExceeded) {
				// A local read deadline says the application has been quiet.
				// For an authenticated owner between frames, arm transport
				// probes and wait for traffic or a terminal socket error.
				if frameStartedAt.IsZero() && primaryAuthenticated(session) &&
					!session.transportClosed.Load() && !session.moderationKicked.Load() {
					if !idleProbeConfigured {
						probeErr := enableTCPIdleProbe(connection)
						idleProbeConfigured = probeErr == nil
						event := logEvent{Level: "info", Event: "connection_idle_probe_started", ConnectionID: id,
							AccountID: fmt.Sprint(session.liveUIN.Load()), Result: config.Name, Network: "tcp"}
						if probeErr != nil {
							event.Level = "warn"
							event.Event = "connection_idle_probe_setup_failed"
							event.ErrorContext = probeErr.Error()
						}
						server.log(event)
					}
					continue
				}
				event := "connection_idle_timeout"
				kind := qqt4TCPIdleDiagnostic
				if !frameStartedAt.IsZero() && !time.Now().Before(frameStartedAt.Add(server.config.tcpFrameTimeout())) {
					event = "tcp_frame_read_timeout"
					kind = qqt4TCPFrameTimeoutDiagnostic
				}
				server.logQQT4TCPIngressEvent(kind, qqt4TCPHasIdentifiedSession(session), logEvent{Level: "info", Event: event, ConnectionID: id, Result: config.Name, Network: "tcp"})
				return
			}
			server.logQQT4TCPIngressEvent(qqt4TCPReadDiagnostic, qqt4TCPHasIdentifiedSession(session), logEvent{Level: "error", Event: "tcp_read_failed", ConnectionID: id, ErrorContext: err.Error()})
			return
		}
	}
}

func (server *Server) handleTCPMessage(connection net.Conn, config ListenerConfig, session *connectionSession, id, local, remote string, data []byte) bool {
	return server.handleTCPMessageReceived(connection, config, session, id, local, remote, data, time.Now())
}

func (server *Server) handleTCPMessageReceived(connection net.Conn, config ListenerConfig, session *connectionSession, id, local, remote string, data []byte, receivedAt time.Time) bool {
	startedAt := time.Now()
	// Charge the connection's layered budget before packet capture, decoding
	// or any database work. A denied frame is dropped; only a continuous
	// stream of denials closes the connection.
	if allowed, closeConnection := server.admitTCPIngressFrame(session, remote, data); !allowed {
		return !closeConnection
	}
	// Separate, ticket-authenticated, bounded image channel. Never pass image
	// bytes or bearer tickets to the legacy game decoder or packet capture.
	if len(data) >= 8 && string(data[4:8]) == "QSV1" {
		return server.handleSpectatorScreenFrame(connection, remote, data)
	}
	if accountauth.IsProtocolFrame(data) {
		session.mu.Lock()
		server.applyPendingSessionProfile(session)
		session.applyPendingProjections()
		keepConnection := server.handleAccountAuthMessage(connection, session, id, local, remote, data)
		session.mu.Unlock()
		return keepConnection
	}
	if config.Response.shopEnabled() {
		var shopErr error
		data, shopErr = server.authenticateShopRequest(session, data)
		if shopErr != nil {
			server.log(logEvent{Level: "warn", Event: "shop_proof_rejected", ConnectionID: id, Result: "rejected", ErrorContext: shopErr.Error()})
			return false
		}
	} else if config.Response.QQTLoginSuccess {
		var signatureErr error
		data, signatureErr = server.authenticateSignedAccountRequest(session, data)
		if signatureErr != nil {
			server.log(logEvent{Level: "warn", Event: "signed_account_request_rejected", ConnectionID: id, Result: "rejected", ErrorContext: signatureErr.Error()})
			return false
		}
	}
	server.prepareSessionContinuation(config, session, id, data)
	timing := tcpDispatchTimingSample{readCompleted: receivedAt, started: startedAt}
	defer timing.finish(server, session, id, data)
	if config.Response.QQTLoginSuccess && !config.Response.shopEnabled() {
		if request, err := game.DecodeLocalLoginRequest(data); err == nil {
			timing.noteCommand(game.LoginCommand)
			// A departing owner may need this incoming session's mutex while
			// cancelling a continuation. Never wait for it under session.mu or
			// inside a room actor, and keep competing logins in account order.
			slot := server.districtLoginSlot(request.UIN)
			select {
			case slot <- struct{}{}:
				defer func() { <-slot }()
			case <-session.transportDone:
				return false
			case <-server.done:
				return false
			}
			if !server.prepareDistrictLoginTakeover(session, id, remote, request) {
				return false
			}
		}
	}
	defer func() {
		session.mu.Lock()
		server.rememberAuthenticatedSession(session, remote)
		session.mu.Unlock()
	}()
	server.capturePacket(id, "client_to_server", "tcp", local, remote, data)
	if server.config.LogLevel == "debug" {
		received := logEvent{Level: "debug", Event: "message_received", ConnectionID: id, MessageLength: len(data), Result: "observed", Network: "tcp", LocalAddress: local, RemoteAddress: remote}
		if inspection, inspectErr := game.InspectLocalPacket(data); inspectErr == nil {
			received.MessageID = fmt.Sprintf("0x%04X", inspection.Command)
		}
		server.log(received)
	}
	if game.LooksLikeRoomFastPacket(data) {
		type fastResult struct {
			keepConnection bool
			afterUnlock    func()
		}
		dispatch := func() (fastResult, error) {
			timing.executorEntered = time.Now()
			session.mu.Lock()
			timing.sessionAcquired = time.Now()
			defer session.mu.Unlock()
			defer func() { timing.sessionReleased = time.Now() }()
			server.applyPendingSessionProfile(session)
			session.applyPendingProjections()
			timing.handlerStarted = time.Now()
			keepConnection, afterUnlock := server.handleRoomFastPacketLocked(session, id, data)
			timing.handlerCompleted = time.Now()
			return fastResult{keepConnection: keepConnection, afterUnlock: afterUnlock}, nil
		}
		var dispatched fastResult
		var dispatchErr error
		timing.executorRequested = time.Now()
		if roomID := uint16(session.liveRoomID.Load()); roomID != 0 {
			timing.roomID = roomID
			timing.operation, timing.command = "room_fast", game.RoomFastTransferCommand
			dispatched, dispatchErr = callRoomActor(server, roomID, "tcp-room-fast", dispatch)
		} else {
			dispatched, dispatchErr = dispatch()
		}
		if dispatchErr != nil {
			server.log(logEvent{Level: "error", Event: "room_actor_command_failed", ConnectionID: id, RoomID: fmt.Sprint(session.liveRoomID.Load()), Result: "tcp_room_fast", ErrorContext: dispatchErr.Error()})
			return false
		}
		keepConnection, afterUnlock := dispatched.keepConnection, dispatched.afterUnlock
		if afterUnlock != nil {
			afterUnlock()
		}
		return keepConnection
	}
	// Only ordinary 32-byte-ST packets are usable as templates for later
	// server notifications. Saving a compact room event here would corrupt the
	// next role/team/chat notification generated for this client.
	session.notePacket(data)
	var departureWork departureWork
	dispatch := func() (tcpDispatchOutcome, error) {
		timing.executorEntered = time.Now()
		session.mu.Lock()
		timing.sessionAcquired = time.Now()
		defer session.mu.Unlock()
		defer func() { timing.sessionReleased = time.Now() }()
		server.applyPendingSessionProfile(session)
		session.applyPendingProjections()
		session.departureWork = &departureWork
		defer func() { session.departureWork = nil }()
		roomID, gameID := session.RoomID, session.CurrentGameID
		timing.handlerStarted = time.Now()
		outcome := server.dispatchTCPMessage(config, session, id, local, remote, data)
		timing.handlerCompleted = time.Now()
		if commit := outcome.adventureRoomSettlement; commit != nil && commit.Battle != nil {
			if registered, err := server.adventureBattle(gameID); err == nil && registered == commit.Battle {
				outcome.completionRoomID, outcome.completionGameID = roomID, gameID
			}
		}
		if commit := outcome.competitiveRoomSettlement; commit != nil && commit.Battle != nil && commit.Battle.GameID() == gameID {
			// Pin this completion before releasing the original actor/session.
			// Never recover its room from the producer after network delivery.
			captured := *commit
			captured.RoomID = roomID
			outcome.competitiveRoomSettlement = &captured
			outcome.completionRoomID, outcome.completionGameID = roomID, gameID
		}
		return outcome, nil
	}
	var outcome tcpDispatchOutcome
	var dispatchErr error
	if roomID, routed := server.roomActorRouteForTCP(session, data); routed {
		timing.roomID = roomID
		timing.executorRequested = time.Now()
		outcome, dispatchErr = callRoomActor(server, roomID, "tcp-room-message", dispatch)
	} else {
		timing.executorRequested = time.Now()
		outcome, dispatchErr = dispatch()
	}
	timing.noteResult(outcome.result)
	departureWork.drain()
	if dispatchErr != nil {
		server.log(logEvent{Level: "error", Event: "room_actor_command_failed", ConnectionID: id, RoomID: fmt.Sprint(session.liveRoomID.Load()), Result: "tcp_room_message", ErrorContext: dispatchErr.Error()})
		return false
	}
	if !outcome.keepConnection {
		return false
	}
	// List callbacks are synchronous and do not escape this read loop. Include
	// their database work separately from generating and sending the response.
	if outcome.postResponse != nil && (strings.HasPrefix(outcome.result, "qqt_room_list_") || strings.HasPrefix(outcome.result, "qqt_player_list_")) {
		postResponse := outcome.postResponse
		outcome.postResponse = func() {
			started := time.Now()
			defer func() { timing.postResponseDuration += time.Since(started) }()
			postResponse()
		}
	}
	if len(outcome.response) > 0 && outcome.result == "qqt_login_success" {
		copies := config.Response.QQTLoginSuccessCopies
		if copies == 0 {
			copies = 1
		}
		for copyIndex := 1; copyIndex <= copies; copyIndex++ {
			if !server.takeResponse(config) {
				break
			}
			copyResult := outcome.result
			if copies > 1 {
				copyResult = fmt.Sprintf("%s_copy_%d_of_%d", outcome.result, copyIndex, copies)
			}
			if !server.writeTCP(connection, id, local, remote, outcome.response, copyResult) {
				return false
			}
		}
		if len(outcome.followUp) != 0 && !server.writeTCP(connection, id, local, remote, outcome.followUp, outcome.followUpResult) {
			return false
		}
		for _, packet := range outcome.additionalFollowUps {
			if !server.writeTCP(connection, id, local, remote, packet.data, packet.result) {
				return false
			}
		}
		if outcome.postResponse != nil {
			outcome.postResponse()
		}
		return true
	}
	if outcome.requiresOrderedDelivery() {
		return server.deliverTCPSequence(tcpSequenceDelivery{
			completionRoomID: outcome.completionRoomID, completionGameID: outcome.completionGameID,
			connection: connection, config: config, session: session, connectionID: id,
			local: local, remote: remote, request: data,
			beforeResponse: outcome.beforeResponse, beforeResponseResult: outcome.beforeResponseResult,
			response: outcome.response, result: outcome.result, followUp: outcome.followUp, followUpResult: outcome.followUpResult,
			matchStart:          outcome.matchStart,
			additionalFollowUps: outcome.additionalFollowUps,
			startFollowUp:       outcome.startFollowUp, startFollowUpResult: outcome.startFollowUpResult, startFollowUpDelay: outcome.startFollowUpDelay,
			postResponse:  outcome.postResponse,
			afterFollowUp: outcome.afterFollowUp, afterStartFollowUp: outcome.afterStartFollowUp,
			completeAdventure: outcome.completeAdventureAfterSend, completeCompetitive: outcome.completeCompetitiveAfterSend,
			adventureSettlement: outcome.adventureSettlement, adventureRoomSettlement: outcome.adventureRoomSettlement,
			competitiveRoomSettlement: outcome.competitiveRoomSettlement, finalVictory: outcome.finalVictorySchedule,
		})
	}
	if len(outcome.response) == 0 {
		if outcome.postResponse != nil {
			outcome.postResponse()
		}
		return true
	}
	if !server.takeResponse(config) {
		return true
	}
	if !server.writeTCP(connection, id, local, remote, outcome.response, outcome.result) {
		return false
	}
	if outcome.postResponse != nil {
		outcome.postResponse()
	}
	if outcome.closeAfterResponse {
		server.log(logEvent{
			Level: "info", Event: "shop_auxiliary_response_complete", ConnectionID: id,
			Result: outcome.result, Network: "tcp", LocalAddress: local, RemoteAddress: remote,
		})
		return false
	}
	return true
}

const (
	// A challenge and its proof share one short-lived TCP exchange.
	accountAuthChallengeLifetime = 30 * time.Second
	// The legacy client authenticates before showing the district selector and
	// may remain there while the user decides where to enter. This grant is
	// host-bound and consumed by the first game login, so it can safely outlive
	// the challenge exchange without becoming a reusable login token.
	accountAuthGrantLifetime = 5 * time.Minute
	// District selection is an authenticated account state, but it is not an
	// online game-server session. Keep no profile, room or match snapshot here:
	// a player may remain on the selector for a long time and the selected game
	// server initializes fresh section state only when REQUEST_LOGIN arrives.
	accountAuthNavigationLifetime = 12 * time.Hour
	// A validated district-directory socket keeps the one-time login grant
	// alive while the player is choosing a district. When that socket closes,
	// the legacy client immediately opens its game socket; retain only a short
	// handoff window instead of turning the database verifier into a reusable
	// bearer credential.
)

func (server *Server) handleAccountAuthMessage(connection net.Conn, session *connectionSession, id, local, remote string, frame []byte) bool {
	message, err := accountauth.Unmarshal(frame)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "account_auth_frame_rejected", ConnectionID: id, Result: "invalid", ErrorContext: err.Error(), Network: "tcp", LocalAddress: local, RemoteAddress: remote})
		return false
	}
	writeResult := func(accepted bool, reason, nickname string, gender byte) bool {
		result := accountauth.Message{Type: accountauth.MessageResult, Accepted: accepted, Reason: reason, Nickname: nickname, Gender: gender}
		if accepted && session.authShopVersion == shopauth.Version {
			result.ShopAuthVersion = shopauth.Version
			result.ShopAuthServerTime = session.authShopTime
			result.ShopAuthTag = session.authShopTag
		}
		response, marshalErr := accountauth.Marshal(result)
		if marshalErr != nil {
			server.log(logEvent{Level: "error", Event: "account_auth_response_failed", ConnectionID: id, ErrorContext: marshalErr.Error()})
			return false
		}
		return server.writeTCP(connection, id, local, remote, response, "account_auth_result")
	}
	// Every credential-bearing message is charged to its source before any
	// database lookup, password derivation or per-message audit line. A claimed
	// UIN is not yet proof: a Hello flood must not reach the store or grow the
	// log. Rejections are aggregated, never one line per packet.
	switch message.Type {
	case accountauth.MessageHello, accountauth.MessageProof, accountauth.MessageRegister:
		if !server.allowLoginAttempt(remote) {
			server.logRequestLimitRejection(requestLimitClassLoginAttempts, "account_auth_source_budget")
			return writeResult(false, "登录尝试过于频繁，请稍后再试", "", 0)
		}
	}
	// Only budgeted attempts reach the per-message security audit.
	server.log(logEvent{Level: "info", Event: "account_auth_message", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), MessageID: fmt.Sprint(message.Type), MessageLength: len(frame), Result: "received", Network: "tcp", LocalAddress: local, RemoteAddress: remote})
	if message.Type == accountauth.MessageCompatibility {
		shopProbe := message.LauncherVersion&0x80000000 != 0
		message.LauncherVersion &^= 0x80000000
		accepted, reason := server.launcherCompatibility(message.LauncherVersion)
		if accepted && shopProbe {
			reason = shopauth.CapabilityReason
		}
		result := "accepted"
		if !accepted {
			result = "rejected"
		}
		server.log(logEvent{
			Level: "info", Event: "launcher_compatibility_checked", ConnectionID: id,
			Result: result, ErrorContext: fmt.Sprintf("launcher_version=%d minimum_launcher_version=%d", message.LauncherVersion, server.config.ClientCompatibility.MinimumLauncherVersion),
			Network: "tcp", LocalAddress: local, RemoteAddress: remote,
		})
		if !accepted {
			_ = writeResult(false, reason, "", 0)
			return false
		}
		return writeResult(true, reason, "", 0)
	}
	if message.Type == accountauth.MessageHello || message.Type == accountauth.MessageRegister {
		accepted, reason := server.launcherCompatibility(message.LauncherVersion)
		if !accepted {
			server.log(logEvent{
				Level: "info", Event: "launcher_compatibility_rejected", ConnectionID: id,
				AccountID: fmt.Sprint(message.UIN), Result: "minimum_launcher_version",
				ErrorContext: fmt.Sprintf("launcher_version=%d minimum_launcher_version=%d", message.LauncherVersion, server.config.ClientCompatibility.MinimumLauncherVersion),
				Network:      "tcp", LocalAddress: local, RemoteAddress: remote,
			})
			_ = writeResult(false, reason, "", 0)
			return false
		}
	}
	if server.playerStore == nil {
		return writeResult(false, "账号或密码错误", "", 0)
	}
	switch message.Type {
	case accountauth.MessageRegister:
		registrationSettings := server.registrationSettings()
		if registrationSettings.RegistrationMode == gmserver.RegistrationClosed {
			server.log(logEvent{Level: "info", Event: "account_registration_rejected", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), Result: "disabled", Network: "tcp", LocalAddress: local, RemoteAddress: remote})
			return writeResult(false, server.clientRegistrationDisabledMessage(), "", 0)
		}
		nickname := strings.TrimSpace(message.Nickname)
		if message.UIN == 0 || message.Gender > 1 || nickname == "" {
			return writeResult(false, "注册信息无效", "", 0)
		}
		verifier := accountauth.Verifier{Iterations: message.Iterations, Salt: message.Salt, StoredKey: message.StoredKey}
		if err := verifier.Validate(); err != nil {
			return writeResult(false, "注册凭据无效", "", 0)
		}
		ipDecision := server.registrationIPDecision(remote)
		server.logRegistrationIPDecision(id, remote, message.UIN, ipDecision)
		if ipDecision.Blocked {
			_ = writeResult(false, registrationIPRejectedMessage, "", 0)
			return false
		}
		profile := server.config.registeredPlayerProfileForUIN(message.UIN)
		profile.Nickname = nickname
		profile.Gender = message.Gender
		var registerErr error
		if server.config.GMSettings == nil {
			registerErr = server.playerStore.CreateAccountWithVerifier(context.Background(), message.UIN, profile, verifier)
		} else {
			ip := ipDecision.IP.String()
			if registrationSettings.RegistrationReward.Enabled {
				for _, item := range registrationSettings.RegistrationReward.Items {
					if _, known := server.itemKindsByID[item.ItemID]; !known {
						registerErr = fmt.Errorf("新注册奖励包含未知道具 %d", item.ItemID)
						break
					}
				}
			}
			if registerErr == nil {
				registerErr = server.playerStore.SubmitRegistrationWithReward(context.Background(), message.UIN, ip, profile, verifier,
					registrationSettings.RegistrationIPLimit, registrationSettings.RegistrationMode == gmserver.RegistrationApproval, registrationSettings.RegistrationReward)
			}
		}
		if err := registerErr; err != nil {
			if errors.Is(err, persistence.ErrAccountExists) {
				return writeResult(false, "该账号已存在", "", 0)
			}
			if errors.Is(err, persistence.ErrRegistrationPending) {
				return writeResult(false, "该账号已有待审批申请", "", 0)
			}
			if errors.Is(err, persistence.ErrRegistrationLimit) {
				return writeResult(false, "该 IP 注册数量已达上限", "", 0)
			}
			server.log(logEvent{Level: "warn", Event: "account_registration_rejected", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), Result: "invalid", ErrorContext: err.Error()})
			return writeResult(false, err.Error(), "", 0)
		}
		if registrationSettings.RegistrationMode == gmserver.RegistrationApproval {
			server.log(logEvent{Level: "info", Event: "account_registration_pending", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), Network: "tcp", RemoteAddress: remote})
			return writeResult(true, registrationSettings.RegistrationApprovalMessage, "", 0)
		}
		server.log(logEvent{Level: "info", Event: "account_registered", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), Result: "created", Network: "tcp", LocalAddress: local, RemoteAddress: remote})
		return writeResult(true, registrationSettings.RegistrationDirectMessage, profile.Nickname, profile.Gender)
	case accountauth.MessageHello:
		if server.activityContent != nil {
			if release := server.activityContent.Current(); release != nil && release.RequiresLoader2() && message.ContentVersion != release.Manifest.Version {
				return writeResult(false, "游戏资源已更新，请关闭客户端并通过启动器重新更新。", "", 0)
			}
		}
		server.revokeAccountAuth(remote, message.UIN)
		iterations, salt, parametersErr := server.playerStore.PasswordParameters(context.Background(), message.UIN)
		if parametersErr != nil {
			return writeResult(false, "账号或密码错误", "", 0)
		}
		nonce := make([]byte, accountauth.NonceSize)
		if _, err := rand.Read(nonce); err != nil {
			server.log(logEvent{Level: "error", Event: "account_auth_nonce_failed", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), ErrorContext: err.Error()})
			return false
		}
		session.authUIN = message.UIN
		session.authProofUIN.Store(message.UIN)
		session.authLauncherVersion = message.LauncherVersion
		session.authContentVersion = message.ContentVersion
		session.authNonce = nonce
		session.authShopVersion = message.ShopAuthVersion
		session.authShopTime = time.Now().Unix()
		session.authShopTag = nil
		session.authChallengeExpires = time.Now().Add(accountAuthChallengeLifetime)
		challenge := accountauth.Message{Type: accountauth.MessageChallenge, UIN: message.UIN, Iterations: iterations, Salt: salt, Nonce: nonce}
		if message.ShopAuthVersion == shopauth.Version {
			challenge.ShopAuthVersion = shopauth.Version
			challenge.ShopAuthServerTime = session.authShopTime
		}
		response, marshalErr := accountauth.Marshal(challenge)
		if marshalErr != nil {
			return false
		}
		return server.writeTCP(connection, id, local, remote, response, "account_auth_challenge")
	case accountauth.MessageProof:
		if server.activityContent != nil {
			if release := server.activityContent.Current(); release != nil && release.RequiresLoader2() && session.authContentVersion != release.Manifest.Version {
				server.revokeAccountAuth(remote, message.UIN)
				session.authUIN = 0
				clear(session.authNonce)
				session.authNonce = nil
				session.authProofUIN.Store(0)
				return writeResult(false, "游戏资源已更新，请关闭客户端并通过启动器重新更新。", "", 0)
			}
		}
		defer session.authProofUIN.Store(0)
		if session.authUIN == 0 || message.UIN != session.authUIN || len(session.authNonce) != accountauth.NonceSize || time.Now().After(session.authChallengeExpires) {
			session.authUIN = 0
			clear(session.authNonce)
			session.authNonce = nil
			return writeResult(false, "账号或密码错误", "", 0)
		}
		key, accepted, verifyErr := func() ([]byte, bool, error) {
			// Serialize the PBKDF2 derivation. The wait queue is capped, so a
			// flood is rejected instead of parking unbounded goroutines.
			if !server.acquireVerifySlot() {
				return nil, false, nil
			}
			defer server.releaseVerifySlot()
			return server.playerStore.VerifyPasswordProofWithSessionKey(context.Background(), message.UIN, session.authNonce, message.Proof)
		}()
		defer clear(key)
		session.authUIN = 0
		clear(session.authNonce)
		session.authNonce = nil
		if verifyErr != nil || !accepted {
			server.revokeAccountAuth(remote, message.UIN)
			return writeResult(false, "账号或密码错误", "", 0)
		}
		if session.authShopVersion != 0 {
			tag, tagErr := shopauth.NegotiationTag(key, message.UIN, shopauth.Version, session.authShopTime, "accept")
			if session.authShopVersion != shopauth.Version || message.ShopAuthVersion != shopauth.Version || message.ShopAuthServerTime != session.authShopTime || tagErr != nil || !hmac.Equal(tag, message.ShopAuthTag) {
				clear(tag)
				server.revokeAccountAuth(remote, message.UIN)
				return writeResult(false, "商城安全协商失败", "", 0)
			}
			clear(tag)
			session.authShopTag, _ = shopauth.NegotiationTag(key, message.UIN, shopauth.Version, session.authShopTime, "offer")
		}
		profile, loadErr := server.playerStore.Load(context.Background(), message.UIN)
		if loadErr != nil || profile.Nickname == "" {
			server.revokeAccountAuth(remote, message.UIN)
			if loadErr != nil {
				server.log(logEvent{Level: "error", Event: "account_auth_profile_failed", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), ErrorContext: loadErr.Error()})
			}
			return writeResult(false, "账号资料读取失败", "", 0)
		}
		if server.rejectBannedLogin(id, message.UIN, profile) || session.moderationKicked.Load() || server.ipBanActive(remote, time.Now()) {
			server.revokeAccountAuth(remote, message.UIN)
			return writeResult(false, "账号登录已被禁止", "", 0)
		}
		if reason, allowed := server.enforceMultiClientPolicy(remote, message.UIN); !allowed {
			return writeResult(false, reason, "", 0)
		}
		if server.adventureSecurity != nil {
			if session.authLauncherVersion < 3 || server.grantSecureAccountAuth(session, remote, message.UIN, key) != nil {
				return writeResult(false, launchercompat.DefaultUpdateMessage, "", 0)
			}
		} else {
			server.grantAccountAuth(remote, message.UIN)
		}
		// Only a completed proof retires the unauthenticated admission slot.
		server.noteSessionAuthenticated(session)
		server.log(logEvent{Level: "info", Event: "account_auth_accepted", ConnectionID: id, AccountID: fmt.Sprint(message.UIN), Result: "challenge_response"})
		return writeResult(true, "ok", profile.Nickname, profile.Gender)
	default:
		return writeResult(false, "账号或密码错误", "", 0)
	}
}

func (server *Server) registrationSettings() gmserver.Settings {
	if server.config.GMSettings == nil {
		return gmserver.Settings{RegistrationMode: gmserver.RegistrationDirect, RegistrationDirectMessage: "注册成功"}
	}
	return server.config.GMSettings.Snapshot()
}

func (server *Server) clientRegistrationDisabledMessage() string {
	if server.config.GMSettings != nil {
		if message := strings.TrimSpace(server.config.GMSettings.Snapshot().ClientRegistrationDisabledMessage); message != "" {
			return message
		}
	}
	return gmserver.DefaultClientRegistrationDisabledMessage
}

func (server *Server) grantAccountAuth(remote string, uin uint32) {
	server.grantAccountAuthFor(remote, uin, accountAuthGrantLifetime)
}

func (server *Server) grantAccountAuthFor(remote string, uin uint32, lifetime time.Duration) {
	if server.pendingAuth == nil {
		return
	}
	now := time.Now()
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	requestedExpiry := now.Add(lifetime)
	server.authMu.Lock()
	defer server.authMu.Unlock()
	for candidate, expiry := range server.pendingAuth {
		if !now.Before(expiry) {
			delete(server.pendingAuth, candidate)
		}
	}
	if currentExpiry, exists := server.pendingAuth[key]; exists && currentExpiry.After(requestedExpiry) {
		return
	}
	server.pendingAuth[key] = requestedExpiry
}

// attachAccountAuthNavigation binds a directory-selection TCP connection to
// the already verified account grant. The connection itself becomes the
// authenticated navigation capability, so the fixed five-minute grant may
// expire without breaking a user who is still choosing a district.
func (server *Server) attachAccountAuthNavigation(session *connectionSession, remote string, uin uint32) bool {
	if session == nil || uin == 0 {
		return false
	}
	if current := session.authNavigationUIN.Load(); current != 0 {
		if current != uin {
			return false
		}
		server.grantAccountNavigation(remote, uin)
		return true
	}
	if server.pendingAuth != nil {
		key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
		now := time.Now()
		server.authMu.Lock()
		expires, ok := server.pendingAuth[key]
		if ok && now.Before(expires) {
			delete(server.pendingAuth, key)
		}
		server.authMu.Unlock()
		if !ok || !now.Before(expires) {
			return false
		}
	}
	if !session.authNavigationUIN.CompareAndSwap(0, uin) && session.authNavigationUIN.Load() != uin {
		return false
	}
	if !server.bindAdventureSecurity(session, remote, uin, nil) {
		session.authNavigationUIN.CompareAndSwap(uin, 0)
		return false
	}
	server.grantAccountNavigation(remote, uin)
	return true
}

func (server *Server) handoffAccountAuthNavigation(session *connectionSession) bool {
	if session == nil {
		return false
	}
	uin := session.authNavigationUIN.Swap(0)
	if uin == 0 {
		return false
	}
	server.grantAccountNavigation(session.remoteAddress, uin)
	server.log(logEvent{
		Level: "info", Event: "directory_auth_handoff", ConnectionID: session.connectionID,
		AccountID: fmt.Sprint(uin), Result: "game_login_window_opened",
	})
	return true
}

func (server *Server) consumeAccountAuth(remote string, uin uint32) bool {
	accepted, _ := server.consumeAccountAuthReceipt(remote, uin)
	return accepted
}

func (server *Server) grantAccountNavigation(remote string, uin uint32) {
	if server.navigationAuth == nil || uin == 0 {
		return
	}
	now := time.Now()
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	server.authMu.Lock()
	defer server.authMu.Unlock()
	for candidate, expiry := range server.navigationAuth {
		if !now.Before(expiry) {
			delete(server.navigationAuth, candidate)
		}
	}
	server.navigationAuth[key] = now.Add(accountAuthNavigationLifetime)
	server.touchAdventureSecurityLocked(remote, uin, server.navigationAuth[key])
}

// consumeAccountAuthNavigation bridges a password-verified district selector
// to the legacy game socket even when the original fixed-duration grant has
// expired. The capability belongs to one live directory connection and is
// cleared atomically on first use, preserving one-time authentication.
func (server *Server) consumeAccountAuthNavigation(remote string, uin uint32) bool {
	accepted, _ := server.consumeAccountNavigationReceipt(remote, uin)
	return accepted
}

func (server *Server) clearLiveAccountNavigation(host string, uin uint32) {
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, 1)
	for _, candidate := range server.liveSessions {
		if candidate != nil && remoteHost(candidate.remoteAddress) == host {
			candidates = append(candidates, candidate)
		}
	}
	server.liveMu.RUnlock()
	for _, candidate := range candidates {
		candidate.authNavigationUIN.CompareAndSwap(uin, 0)
	}
}

func (server *Server) revokeAccountAuth(remote string, uin uint32) {
	if server.pendingAuth == nil {
		return
	}
	server.authMu.Lock()
	key := accountAuthGrant{RemoteHost: remoteHost(remote), UIN: uin}
	delete(server.pendingAuth, key)
	delete(server.navigationAuth, key)
	if security := server.adventureSecurity[key]; security != nil {
		if security.authRevocations != ^uint64(0) {
			security.authRevocations++
		}
	}
	if security := server.adventureSecurity[key]; security != nil && security.attached == 0 {
		security.close()
		delete(server.adventureSecurity, key)
	}
	server.authMu.Unlock()
	server.clearLiveAccountNavigation(key.RemoteHost, uin)
}

func remoteHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	return host
}

// Adventure is one cooperative side in the native battle scene. Room TermID
// colours remain session-scoped UI choices, but PLAYER_GAME_INFO.TeamID must
// be red/team 1 for every adventure participant: the 5.2 client chooses the
// save (0x0FAA) versus kill (0x0FA8) interaction path from this field before
// the server receives anything.
const adventureCooperativeTeamID byte = 1

func (server *Server) localAdventureParticipants(session *connectionSession) ([]match.AdventureParticipant, error) {
	state, err := server.sessionRoom(session)
	if err != nil {
		return nil, err
	}
	members := state.Snapshot().Members
	extPointsByPlayer := make(map[uint16]int64, len(members))
	uinByPlayer := make(map[uint16]uint32, len(members))
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, live := range server.liveSessions {
		if live.liveRoomID.Load() == uint32(session.RoomID) && live.liveUIN.Load() != 0 {
			candidates = append(candidates, live)
		}
	}
	server.liveMu.RUnlock()
	for _, live := range candidates {
		if live == session {
			uinByPlayer[live.Profile.PlayerID] = live.UIN
			extPointsByPlayer[live.Profile.PlayerID] = live.Profile.GameInfo.ExtPoint
			continue
		}
		playerID := live.routingPlayerID()
		extPoint := int64(0)
		matchesRoom := live.liveRoomID.Load() == uint32(session.RoomID) && live.liveUIN.Load() != 0
		if matchesRoom && live.mu.TryLock() {
			extPoint = live.Profile.GameInfo.ExtPoint
			live.mu.Unlock()
		} else if matchesRoom && server.playerStore != nil {
			profile, loadErr := server.playerStore.Load(context.Background(), live.liveUIN.Load())
			if loadErr != nil {
				return nil, fmt.Errorf("load adventure participant %d: %w", playerID, loadErr)
			}
			extPoint = profile.GameInfo.ExtPoint
		} else if matchesRoom {
			return nil, fmt.Errorf("adventure participant %d profile is busy and no durable store is available", playerID)
		}
		if matchesRoom && playerID != 0 {
			uinByPlayer[playerID] = live.liveUIN.Load()
			extPointsByPlayer[playerID] = extPoint
		}
	}
	participants := make([]match.AdventureParticipant, 0, len(members))
	localPlayerPresent := false
	for _, member := range members {
		roleID := member.RoleID
		if server.roleRules != nil && server.roleRules.IsRandomPlaceholder(roleID) {
			roleID, err = server.roleRules.ResolveForMode(roleID, 0, roledata.RandomModeAdventure)
			if err != nil {
				return nil, fmt.Errorf("resolve random role for player %d: %w", member.PlayerID, err)
			}
		}
		participant := match.AdventureParticipant{
			UIN:      uinByPlayer[member.PlayerID],
			PlayerID: member.PlayerID,
			RoleID:   roleID,
			TeamID:   adventureCooperativeTeamID,
			ExtPoint: extPointsByPlayer[member.PlayerID],
		}
		if member.PlayerID == session.Profile.PlayerID {
			localPlayerPresent = true
			// The actor is already protected by the caller's session lock and
			// some focused state-machine tests intentionally omit liveSessions.
			// Prefer the authoritative current profile for that one member.
			participant.ExtPoint = session.Profile.GameInfo.ExtPoint
			participant.UIN = session.UIN
		}
		participants = append(participants, participant)
	}
	if !localPlayerPresent {
		return nil, fmt.Errorf("session player %d is not present in room %d", session.Profile.PlayerID, session.RoomID)
	}
	return participants, nil
}

func (server *Server) localCompetitiveParticipants(session *connectionSession) ([]match.CompetitiveParticipant, error) {
	state, err := server.sessionRoom(session)
	if err != nil {
		return nil, err
	}
	members := state.Snapshot().Members
	pointsByPlayer := make(map[uint16]uint32, len(members))
	uinByPlayer := make(map[uint16]uint32, len(members))
	bunCardByPlayer := make(map[uint16]bool, len(members))
	// The start caller is authoritative even if its primary connection is not
	// in the scan. Auxiliary links must never overwrite its account by PlayerID.
	uinByPlayer[session.Profile.PlayerID] = sessionWorldUIN(session)
	pointsByPlayer[session.Profile.PlayerID] = session.Profile.GameInfo.Point
	bunCardByPlayer[session.Profile.PlayerID] = inventoryQuantity(session.Profile.Inventory, 204) > 0
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, len(server.liveSessions))
	for _, live := range server.liveSessions {
		if live != nil && live != session && !live.auxiliary && live.liveRoomID.Load() == uint32(session.RoomID) && live.liveUIN.Load() != 0 {
			candidates = append(candidates, live)
		}
	}
	server.liveMu.RUnlock()
	for _, live := range candidates {
		playerID := live.routingPlayerID()
		points := uint32(0)
		ownsBunCard := false
		matchesRoom := live.liveRoomID.Load() == uint32(session.RoomID) && live.liveUIN.Load() != 0
		if matchesRoom && live.mu.TryLock() {
			points = live.Profile.GameInfo.Point
			ownsBunCard = inventoryQuantity(live.Profile.Inventory, 204) > 0
			live.mu.Unlock()
		} else if matchesRoom && server.playerStore != nil {
			profile, loadErr := server.playerStore.Load(context.Background(), live.liveUIN.Load())
			if loadErr != nil {
				return nil, fmt.Errorf("load competitive participant %d: %w", playerID, loadErr)
			}
			points = profile.GameInfo.Point
			ownsBunCard = inventoryQuantity(profile.Inventory, 204) > 0
		} else if matchesRoom {
			return nil, fmt.Errorf("competitive participant %d profile is busy and no durable store is available", playerID)
		}
		if matchesRoom && playerID != 0 {
			uinByPlayer[playerID] = live.liveUIN.Load()
			pointsByPlayer[playerID] = points
			bunCardByPlayer[playerID] = ownsBunCard
		}
	}
	participants := make([]match.CompetitiveParticipant, 0, len(members))
	localPlayerPresent := false
	for _, member := range members {
		roleID := member.RoleID
		if server.roleRules != nil && server.roleRules.IsRandomPlaceholder(roleID) {
			roleID, err = server.roleRules.ResolveCompetitiveWithBunCard(roleID, 0, bunCardByPlayer[member.PlayerID])
			if err != nil {
				return nil, fmt.Errorf("resolve random competitive role for player %d: %w", member.PlayerID, err)
			}
		}
		if member.PlayerID == session.Profile.PlayerID {
			localPlayerPresent = true
		}
		participants = append(participants, match.CompetitiveParticipant{
			UIN: uinByPlayer[member.PlayerID], PlayerID: member.PlayerID, RoleID: roleID, TeamID: member.TeamID, Point: pointsByPlayer[member.PlayerID],
			Source: match.CompetitiveParticipantHuman,
		})
	}
	if !localPlayerPresent {
		return nil, fmt.Errorf("session player %d is not present in room %d", session.Profile.PlayerID, session.RoomID)
	}
	return participants, nil
}

func (server *Server) adventureStageRule(mapID uint32) (mapdata.AdventureStageRule, bool) {
	if server == nil || server.adventureRules == nil {
		return mapdata.AdventureStageRule{}, false
	}
	if mapID == contests.DamageClientMapID {
		base, ok := server.adventureRules.Stage(contests.DamageMapID)
		return contestDamageStage(base), ok
	}
	return server.adventureRules.Stage(mapID)
}

func adventurePVEBossData(stage mapdata.AdventureStageRule, itemSeed uint32) game.CreatePVENPCBoss {
	bosses := make([]game.PVEBossInfo, 0, len(stage.NPCDropGroups))
	for _, group := range stage.NPCDropGroups {
		selected := prioritizeAdventureDropItems(stage.SelectNPCDropInventory(group, itemSeed))
		items := make([]game.BossItemInfo, 0, len(selected))
		for _, item := range selected {
			items = append(items, game.BossItemInfo{
				ItemID: item.ItemID, ItemCount: item.Quantity, DropTime: item.DropTime,
			})
		}
		bosses = append(bosses, game.PVEBossInfo{
			BossID: group.BossID, BossCount: group.BossCount, NormalItems: items,
		})
	}
	return game.CreatePVENPCBoss{Bosses: bosses}
}

func adventureWallItemsToWire(stage mapdata.AdventureStageRule, itemSeed uint32) ([]game.GameItemType, error) {
	selected, err := stage.SelectWallItemInventory(itemSeed)
	if err != nil {
		return nil, err
	}
	items := make([]game.GameItemType, 0, len(selected))
	for _, item := range selected {
		if !sceneelement.IsClientID(item.ItemID) {
			return nil, fmt.Errorf("map %d wall material ID %d is not a client scene element", stage.MapID, item.ItemID)
		}
		if item.Quantity > uint32(^uint16(0)>>1) {
			return nil, fmt.Errorf("map %d wall material ID %d quantity %d exceeds GAME_ITEM_TYPE", stage.MapID, item.ItemID, item.Quantity)
		}
		items = append(items, game.GameItemType{ItemID: item.ItemID, Quantity: int16(item.Quantity)})
	}
	return items, nil
}

func adventureNextMapTargetMatches(wireTarget, currentMapID, nextMapID uint32, hasNext bool) bool {
	if wireTarget == game.UnspecifiedNextMapIDWire {
		return true
	}
	if !hasNext {
		return false
	}
	// Some native battlefield files emit the nominal sequential ID even when
	// Continue.ini skips an uninstalled stage. 守望山麓 is the observed case:
	// map 1646 requests 1647, while the authoritative installed route continues
	// at 1648. The outgoing notification still carries nextMapID from the
	// catalog; accept only this immediate placeholder, not arbitrary targets.
	return wireTarget == nextMapID || wireTarget == currentMapID+1
}

func (server *Server) newAdventureGameData(session *connectionSession, stageGameID uint32, selectedMap mapdata.AdventureMap, arbitratorID uint16, participants []match.AdventureParticipant) (game.GameBeginData, error) {
	return server.newAdventureGameDataWithReader(session, stageGameID, selectedMap, arbitratorID, participants, rand.Reader)
}

func (server *Server) newAdventureGameDataWithReader(session *connectionSession, stageGameID uint32, selectedMap mapdata.AdventureMap, arbitratorID uint16, participants []match.AdventureParticipant, entropy io.Reader) (game.GameBeginData, error) {
	var seeds [8]byte
	if _, err := io.ReadFull(entropy, seeds[:]); err != nil {
		return game.GameBeginData{}, fmt.Errorf("generate adventure seeds: %w", err)
	}
	spawnSeed := binary.BigEndian.Uint32(seeds[0:4])
	itemSeed := binary.BigEndian.Uint32(seeds[4:8])
	if spawnSeed == 0 {
		spawnSeed = 1
	}
	if itemSeed == 0 {
		itemSeed = 1
	}
	var wallItems []game.GameItemType
	if stage, exists := server.adventureStageRuleForSession(session, selectedMap.ID); exists {
		var err error
		wallItems, err = adventureWallItemsToWire(stage, itemSeed)
		if err != nil {
			return game.GameBeginData{}, err
		}
	}
	players := make([]game.PlayerGameInfo, 0, len(participants))
	var guardRoster []game.AdventureCombatSelection
	for _, participant := range participants {
		profile, err := server.adventureParticipantProfile(session, participant.PlayerID)
		if err != nil {
			return game.GameBeginData{}, err
		}
		if server.config.adventureClearTimeGuardEnabled() && !server.adventureGuardContestExempt(session) {
			uin := session.UIN
			if participant.PlayerID != session.Profile.PlayerID {
				peer := server.liveRoomSessionForPlayer(session.RoomID, participant.PlayerID)
				if peer == nil {
					return game.GameBeginData{}, fmt.Errorf("guard participant has no authenticated session")
				}
				uin = peer.liveUIN.Load()
			}
			level := game.AdventureRankForPoints(game.AdventureCombatPoints(participant.ExtPoint, profile.AdventureTierOverride)).Level
			guardRoster = append(guardRoster, game.AdventureCombatSelection{UIN: uin, PlayerID: participant.PlayerID, SelectedHP: game.AdventureStatsForLevel(level).HP})
		}
		preparedItems, err := server.preparedAdventureItems(profile, participant.RoleID)
		if err != nil {
			return game.GameBeginData{}, err
		}
		// NewItems here contains only actively used account props. Omit their
		// client quickbar entries for events; equipment/pet passive data is separate.
		if server.contestPlanForRoom(session.RoomID) != nil || server.contest(session.CurrentGameID) != nil {
			preparedItems = nil
		}
		combatPoints, err := server.contestCombatPoints(session, participant, profile)
		if err != nil {
			return game.GameBeginData{}, err
		}
		players = append(players, game.PlayerGameInfo{
			PlayerID:  participant.PlayerID,
			RoleID:    participant.RoleID,
			TeamID:    adventureCooperativeTeamID,
			DelayTime: participant.DelayTime,
			ExtPoint:  combatPoints,
			NewItems:  preparedItems,
		})
	}
	// Freeze once for this stage. Every recipient receives this same order;
	// do not reorder authority, lobby membership, roles or arbitration.
	players, err := randomizeAdventureGamePlayers(players, entropy)
	if err != nil {
		return game.GameBeginData{}, err
	}
	// Build with the level-zero clock. Start/next-stage callers replace it
	// with the frozen battle's full difficulty/event limit before serialization.
	// The previous deadline is checked by PrepareNextStage/AdvanceStageWithRule.
	if err := server.enforceAdventureGuardHP(session, stageGameID, selectedMap.ID, guardRoster); err != nil {
		return game.GameBeginData{}, err
	}
	data, err := game.NewAdventureGameBeginData(game.GameBeginOptions{
		GameID: stageGameID, MapID: selectedMap.ID,
		SpawnSeed: spawnSeed, ItemSeed: itemSeed, ArbitratorPlayerID: arbitratorID,
		// The route is already installed in Continue.ini. A positive value and
		// a battlefield MD5 here make QQTSection call CheckContinueFiles and
		// display the obsolete official map-download prompt.
		ContinueID: game.NoRemoteContinueFileID,
		MapHash:    selectedMap.MapHash,
		GameTime:   uint32(game.DefaultAdventureGameTimeSeconds),
		Players:    players,
		// GAME_BEGIN.Items drives the ordinary-map timed delivery NPC (the
		// flying duck), so it remains empty in adventure. NewItems contains only
		// the selected route's verified material scene elements; the original
		// client distributes these instances into destructible walls.
		NewItems: wallItems,
	})
	data.ServerAdventureCombat = guardRoster
	return data, err
}

func (server *Server) adventureParticipantProfile(actor *connectionSession, playerID uint16) (game.PlayerProfile, error) {
	if actor != nil && actor.Profile.PlayerID == playerID {
		return clonePlayerProfile(actor.Profile), nil
	}
	peer := server.liveRoomSessionForPlayer(actor.RoomID, playerID)
	if peer == nil {
		return game.PlayerProfile{}, fmt.Errorf("active adventure participant %d has no live session", playerID)
	}
	if server.playerStore != nil {
		if peer.mu.TryLock() {
			profile := clonePlayerProfile(peer.Profile)
			peer.mu.Unlock()
			return profile, nil
		}
		profile, err := server.playerStore.Load(context.Background(), peer.liveUIN.Load())
		if err != nil {
			return game.PlayerProfile{}, fmt.Errorf("load active adventure participant %d: %w", playerID, err)
		}
		return profile, nil
	}
	if peer.mu.TryLock() {
		defer peer.mu.Unlock()
		return clonePlayerProfile(peer.Profile), nil
	}
	return game.PlayerProfile{}, fmt.Errorf("active adventure participant %d profile is busy", playerID)
}

type adventureDepartureTransition struct {
	ArbitratorPlayerID uint16
	Battle             *match.AdventureBattle
	GameOver           *game.GameOverData
	rewardSession      *connectionSession
}

// handleAdventureDeparture updates only the battle model.  The room layer
// must remove and project the departing member before finishAdventureDeparture
// sends a GAME_OVER caused by that departure.  Keeping those two phases
// separate prevents a surviving client from settling a scene whose native
// room model still contains the player that just left.
func (server *Server) handleAdventureDeparture(session *connectionSession, connectionID string, reason match.AdventureDepartureReason) adventureDepartureTransition {
	if session != nil && server.playerService != nil {
		server.playerService.CancelPetRound(session.UIN)
	}
	if session == nil || session.CurrentGameID == 0 || session.Profile.PlayerID == 0 {
		return adventureDepartureTransition{}
	}
	battle, err := server.adventureBattle(session.CurrentGameID)
	if err != nil {
		return adventureDepartureTransition{}
	}
	departure, err := battle.RemoveParticipant(session.Profile.PlayerID, reason)
	if err != nil {
		return adventureDepartureTransition{}
	}
	transition := adventureDepartureTransition{ArbitratorPlayerID: departure.ArbitratorPlayerID}
	if !departure.NewlyConcluded {
		if rewardErr := server.deferAdventureDepartureReward(session, battle, connectionID); rewardErr != nil {
			server.log(logEvent{Level: "error", Event: "adventure_departure_reward_defer_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(session.UIN), ErrorContext: rewardErr.Error()})
		}
	}
	result := fmt.Sprintf("adventure_player_%d_departed_reason_%d", departure.Participant.PlayerID, reason)
	if departure.NewlyConcluded {
		gameOver, gameOverErr := adventureDepartureGameOverData(battle, departure)
		if gameOverErr != nil {
			server.log(logEvent{Level: "error", Event: "adventure_departure_result_failed", ConnectionID: connectionID, ErrorContext: gameOverErr.Error()})
			return transition
		}
		server.applyAdventurePetCourageBonus(&gameOver, []*connectionSession{session}, battle)
		transition.Battle = battle
		transition.GameOver = &gameOver
		transition.rewardSession = server.captureAdventureDepartureReward(session, connectionID)
		result += "_all_players_eliminated_pending_room_departure"
	}
	if departure.ArbitratorPlayerID != 0 {
		result += fmt.Sprintf("_arbitrator_%d", departure.ArbitratorPlayerID)
	}
	if len(departure.Remaining) == 0 && !departure.NewlyConcluded {
		server.removeAdventureBattle(session.CurrentGameID)
		result += "_battle_removed"
	}
	server.log(logEvent{Level: "info", Event: "adventure_participant_departed", ConnectionID: connectionID, Result: result})
	return transition
}

// finishAdventureDeparture runs only after NOTIFY_LEAVE_ROOM has been
// projected.  The departed account is persisted separately because it is no
// longer a room member; the retained room transaction then covers the peers
// that still have a native room/scene to settle.
func (server *Server) finishAdventureDeparture(session *connectionSession, connectionID string, roomID uint16, gameID uint32, transition adventureDepartureTransition) {
	if session == nil || transition.Battle == nil || transition.GameOver == nil {
		return
	}
	rewardSession := transition.rewardSession
	if rewardSession == nil || rewardSession.UIN != session.UIN || rewardSession.CurrentGameID != gameID {
		server.log(logEvent{Level: "error", Event: "adventure_departure_reward_context_invalid", ConnectionID: connectionID, GameID: gameID})
		return
	}
	settlement, err := adventureSettlementForPlayer(*transition.GameOver, rewardSession.Profile.PlayerID)
	if err == nil {
		err = attachAdventureCollectedItems(transition.Battle, rewardSession.Profile.PlayerID, &settlement)
	}
	if err == nil {
		settlement.Deferred = true // the retained peers and original party settle together below
		err = server.commitAdventureSettlement(rewardSession, settlement, connectionID)
	}
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_departure_actor_settlement_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
	} else {
		server.syncPrimarySessionProfile(rewardSession, rewardSession.UIN, rewardSession.Profile)
	}
	members := server.liveRoomMatchSessions(roomID, gameID)
	if len(members) == 0 {
		server.removeAdventureBattle(gameID)
		return
	}
	if completeErr := server.completeRoomResultOnRoomActor(roomID, gameID, nil, &adventureRoomSettlementCommit{GameOver: *transition.GameOver, Battle: transition.Battle}, "qqt_adventure_game_over_departure_all_players_eliminated", true); completeErr != nil {
		server.log(logEvent{Level: "error", Event: "adventure_departure_completion_failed", ConnectionID: connectionID, ErrorContext: completeErr.Error()})
	}
}

// adventureDepartureGameOverData builds the same loss table used when the
// last avatar dies normally.  A player who explicitly leaves or disconnects
// is still part of this final transaction, just as competitive departure
// settlement records the forfeiting participant before returning the room to
// preparing.
func adventureDepartureGameOverData(battle *match.AdventureBattle, departure match.AdventureDeparture) (game.GameOverData, error) {
	participants := make([]match.AdventureParticipant, 0, len(departure.Remaining)+1)
	participants = append(participants, departure.Participant)
	participants = append(participants, departure.Remaining...)
	results := make([]game.GameResultData, 0, len(participants))
	for _, participant := range participants {
		statistics, err := battle.PlayerStatistics(participant.PlayerID)
		if err != nil {
			return game.GameOverData{}, err
		}
		outcome := game.GameResultLoss
		if battle.FinalVictoryWon(participant.PlayerID) {
			outcome = game.GameResultWin
		}
		results = append(results, game.GameResultData{
			PlayerID: participant.PlayerID,
			Result:   outcome,
			Fields: (game.AdventureResultStatistics{
				KillCount: statistics.KillCount, KillScore: statistics.KillScore,
				RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
				RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore,
			}).GameResultFields(),
		})
	}
	data := game.GameOverData{Results: results, GameMode: game.SettlementGameModeAdventure}
	applyAdventureOutcomeCourageMultiplier(&data)
	return data, nil
}

func (server *Server) takeResponse(config ListenerConfig) bool {
	if config.Response.MaxSends == 0 {
		return true
	}
	server.responseMu.Lock()
	defer server.responseMu.Unlock()
	if server.responses[config.Name] >= config.Response.MaxSends {
		return false
	}
	server.responses[config.Name]++
	return true
}

func (server *Server) nextGameDataSequence() uint32 {
	sequence := server.gameDataSeq.Add(1)
	if sequence == 0 {
		sequence = server.gameDataSeq.Add(1)
	}
	return sequence
}

func (server *Server) capturePacket(id, direction, network, local, remote string, data []byte) {
	if server.capture == nil || server.captureStopped.Load() {
		return
	}
	server.captureRecord(capture.NewRecord(time.Now(), id, direction, network, local, remote, data))
}

func (server *Server) captureRecord(record capture.Record) {
	if server.capture == nil || server.captureStopped.Load() {
		return
	}
	if err := server.capture.Write(record); err != nil {
		if errors.Is(err, capture.ErrLimitReached) {
			if !server.captureStopped.Swap(true) {
				server.log(logEvent{Level: "warn", Event: "capture_limit_reached", Result: fmt.Sprintf("limit_mb_%d", server.config.CaptureMaxMB)})
			}
			return
		}
		server.recordError(err)
	}
}

func (server *Server) recordError(err error) {
	server.mu.Lock()
	if server.firstErr == nil {
		server.firstErr = err
	}
	server.mu.Unlock()
	server.log(logEvent{Level: "error", Event: "server_error", ErrorContext: err.Error()})
}

func (server *Server) log(event logEvent) {
	if event.Level == "debug" && server.config.LogLevel != "debug" {
		return
	}
	event.Time = time.Now().UTC()
	server.logMu.Lock()
	defer server.logMu.Unlock()
	// Encoder already writes one complete JSON record. A new 4 KiB buffered
	// writer flushed on every line adds an allocation without batching any IO.
	_ = json.NewEncoder(server.logWriter).Encode(event)
}
