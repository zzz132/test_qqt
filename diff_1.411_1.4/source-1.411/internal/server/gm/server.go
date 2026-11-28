package gm

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/activitycontent"
	"qqtang/internal/game/chatfilter"
	"qqtang/internal/game/equipment"
	"qqtang/internal/game/functionitem"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

//go:embed web/*
var webFiles embed.FS

type SeedProfile func(uin uint32) game.PlayerProfile

type Server struct {
	loginNoticeMu     sync.Mutex
	activityContent   *activitycontent.Store
	store             *persistence.PlayerStore
	players           *application.PlayerService
	items             []itemcatalog.Entry
	itemByID          map[uint32]itemcatalog.Entry
	petCatalog        petcatalog.Catalog
	petByType         map[uint32]petcatalog.Definition
	petCardByType     map[uint32]petcatalog.CardLink
	equipmentCatalog  *equipment.Catalog
	clientRoot        string
	seedProfile       SeedProfile
	static            http.Handler
	objectArchive     *itemcatalog.Archive
	imageAliases      map[uint32]itemImageAlias
	imageWarnings     []string
	imageCache        sync.Map
	credentials       *Credentials
	settings          *SettingsStore
	chatFilter        *chatfilter.Filter
	accountOnline     func(uint32) bool
	onlineUsers       func() []OnlineUser
	broadcast         func(message string)
	profileReload     func(uint32)
	accountBanChanged func(uint32) int
	ipBanChanged      func(persistence.IPBan) int
	ipBanMu           sync.Mutex
	penaltyMu         sync.Mutex
	authGuard         gmAuthGuard
	// Test/operations evidence: counts only calls that reached the expensive
	// verifier. Rejections before it must leave this counter unchanged.
	authVerifyAttempts atomic.Uint64
	authRejections     atomic.Uint64

	collectionResetBoundary func(context.Context, uint32, func(context.Context) error) error
	securityObservations    func(context.Context, securityaudit.Filter) (securityaudit.Report, error)
}

// ItemImageWarnings reports optional GM-preview resources which were skipped.
// These images are not part of the game protocol and must never prevent the
// authoritative game server from starting after an interrupted extraction or
// an abrupt machine restart damaged one client-side file.
func (server *Server) ItemImageWarnings() []string {
	return append([]string(nil), server.imageWarnings...)
}

type OnlineUser struct {
	UIN           uint32    `json:"uin"`
	Nickname      string    `json:"nickname"`
	PlayerID      uint16    `json:"player_id"`
	RoomID        uint16    `json:"room_id"`
	SessionRoomID uint16    `json:"session_room_id,omitempty"`
	RoomStatus    string    `json:"room_status,omitempty"`
	RemoteAddress string    `json:"remote_address,omitempty"`
	ConnectedAt   time.Time `json:"connected_at"`
}

type Option func(*Server) error

func WithOnlineUsers(provider func() []OnlineUser) Option {
	return func(server *Server) error {
		if provider == nil {
			return fmt.Errorf("GM online-user provider is nil")
		}
		server.onlineUsers = provider
		return nil
	}
}

func WithCredentials(credentials *Credentials) Option {
	return func(server *Server) error {
		if credentials == nil {
			return nil
		}
		if err := credentials.Validate(); err != nil {
			return err
		}
		server.credentials = credentials
		return nil
	}
}

func WithSettings(settings *SettingsStore) Option {
	return func(server *Server) error {
		if settings == nil {
			return fmt.Errorf("GM settings store is nil")
		}
		server.settings = settings
		return nil
	}
}

// WithAccountOnlineCheck installs the authoritative runtime-presence check
// used by destructive account operations. The GM package does not import the
// game server, so the probe layer supplies this read-only boundary.
func WithAccountOnlineCheck(check func(uint32) bool) Option {
	return func(server *Server) error {
		if check == nil {
			return fmt.Errorf("GM account online check is nil")
		}
		server.accountOnline = check
		return nil
	}
}

// WithBroadcast installs the native system-message sender for all online users.
func WithBroadcast(broadcast func(message string)) Option {
	return func(server *Server) error {
		if broadcast == nil {
			return fmt.Errorf("GM broadcast function is nil")
		}
		server.broadcast = broadcast
		return nil
	}
}

// WithProfileReload installs the post-update notification the game server uses
// to refresh live session profiles after the GM backend rewrites a durable
// account. As with WithAccountOnlineCheck, the GM package does not import the
// game server; the probe layer supplies this boundary.
func WithProfileReload(reload func(uint32)) Option {
	return func(server *Server) error {
		if reload == nil {
			return fmt.Errorf("GM profile reload hook is nil")
		}
		server.profileReload = reload
		return nil
	}
}

// WithPlayerService shares the game server's per-account serialization
// boundary with GM mutations. A separate facade over the same SQLite store
// would use different locks and could still race match settlement.
func WithPlayerService(players *application.PlayerService) Option {
	return func(server *Server) error {
		if players == nil {
			return fmt.Errorf("GM player service is nil")
		}
		server.players = players
		return nil
	}
}

type accountDetail struct {
	UIN                      uint32                 `json:"uin"`
	Profile                  game.PlayerProfile     `json:"profile"`
	PurpleDiamondExpiresUnix int64                  `json:"purple_diamond_expires_unix"`
	InventoryItems           []itemView             `json:"inventory_items"`
	Loadouts                 []equipment.Assignment `json:"loadouts"`
	Pets                     []game.PetInfo         `json:"pets"`
	PasswordConfigured       bool                   `json:"password_configured"`
	// Marriage carries the couple's shared intimacy so the GM can read and
	// overwrite it. Nil when the account is single.
	Marriage *marriageView `json:"marriage,omitempty"`
}

// marriageView mirrors the durable marriage progression for one account. Loyalty
// and level are per-marriage shared values; SpouseUIN lets the GM jump to the
// partner without another lookup.
type marriageView struct {
	Married    bool   `json:"married"`
	Loyalty    uint32 `json:"loyalty"`
	Level      uint16 `json:"level"`
	LevelValue uint32 `json:"level_value"`
	SpouseUIN  uint32 `json:"spouse_uin"`
}

type createAccountRequest struct {
	UIN      uint32 `json:"uin"`
	Nickname string `json:"nickname"`
	Gender   byte   `json:"gender"`
	Password string `json:"password"`
}

type passwordUpdateRequest struct {
	Password string `json:"password"`
}

type updateAccountRequest struct {
	Nickname          *string `json:"nickname"`
	Gender            *byte   `json:"gender"`
	IconID            *byte   `json:"icon_id"`
	Identity          *uint32 `json:"identity"`
	TutorialCompleted *bool   `json:"tutorial_completed"`
	Points            *uint32 `json:"points"`
	Honor             *uint32 `json:"honor"`
	Money             *uint32 `json:"money"`
	Degree            *uint16 `json:"degree"`
	AdventurePoints   *int64  `json:"adventure_points"`
	Wins              *uint32 `json:"wins"`
	Losses            *uint32 `json:"losses"`
	Draws             *uint32 `json:"draws"`
	// Mode scores feed the client's mode-rank page (包子/比武/英雄). Each one
	// is a running score; the badge and its requirement are derived from it.
	BunModeScore       *uint32 `json:"bun_mode_score"`
	MatchModeScore     *uint32 `json:"match_mode_score"`
	SculptureModeScore *uint32 `json:"sculpture_mode_score"`
	// MarriageLoyalty overwrites the couple's shared intimacy. Only honored for
	// married accounts; the GM should not send it for single players.
	MarriageLoyalty *uint32 `json:"marriage_loyalty"`
}

type inventoryUpdateRequest = persistence.GMInventoryUpdate

const maxGMInventoryQuantity uint32 = persistence.MaxRewardItemQuantity

type loadoutUpdateRequest struct {
	RoleID   byte           `json:"role_id"`
	Slot     equipment.Slot `json:"slot"`
	ItemID   uint16         `json:"item_id"`
	Equipped bool           `json:"equipped"`
}

type itemView struct {
	itemcatalog.Entry
	RewardBlockedReason string         `json:"reward_blocked_reason,omitempty"`
	ImageURL            string         `json:"image_url"`
	HasImage            bool           `json:"has_image"`
	ActivityMaterial    bool           `json:"activity_material"`
	ImageSource         string         `json:"image_source"`
	HasAppearance       bool           `json:"has_appearance"`
	AppearanceSource    string         `json:"appearance_source,omitempty"`
	ResourceNamespace   string         `json:"resource_namespace"`
	ResourceKey         string         `json:"resource_key"`
	SceneIDCollision    bool           `json:"scene_id_collision"`
	Equipment           bool           `json:"equipment"`
	Slot                equipment.Slot `json:"slot,omitempty"`
	EquipmentID         uint16         `json:"equipment_id,omitempty"`
}

type petCatalogView struct {
	PetTypeID        uint32 `json:"pet_type_id,omitempty"`
	Name             string `json:"name"`
	TypeName         string `json:"type_name,omitempty"`
	Description      string `json:"description,omitempty"`
	CardItemID       uint32 `json:"card_item_id,omitempty"`
	CardResourceID   uint32 `json:"card_resource_id,omitempty"`
	ImageURL         string `json:"image_url,omitempty"`
	HasImage         bool   `json:"has_image"`
	ModelImageID     uint32 `json:"model_image_id,omitempty"`
	Level1ResourceID uint32 `json:"level_1_resource_id,omitempty"`
	Level4ResourceID uint32 `json:"level_4_resource_id,omitempty"`
	Level7ResourceID uint32 `json:"level_7_resource_id,omitempty"`
	Assignable       bool   `json:"assignable"`
	ResourceStatus   string `json:"resource_status"`
	Source           string `json:"source"`
	Reason           string `json:"reason,omitempty"`
}

type cachedItemImage struct {
	data        []byte
	contentType string
}

func New(store *persistence.PlayerStore, items []itemcatalog.Entry, equipmentCatalog *equipment.Catalog, clientRoot string, seedProfile SeedProfile, options ...Option) (*Server, error) {
	if store == nil || seedProfile == nil {
		return nil, fmt.Errorf("GM server requires player store and seed profile factory")
	}
	root, err := fs.Sub(webFiles, "web")
	if err != nil {
		return nil, fmt.Errorf("open embedded GM web files: %w", err)
	}
	ordered := append([]itemcatalog.Entry(nil), items...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	byID := make(map[uint32]itemcatalog.Entry, len(ordered))
	for _, item := range ordered {
		byID[item.ID] = item
	}
	pets, err := petcatalog.Load(clientRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load client pet catalog: %w", err)
	}
	petByType := make(map[uint32]petcatalog.Definition, len(pets.Definitions))
	for _, definition := range pets.Definitions {
		petByType[definition.PetTypeID] = definition
	}
	petCardByType := make(map[uint32]petcatalog.CardLink, len(pets.CardLinks))
	for _, link := range pets.CardLinks {
		petCardByType[link.PetTypeID] = link
	}
	var objectArchive *itemcatalog.Archive
	objectArchive, archiveErr := itemcatalog.OpenObjectArchive(clientRoot)
	if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
		return nil, archiveErr
	}
	players, err := application.NewPlayerService(store, equipmentCatalog)
	if err != nil {
		return nil, fmt.Errorf("create GM player service: %w", err)
	}
	server := &Server{
		store: store, players: players, items: ordered, itemByID: byID, petCatalog: pets, petByType: petByType, petCardByType: petCardByType, equipmentCatalog: equipmentCatalog,
		clientRoot: filepath.Clean(clientRoot), seedProfile: seedProfile,
		static: http.FileServer(http.FS(root)), objectArchive: objectArchive, settings: NewSettingsStore(""),
	}
	for _, option := range options {
		if option != nil {
			if err := option(server); err != nil {
				return nil, err
			}
		}
	}
	return server, nil
}

func (server *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/gm/api/login-notice", server.handleLoginNotice)
	mux.HandleFunc("/gm/api/health", server.handleHealth)
	mux.HandleFunc("/gm/api/security-observations", server.handleSecurityObservations)
	mux.HandleFunc("/gm/api/enforcement-notifications", server.handleEnforcementNotifications)
	mux.HandleFunc("/gm/api/minimum-victory-pending", server.handleMinimumVictoryPending)
	mux.HandleFunc("/gm/api/online-users", server.handleOnlineUsers)
	mux.HandleFunc("/gm/api/progression", server.handleProgression)
	mux.HandleFunc("/gm/api/settings", server.handleSettings)
	mux.HandleFunc("/gm/api/settings/money-rewards", server.handleMoneyRewards)
	mux.HandleFunc("/gm/api/daily-rotation", server.handleDailyRotation)
	mux.HandleFunc("/gm/api/activities", server.handleActivities)
	mux.HandleFunc("/gm/api/activities/notice-preview", server.handleActivityNoticePreview)
	mux.HandleFunc("/gm/api/activities/notice", server.handleActivityNotice)
	mux.HandleFunc("/gm/api/lotteries", server.handleLotteries)
	mux.HandleFunc("/gm/api/lotteries/template", server.handleLotteryTemplate)
	mux.HandleFunc("/gm/api/lotteries/switch", server.handleCardLotterySwitch)
	mux.HandleFunc("/gm/api/activities/boss-catalog", server.handleActivityBossCatalog)
	mux.HandleFunc("/gm/api/activities/adventure-template", server.handleActivityAdventureTemplate)
	mux.HandleFunc("/gm/api/activities/history", server.handleActivityHistory)
	mux.HandleFunc("/gm/api/activities/transactions", server.handleActivityTransactions)
	mux.HandleFunc("/gm/api/chat-filter", server.handleChatFilter)
	mux.HandleFunc("/gm/api/registration-reward", server.handleRegistrationReward)
	mux.HandleFunc("/gm/api/registrations", server.handleRegistrations)
	mux.HandleFunc("/gm/api/registrations/", server.handleRegistrationReview)
	mux.HandleFunc("/gm/api/accounts", server.handleAccounts)
	mux.HandleFunc("/gm/api/accounts/identities", server.handleIdentityBatch)
	mux.HandleFunc("/gm/api/accounts/", server.handleAccount)
	mux.HandleFunc("/gm/api/items", server.handleItems)
	mux.HandleFunc("/gm/api/items/", server.handleItemImage)
	mux.HandleFunc("/gm/api/pets", server.handlePets)
	mux.HandleFunc("/gm/api/pet-models/", server.handlePetModelImage)
	mux.HandleFunc("/gm/api/broadcast", server.handleBroadcast)
	mux.HandleFunc("/gm/api/rewards", server.handleRewards)
	mux.HandleFunc("/gm/api/broadcast/history", server.handleBroadcastHistory)
	mux.HandleFunc("/gm/api/rewards/history", server.handleRewardHistory)
	mux.HandleFunc("/gm/api/penalties", server.handlePenalties)
	mux.HandleFunc("/gm/api/ip-bans", server.handleIPBans)
	mux.HandleFunc("/gm/api/rankings", server.handleRankings)
	mux.HandleFunc("/gm/api/newbie-roles", server.handleNewbieRoles)
	mux.HandleFunc("/gm/api/patrol/authority", server.handlePatrolAuthority)
	mux.HandleFunc("/gm/api/patrol/actions", server.handlePatrolActions)
	mux.HandleFunc("/gm/", server.handleStatic)
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "/gm/", http.StatusTemporaryRedirect)
	})
	root := http.NewServeMux()
	root.HandleFunc("/api/login-notice", server.handlePublicLoginNotice)
	server.RegisterActivityContentRoutes(mux, root)
	// 机器人内部接口不走 GM Basic 认证，用 X-Internal-Token 自行鉴权。
	root.HandleFunc("/gm/api/qq-activation", server.handleQQActivation)
	root.Handle("/", server.authentication(server.securityHeaders(mux)))
	return root
}

func (server *Server) handlePatrolAuthority(writer http.ResponseWriter, request *http.Request) {
	if server.store == nil {
		writeError(writer, http.StatusServiceUnavailable, "巡查权限服务未启用")
		return
	}
	switch request.Method {
	case http.MethodGet:
		uin64, err := strconv.ParseUint(request.URL.Query().Get("uin"), 10, 32)
		if err != nil || uin64 == 0 {
			writeError(writer, http.StatusBadRequest, "账号无效")
			return
		}
		authority, err := server.store.Authority(request.Context(), uint32(uin64))
		if err != nil {
			writeStoreError(writer, err)
			return
		}
		moderation, err := server.store.ManualModeration(request.Context(), uint32(uin64))
		if err != nil {
			writeStoreError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"uin": uint32(uin64), "authority": authority, "moderation": moderation})
	case http.MethodPut:
		var input struct {
			UIN       uint32                `json:"uin"`
			Authority persistence.Authority `json:"authority"`
		}
		if !decodeJSONBody(writer, request, &input) {
			return
		}
		if input.UIN == 0 || !input.Authority.Valid() {
			writeError(writer, http.StatusBadRequest, "账号或权限无效")
			return
		}
		if _, err := server.store.Load(request.Context(), input.UIN); err != nil {
			writeStoreError(writer, err)
			return
		}
		if err := server.store.SetAuthority(request.Context(), input.UIN, input.Authority); err != nil {
			writeStoreError(writer, err)
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"uin": input.UIN, "authority": input.Authority})
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut)
	}
}

func (server *Server) handlePatrolActions(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	limit := 100
	if raw := request.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	actions, err := server.store.ModerationActions(request.Context(), limit)
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"actions": actions})
}

func (server *Server) handleProgression(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"identities":        game.ManagedIdentities(),
		"competitive_ranks": game.CompetitiveRanks(),
		"adventure_ranks":   game.AdventureRanks(),
		// The positive lifetime cap and the debt floor are separate: only the
		// former was raised, so the edit form must not accept a deeper debt.
		"adventure_max_points": game.MaxAdventureExperience,
		"adventure_min_points": game.MinAdventureExperience,
	})
}

type settingsUpdateRequest struct {
	ClientRegistrationEnabled         *bool                `json:"client_registration_enabled"`
	ClientRegistrationDisabledMessage *string              `json:"client_registration_disabled_message"`
	RegistrationMode                  *string              `json:"registration_mode"`
	RegistrationDirectMessage         *string              `json:"registration_direct_message"`
	RegistrationApprovalMessage       *string              `json:"registration_approval_message"`
	RegistrationIPLimit               *int                 `json:"registration_ip_limit"`
	RegistrationInitial               *RegistrationInitial `json:"registration_initial"`
	CompetitiveExperienceExtra        *float64             `json:"competitive_experience_extra"`
	AdventureExperienceExtra          *float64             `json:"adventure_experience_extra"`
	ExperienceMultiplier              *float64             `json:"experience_multiplier"`
	CourageExperienceMultiplier       *float64             `json:"courage_experience_multiplier"`
	CompetitiveBossSmallPointCap      *uint32              `json:"competitive_boss_small_point_cap"`
	CompetitiveBossLargePointCap      *uint32              `json:"competitive_boss_large_point_cap"`
	CompetitiveOrdinaryPointCap       *uint32              `json:"competitive_ordinary_point_cap"`
	CompetitiveDailyPointCap          *uint32              `json:"competitive_daily_point_cap"`
	CompetitiveDailyExperienceBase    *uint32              `json:"competitive_daily_experience_base"`
	CompetitiveDailyMode              *uint32              `json:"competitive_daily_mode"`
}

func (server *Server) handleSettings(writer http.ResponseWriter, request *http.Request) {
	if server.settings == nil {
		writeInternalError(writer, fmt.Errorf("GM settings store is unavailable"))
		return
	}
	switch request.Method {
	case http.MethodGet:
		writeJSON(writer, http.StatusOK, server.settings.Snapshot())
	case http.MethodPut:
		var input settingsUpdateRequest
		if !decodeJSONBody(writer, request, &input) {
			return
		}
		settings := server.settings.Snapshot()
		if input.ClientRegistrationEnabled != nil {
			settings.ClientRegistrationEnabled = *input.ClientRegistrationEnabled
			if *input.ClientRegistrationEnabled {
				settings.RegistrationMode = RegistrationDirect
			} else {
				settings.RegistrationMode = RegistrationClosed
			}
		}
		if input.RegistrationMode != nil {
			settings.RegistrationMode = *input.RegistrationMode
		}
		if input.RegistrationDirectMessage != nil {
			settings.RegistrationDirectMessage = *input.RegistrationDirectMessage
		}
		if input.RegistrationApprovalMessage != nil {
			settings.RegistrationApprovalMessage = *input.RegistrationApprovalMessage
		}
		if input.RegistrationIPLimit != nil {
			settings.RegistrationIPLimit = *input.RegistrationIPLimit
		}
		if input.RegistrationInitial != nil {
			settings.RegistrationInitial = *input.RegistrationInitial
		}
		if input.CompetitiveExperienceExtra != nil {
			settings.CompetitiveExperienceExtra = input.CompetitiveExperienceExtra
		}
		if input.AdventureExperienceExtra != nil {
			settings.AdventureExperienceExtra = input.AdventureExperienceExtra
		}
		if input.ExperienceMultiplier != nil {
			if *input.ExperienceMultiplier == 0 {
				writeError(writer, http.StatusBadRequest, "experience multiplier must be 0.1–100")
				return
			}
			settings.ExperienceMultiplier = *input.ExperienceMultiplier
		}
		if input.CourageExperienceMultiplier != nil {
			if *input.CourageExperienceMultiplier == 0 {
				writeError(writer, http.StatusBadRequest, "勇气经验倍率不能为0")
				return
			}
			settings.CourageExperienceMultiplier = *input.CourageExperienceMultiplier
		}
		if input.CompetitiveBossSmallPointCap != nil {
			if *input.CompetitiveBossSmallPointCap == 0 {
				writeError(writer, http.StatusBadRequest, "competitive Boss small point cap must be 1–1000000")
				return
			}
			settings.CompetitiveBossSmallPointCap = *input.CompetitiveBossSmallPointCap
		}
		if input.CompetitiveBossLargePointCap != nil {
			if *input.CompetitiveBossLargePointCap == 0 {
				writeError(writer, http.StatusBadRequest, "competitive Boss large point cap must be 1–1000000")
				return
			}
			settings.CompetitiveBossLargePointCap = *input.CompetitiveBossLargePointCap
		}
		if input.CompetitiveOrdinaryPointCap != nil {
			if *input.CompetitiveOrdinaryPointCap == 0 {
				writeError(writer, http.StatusBadRequest, "competitive ordinary point cap must be 1–1000000")
				return
			}
			settings.CompetitiveOrdinaryPointCap = *input.CompetitiveOrdinaryPointCap
		}
		if input.CompetitiveDailyPointCap != nil {
			if *input.CompetitiveDailyPointCap == 0 {
				writeError(writer, http.StatusBadRequest, "competitive daily point cap must be 1–1000000000")
				return
			}
			settings.CompetitiveDailyPointCap = *input.CompetitiveDailyPointCap
		}
		if input.CompetitiveDailyExperienceBase != nil {
			if *input.CompetitiveDailyExperienceBase == 0 {
				writeError(writer, http.StatusBadRequest, "每日最终经验基数必须为10–10000000")
				return
			}
			settings.CompetitiveDailyExperienceBase = *input.CompetitiveDailyExperienceBase
		}
		if input.CompetitiveDailyMode != nil {
			settings.CompetitiveDailyMode = *input.CompetitiveDailyMode
		}
		if input.ClientRegistrationDisabledMessage != nil {
			settings.ClientRegistrationDisabledMessage = *input.ClientRegistrationDisabledMessage
		}
		if err := server.settings.UpdateGeneralSettings(settings, GeneralExperienceUpdate{Multiplier: input.ExperienceMultiplier, Extra: input.CompetitiveExperienceExtra, AdventureExtra: input.AdventureExperienceExtra, CourageMultiplier: input.CourageExperienceMultiplier, DailyMode: input.CompetitiveDailyMode, DailyBase: input.CompetitiveDailyExperienceBase}); err != nil {
			if errors.Is(err, ErrInvalidSettings) {
				writeError(writer, http.StatusBadRequest, err.Error())
			} else {
				writeInternalError(writer, err)
			}
			return
		}
		writeJSON(writer, http.StatusOK, server.settings.Snapshot())
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut)
	}
}

func (server *Server) handleRegistrations(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	if server.store == nil {
		writeInternalError(writer, fmt.Errorf("player store is unavailable"))
		return
	}
	requests, err := server.store.PendingRegistrations(request.Context())
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"requests": requests})
}

func (server *Server) handleRegistrationReview(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodPost)
		return
	}
	if server.store == nil {
		writeInternalError(writer, fmt.Errorf("player store is unavailable"))
		return
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/gm/api/registrations/"), "/")
	if len(parts) != 2 || (parts[1] != "approve" && parts[1] != "reject") {
		http.NotFound(writer, request)
		return
	}
	value, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil || value == 0 {
		writeError(writer, http.StatusBadRequest, "无效账号")
		return
	}
	err = server.store.ReviewRegistration(request.Context(), uint32(value), parts[1] == "approve")
	if errors.Is(err, persistence.ErrRegistrationNotPending) {
		writeError(writer, http.StatusConflict, "申请不存在或已处理")
		return
	}
	if errors.Is(err, persistence.ErrAccountExists) {
		writeError(writer, http.StatusConflict, "账号已存在")
		return
	}
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true})
}

// handleQQActivation serves the internal endpoints used by the QQ group bot.
// GET reports the review status of the registration request filed under the QQ
// number in the "uin" query parameter ("none", "pending", "approved", or
// "rejected"); POST approves the pending request for the QQ number in the JSON
// body. All activation policy (level requirements, reply wording) lives in the
// bot; these endpoints only expose the stored registration state. They
// authenticate with the X-Internal-Token header instead of GM credentials and
// stay disabled until the QQT_QQBOT_TOKEN environment variable is set.
func (server *Server) handleQQActivation(writer http.ResponseWriter, request *http.Request) {
	if token := os.Getenv("QQT_QQBOT_TOKEN"); token == "" || request.Header.Get("X-Internal-Token") != token {
		writeError(writer, http.StatusForbidden, "forbidden")
		return
	}
	if server.store == nil {
		writeInternalError(writer, fmt.Errorf("player store is unavailable"))
		return
	}
	switch request.Method {
	case http.MethodGet:
		uin64, err := strconv.ParseUint(request.URL.Query().Get("uin"), 10, 32)
		if err != nil || uin64 == 0 {
			writeJSON(writer, http.StatusOK, map[string]any{"status": "none"})
			return
		}
		status, err := server.store.RegistrationStatus(request.Context(), uint32(uin64))
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		if status == "" {
			status = "none"
		}
		writeJSON(writer, http.StatusOK, map[string]any{"status": status})
	case http.MethodPost:
		var input struct {
			QQ int64 `json:"qq"`
		}
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.QQ <= 0 || input.QQ > 0xFFFFFFFF {
			writeJSON(writer, http.StatusOK, map[string]any{"ok": false, "reason": "invalid"})
			return
		}
		if err := server.store.ReviewRegistration(request.Context(), uint32(input.QQ), true); err != nil {
			reason := "store_error"
			if errors.Is(err, persistence.ErrRegistrationNotPending) {
				reason = "not_pending"
			} else if errors.Is(err, persistence.ErrAccountExists) {
				reason = "account_exists"
			}
			writeJSON(writer, http.StatusOK, map[string]any{"ok": false, "reason": reason})
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{"ok": true})
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPost)
	}
}

func (server *Server) authentication(next http.Handler) http.Handler {
	if server.credentials == nil {
		return next
	}
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		authorization := request.Header.Get("Authorization")
		// Reject an oversized header before hashing or base64 decoding: a
		// multi-kilobyte credential would otherwise be amplified into a full
		// PBKDF2 derivation.
		if len(authorization) > gmMaxAuthorizationBytes {
			server.rejectGMAuth(writer, request, "credential_too_large")
			return
		}
		authorizationKey := sha256.Sum256([]byte(authorization))
		now := time.Now()
		if server.authGuard.cached(authorizationKey, now) {
			next.ServeHTTP(writer, request)
			return
		}
		// Per-source failure budget and the process-wide attempt rate run
		// before decoding or deriving anything.
		host := remoteHost(request.RemoteAddr)
		if !server.authGuard.allowAttempt(host, now) {
			server.rejectGMAuth(writer, request, "attempt_rate")
			return
		}
		username, password, ok := request.BasicAuth()
		if !ok {
			server.authGuard.recordFailure(host, now)
			server.rejectGMAuth(writer, request, "missing_basic_auth")
			return
		}
		// Bound the decoded credential shape too; Verify derives only after
		// these limits pass.
		if validateUsernamePassword(username, password) != nil {
			server.authGuard.recordFailure(host, now)
			server.rejectGMAuth(writer, request, "credential_shape")
			return
		}
		if !server.authGuard.acquire() {
			server.rejectGMAuth(writer, request, "verification_busy")
			return
		}
		server.authVerifyAttempts.Add(1)
		accepted := server.credentials.Verify(username, password)
		server.authGuard.release()
		if !accepted {
			server.authGuard.recordFailure(host, now)
			server.rejectGMAuth(writer, request, "wrong_credentials")
			return
		}
		server.authGuard.remember(authorizationKey, now)
		next.ServeHTTP(writer, request)
	})
}

// rejectGMAuth reports a bounded, aggregated diagnostic and answers before any
// database or expensive verification work. Polling endpoints keep returning
// 401 so the dashboard can clear stale account data; budget rejections return
// 429 so a browser retries instead of prompting for a password.
func (server *Server) rejectGMAuth(writer http.ResponseWriter, request *http.Request, reason string) {
	server.authRejections.Add(1)
	writer.Header().Set("Cache-Control", "no-store")
	if reason == "attempt_rate" || reason == "verification_busy" || reason == "credential_too_large" || reason == "credential_shape" {
		writer.Header().Set("Retry-After", "2")
		writeError(writer, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后再试")
		return
	}
	switch request.URL.Path {
	case "/gm/api/enforcement-notifications", "/gm/api/minimum-victory-pending":
		// Polling must receive the 401 so the page can clear stale account
		// data. A Basic challenge instead suspends browser fetch for login.
	default:
		writer.Header().Set("WWW-Authenticate", `Basic realm="QQTang GM", charset="UTF-8"`)
	}
	writeError(writer, http.StatusUnauthorized, "需要 GM 管理员账号和密码")
}

// remoteHost strips the port from an HTTP remote address. It never reads
// X-Forwarded-For: a forwarded header is client-controlled and must not select
// a rate-limit bucket or an address ban.
func remoteHost(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	return host
}

func (server *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("X-Frame-Options", "DENY")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		if isMutation(request.Method) && !sameOrigin(request) {
			writeError(writer, http.StatusForbidden, "拒绝跨站修改请求")
			return
		}
		next.ServeHTTP(writer, request)
	})
}

func isMutation(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

func sameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && strings.EqualFold(parsed.Host, request.Host)
}

func (server *Server) handleStatic(writer http.ResponseWriter, request *http.Request) {
	// The GM UI is local and small. Revalidate its shell on every navigation so
	// a rebuilt embedded frontend cannot keep referring to an obsolete image
	// revision after resource restoration.
	writer.Header().Set("Cache-Control", "no-cache")
	if request.URL.Path == "/gm/" {
		clone := request.Clone(request.Context())
		clone.URL.Path = "/"
		server.static.ServeHTTP(writer, clone)
		return
	}
	clone := request.Clone(request.Context())
	clone.URL.Path = strings.TrimPrefix(request.URL.Path, "/gm")
	server.static.ServeHTTP(writer, clone)
}

func (server *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"ok": true, "service": "QQ堂本地 GM 工具", "item_count": len(server.items),
		"pet_type_count": len(server.petCatalog.Definitions), "unmapped_pet_model_count": len(server.petCatalog.UnmappedModels),
		"auth_verify_attempts": server.authVerifyAttempts.Load(), "auth_rejections": server.authRejections.Load(),
		"time_utc": time.Now().UTC().Format(time.RFC3339),
	})
}

func (server *Server) handleOnlineUsers(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	users := make([]OnlineUser, 0)
	if server.onlineUsers != nil {
		users = append(users, server.onlineUsers()...)
	}
	byUIN := make(map[uint32]OnlineUser, len(users))
	hidden, err := server.store.PermanentBannedUINs(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	for _, user := range users {
		if _, banned := hidden[user.UIN]; banned {
			continue
		}
		byUIN[user.UIN] = user
	}
	users = users[:0]
	for _, user := range byUIN {
		users = append(users, user)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].UIN < users[j].UIN })
	// q filters by UIN, nickname, or room number substring and is applied before
	// paging so count and total_pages cover the whole filtered set.
	if search := strings.TrimSpace(request.URL.Query().Get("q")); search != "" {
		needle := strings.ToLower(search)
		filtered := make([]OnlineUser, 0, len(users))
		for _, user := range users {
			if strings.Contains(strings.ToLower(user.Nickname), needle) ||
				strings.Contains(strconv.FormatUint(uint64(user.UIN), 10), needle) ||
				strings.Contains(strconv.FormatUint(uint64(user.RoomID), 10), needle) {
				filtered = append(filtered, user)
			}
		}
		users = filtered
	}
	page, size := 1, 50
	if value, err := strconv.Atoi(request.URL.Query().Get("page")); err == nil && value > 0 {
		page = value
	}
	if value, err := strconv.Atoi(request.URL.Query().Get("page_size")); err == nil && value > 0 {
		size = min(value, 100)
	}
	count := len(users)
	pages := (count + size - 1) / size
	page = min(page, max(1, pages))
	start := min((page-1)*size, count)
	users = users[start:min(start+size, count)]
	uins := make([]uint32, len(users))
	for i, user := range users {
		uins[i] = user.UIN
	}
	labels, err := server.store.LoadPlayerLabels(request.Context(), uins)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	for i := range users {
		if label, ok := labels[users[i].UIN]; ok {
			users[i].Nickname = label.Nickname
			if users[i].PlayerID == 0 {
				users[i].PlayerID = label.PlayerID
			}
		}
	}
	writeJSON(writer, http.StatusOK, map[string]any{
		"count": count, "page": page, "page_size": size, "total_pages": pages, "users": users,
	})
}

func (server *Server) handleAccounts(writer http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		server.listAccounts(writer, request)
	case http.MethodPost:
		server.createAccount(writer, request)
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPost)
	}
}

func (server *Server) listAccounts(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()

	// 解析分页参数
	page := 1
	if pageStr := query.Get("page"); pageStr != "" {
		if p, err := strconv.Atoi(pageStr); err == nil && p > 0 {
			page = p
		}
	}

	pageSize := 20
	if pageSizeStr := query.Get("page_size"); pageSizeStr != "" {
		if ps, err := strconv.Atoi(pageSizeStr); err == nil && ps > 0 && ps <= 100 {
			pageSize = ps
		}
	}

	// 解析过滤参数
	filter := persistence.AccountListFilter{
		Page:                 page,
		PageSize:             pageSize,
		SearchTerm:           query.Get("q"),
		SortBy:               query.Get("sort"),
		Order:                query.Get("order"),
		ExcludePermanentBans: true,
	}
	if rawIdentity := query.Get("identity"); rawIdentity != "" {
		identity, err := strconv.ParseUint(rawIdentity, 10, 32)
		if err != nil {
			writeError(writer, http.StatusBadRequest, "身份筛选无效")
			return
		}
		value := uint32(identity)
		filter.Identity = &value
	}

	if minPointsStr := query.Get("min_points"); minPointsStr != "" {
		if mp, err := strconv.ParseUint(minPointsStr, 10, 32); err == nil {
			v := uint32(mp)
			filter.MinPoints = &v
		}
	}

	if maxPointsStr := query.Get("max_points"); maxPointsStr != "" {
		if mp, err := strconv.ParseUint(maxPointsStr, 10, 32); err == nil {
			v := uint32(mp)
			filter.MaxPoints = &v
		}
	}

	if minDegreeStr := query.Get("min_degree"); minDegreeStr != "" {
		if md, err := strconv.ParseUint(minDegreeStr, 10, 16); err == nil {
			v := uint16(md)
			filter.MinDegree = &v
		}
	}

	if maxDegreeStr := query.Get("max_degree"); maxDegreeStr != "" {
		if md, err := strconv.ParseUint(maxDegreeStr, 10, 16); err == nil {
			v := uint16(md)
			filter.MaxDegree = &v
		}
	}

	// 执行分页查询
	result, err := server.store.ListAccountsPaginated(request.Context(), filter)
	if err != nil {
		writeInternalError(writer, err)
		return
	}

	online := make(map[uint32]struct{})
	type accountWithPresence struct {
		persistence.AccountSummary
		Online        bool   `json:"online"`
		RemoteAddress string `json:"remote_address,omitempty"`
	}
	addresses := make(map[uint32]string)
	if server.onlineUsers != nil {
		for _, user := range server.onlineUsers() {
			online[user.UIN] = struct{}{}
			addresses[user.UIN] = user.RemoteAddress
		}
	}
	accounts := make([]accountWithPresence, len(result.Accounts))
	for i, account := range result.Accounts {
		_, present := online[account.UIN]
		accounts[i] = accountWithPresence{AccountSummary: account, Online: present, RemoteAddress: addresses[account.UIN]}
	}
	writeJSON(writer, http.StatusOK, struct {
		Accounts   []accountWithPresence `json:"accounts"`
		TotalCount int                   `json:"total_count"`
		Page       int                   `json:"page"`
		PageSize   int                   `json:"page_size"`
		TotalPages int                   `json:"total_pages"`
	}{accounts, result.TotalCount, result.Page, result.PageSize, result.TotalPages})
}

func (server *Server) createAccount(writer http.ResponseWriter, request *http.Request) {
	var input createAccountRequest
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	if input.UIN == 0 || input.Gender > 1 {
		writeError(writer, http.StatusBadRequest, "账号必须大于 0，性别只能是 0 或 1")
		return
	}
	nickname := strings.TrimSpace(input.Nickname)
	if nickname == "" {
		writeError(writer, http.StatusBadRequest, "昵称为必填项")
		return
	}
	if err := accountauth.ValidatePassword(input.Password); err != nil {
		writeError(writer, http.StatusBadRequest, "登录密码必须为 6–16 位可打印 ASCII 字符")
		return
	}
	if _, err := server.store.Load(request.Context(), input.UIN); err == nil {
		writeError(writer, http.StatusConflict, "该账号已存在")
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		writeInternalError(writer, err)
		return
	}
	profile := server.seedProfile(input.UIN)
	profile.Nickname = nickname
	profile.Gender = input.Gender
	if err := server.store.CreateAccount(request.Context(), input.UIN, profile, input.Password); err != nil {
		if errors.Is(err, persistence.ErrAccountExists) {
			writeError(writer, http.StatusConflict, "该账号已存在")
			return
		}
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusCreated, input.UIN)
}

func (server *Server) handleAccount(writer http.ResponseWriter, request *http.Request) {
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/gm/api/accounts/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(writer, http.StatusNotFound, "账号路径无效")
		return
	}
	uin64, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil || uin64 == 0 {
		writeError(writer, http.StatusBadRequest, "账号 ID 无效")
		return
	}
	uin := uint32(uin64)
	if len(parts) == 1 {
		server.handleAccountProfile(writer, request, uin)
		return
	}
	if len(parts) == 2 && parts[1] == "reset-collections" {
		server.handleCollectionReset(writer, request, uin)
		return
	}
	if len(parts) == 3 && parts[1] == "inventory" {
		itemID64, parseErr := strconv.ParseUint(parts[2], 10, 16)
		if parseErr != nil || itemID64 == 0 {
			writeError(writer, http.StatusBadRequest, "物品 ID 无效")
			return
		}
		server.handleInventoryItem(writer, request, uin, uint16(itemID64))
		return
	}
	if len(parts) == 3 && parts[1] == "pets" {
		petTypeID64, parseErr := strconv.ParseUint(parts[2], 10, 32)
		if parseErr != nil || petTypeID64 == 0 {
			writeError(writer, http.StatusBadRequest, "宠物类型 ID 无效")
			return
		}
		server.handlePetGrant(writer, request, uin, uint32(petTypeID64))
		return
	}
	if len(parts) == 3 && parts[1] == "pet-instances" {
		petID64, parseErr := strconv.ParseUint(parts[2], 10, 32)
		if parseErr != nil || petID64 == 0 {
			writeError(writer, http.StatusBadRequest, "宠物实例 ID 无效")
			return
		}
		server.handlePetInstance(writer, request, uin, uint32(petID64))
		return
	}
	if len(parts) == 2 && parts[1] == "loadouts" {
		server.handleLoadout(writer, request, uin)
		return
	}
	if len(parts) == 2 && parts[1] == "password" {
		server.handlePassword(writer, request, uin)
		return
	}
	writeError(writer, http.StatusNotFound, "未找到 GM 接口")
}

func (server *Server) handlePassword(writer http.ResponseWriter, request *http.Request, uin uint32) {
	if request.Method != http.MethodPut {
		writeMethodNotAllowed(writer, http.MethodPut)
		return
	}
	if _, err := server.store.Load(request.Context(), uin); err != nil {
		writeStoreError(writer, err)
		return
	}
	var input passwordUpdateRequest
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	if err := server.store.SetPassword(request.Context(), uin, input.Password); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusOK, uin)
}

func (server *Server) handleAccountProfile(writer http.ResponseWriter, request *http.Request, uin uint32) {
	switch request.Method {
	case http.MethodGet:
		server.writeAccount(writer, request.Context(), http.StatusOK, uin)
	case http.MethodPut:
		var input updateAccountRequest
		if !decodeJSONBody(writer, request, &input) {
			return
		}
		_, err := server.players.UpdateProfile(request.Context(), uin, func(profile *game.PlayerProfile) error {
			return applyAccountUpdate(profile, input)
		})
		if errors.Is(err, sql.ErrNoRows) {
			writeStoreError(writer, err)
			return
		}
		if err != nil {
			writeError(writer, http.StatusBadRequest, err.Error())
			return
		}
		// Mode ranks and competitive/adventure points live in the durable
		// profile the online session cached at login. Notify the game server so
		// live sessions reload instead of serving the stale snapshot.
		if input.Identity != nil {
			server.reloadManagedIdentities(request.Context(), uin)
		} else if server.profileReload != nil {
			server.profileReload(uin)
		}
		if input.MarriageLoyalty != nil {
			marriage, _, err := server.store.SetMarriageLoyalty(request.Context(), uin, *input.MarriageLoyalty)
			if errors.Is(err, persistence.ErrMarriageNotFound) {
				writeError(writer, http.StatusBadRequest, "该账号尚未结婚，无法设置亲密度")
				return
			}
			if err != nil {
				writeInternalError(writer, err)
				return
			}
			if server.profileReload != nil {
				server.profileReload(uin)
				if marriage.SpouseUIN != 0 {
					server.profileReload(marriage.SpouseUIN)
				}
			}
		}
		server.writeAccount(writer, request.Context(), http.StatusOK, uin)
	case http.MethodDelete:
		if server.rejectOnlineDestructiveMutation(writer, uin) {
			return
		}
		deleted, err := server.store.Delete(request.Context(), uin)
		if err != nil {
			writeInternalError(writer, err)
			return
		}
		if !deleted {
			writeError(writer, http.StatusNotFound, "账号不存在")
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut, http.MethodDelete)
	}
}

func applyAccountUpdate(profile *game.PlayerProfile, input updateAccountRequest) error {
	if input.Nickname != nil {
		profile.Nickname = strings.TrimSpace(*input.Nickname)
	}
	if input.Gender != nil {
		profile.Gender = *input.Gender
	}
	if input.IconID != nil {
		profile.IconID = *input.IconID
	}
	if input.Identity != nil {
		profile.Identity = *input.Identity
	}
	if input.TutorialCompleted != nil {
		profile.TutorialCompleted = *input.TutorialCompleted
	}
	if input.Points != nil {
		profile.GameInfo.Point = *input.Points
	}
	if input.Honor != nil {
		profile.Honor = *input.Honor
	}
	if input.Money != nil {
		profile.GameInfo.Money = *input.Money
	}
	if input.Degree != nil {
		rank, err := game.CompetitiveRankByDegree(*input.Degree)
		if err != nil {
			return err
		}
		if input.Points == nil {
			profile.GameInfo.Point = rank.MinPoints
		} else if profile.GameInfo.Point < rank.MinPoints || profile.GameInfo.Point > rank.MaxPoints {
			return fmt.Errorf("竞技等级 %d 的积分范围是 %d..%d", rank.Degree, rank.MinPoints, rank.MaxPoints)
		}
		profile.GameInfo.Degree = rank.Degree
	} else if input.Points != nil {
		profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
	}
	if input.AdventurePoints != nil {
		profile.GameInfo.ExtPoint = *input.AdventurePoints
	}
	if input.Wins != nil {
		profile.GameInfo.WinNum = *input.Wins
	}
	if input.Losses != nil {
		profile.GameInfo.LossNum = *input.Losses
	}
	if input.Draws != nil {
		profile.GameInfo.EqualNum = *input.Draws
	}
	if input.BunModeScore != nil {
		game.SetPatternScore(profile, game.PatternGameModeBun, *input.BunModeScore)
	}
	if input.MatchModeScore != nil {
		game.SetPatternScore(profile, game.PatternGameModeMatch, *input.MatchModeScore)
	}
	if input.SculptureModeScore != nil {
		game.SetPatternScore(profile, game.PatternGameModeSculpture, *input.SculptureModeScore)
	}
	return nil
}

func (server *Server) writeAccount(writer http.ResponseWriter, ctx context.Context, status int, uin uint32) {
	profile, err := server.store.Load(ctx, uin)
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	purpleDiamondExpiresUnix, err := server.store.ActivePurpleDiamondExpiry(ctx, uin, time.Now())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	loadouts, err := server.store.LoadEquipment(ctx, uin)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	passwordConfigured, err := server.store.HasPassword(ctx, uin)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	pets, err := server.store.ListPets(ctx, uin)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	marriageView, err := server.marriageViewFor(ctx, uin)
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	inventoryItems := make([]itemView, 0, len(profile.Inventory))
	for _, owned := range profile.Inventory {
		if item, known := server.knownItem(uint32(owned.ItemID)); known {
			inventoryItems = append(inventoryItems, server.itemView(item, profile.GameInfo.RoleID))
		}
	}
	writeJSON(writer, status, accountDetail{
		UIN: uin, Profile: profile, InventoryItems: inventoryItems,
		Loadouts: loadouts, Pets: pets, PasswordConfigured: passwordConfigured,
		Marriage: marriageView, PurpleDiamondExpiresUnix: purpleDiamondExpiresUnix,
	})
}

func (server *Server) marriageViewFor(ctx context.Context, uin uint32) (*marriageView, error) {
	marriage, err := server.store.LoadMarriage(ctx, uin)
	if errors.Is(err, persistence.ErrMarriageNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &marriageView{
		Married:    true,
		Loyalty:    marriage.Loyalty,
		Level:      marriage.Level,
		LevelValue: marriage.LevelValue,
		SpouseUIN:  marriage.SpouseUIN,
	}, nil
}

func (server *Server) handlePetGrant(writer http.ResponseWriter, request *http.Request, uin, petTypeID uint32) {
	if request.Method != http.MethodPut {
		writeMethodNotAllowed(writer, http.MethodPut)
		return
	}
	definition, known := server.petByType[petTypeID]
	if !known && server.activityContent != nil {
		if x, ok := server.activityContent.Pet(petTypeID); ok {
			m := x.Models()
			definition = petcatalog.Definition{PetTypeID: x.ID, Name: x.Name, Assignable: true, Level1ResourceID: m[0], Level4ResourceID: m[1], Level7ResourceID: m[2]}
			known = true
		}
	}
	if !known || !definition.Assignable {
		writeError(writer, http.StatusBadRequest, "当前客户端 PetCfg.ini 没有该宠物类型，不能安全写入账号")
		return
	}
	if _, err := server.players.GrantPet(request.Context(), uin, petTypeID, definition.Name); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusOK, uin)
}

func (server *Server) handlePetInstance(writer http.ResponseWriter, request *http.Request, uin, petID uint32) {
	if request.Method != http.MethodDelete {
		writeMethodNotAllowed(writer, http.MethodDelete)
		return
	}
	if server.rejectOnlineDestructiveMutation(writer, uin) {
		return
	}
	removed, err := server.players.DeletePet(request.Context(), uin, petID)
	if err != nil {
		writeStoreError(writer, err)
		return
	}
	if !removed {
		writeError(writer, http.StatusNotFound, "宠物实例不存在")
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusOK, uin)
}

func (server *Server) handleInventoryItem(writer http.ResponseWriter, request *http.Request, uin uint32, itemID uint16) {
	if _, known := server.knownItem(uint32(itemID)); !known {
		writeError(writer, http.StatusBadRequest, "客户端物品目录中没有该 ID")
		return
	}
	switch request.Method {
	case http.MethodPut:
		var input inventoryUpdateRequest
		if !decodeJSONBody(writer, request, &input) {
			return
		}
		if input.Quantity < 1 || input.Quantity > maxGMInventoryQuantity {
			writeError(writer, http.StatusBadRequest, fmt.Sprintf("道具数量必须在 1 到 %d 之间；移除道具请使用移除操作", maxGMInventoryQuantity))
			return
		}
		if input.AvailablePeriod != nil {
			if err := persistence.ValidateGMItemPeriod(*input.AvailablePeriod); err != nil {
				writeError(writer, http.StatusBadRequest, err.Error())
				return
			}
		}
		input.ItemID = itemID
		if err := server.players.UpdateGMInventoryItem(request.Context(), uin, input); err != nil {
			if errors.Is(err, persistence.ErrInvalidReward) {
				writeError(writer, http.StatusBadRequest, err.Error())
			} else {
				writeStoreError(writer, err)
			}
			return
		}
		if server.profileReload != nil {
			server.profileReload(uin)
		}
		server.writeAccount(writer, request.Context(), http.StatusOK, uin)
	case http.MethodDelete:
		if server.rejectOnlineDestructiveMutation(writer, uin) {
			return
		}
		if err := server.players.SetInventoryItem(request.Context(), uin, game.ItemInfo{ItemID: itemID}); err != nil {
			writeStoreError(writer, err)
			return
		}
		server.writeAccount(writer, request.Context(), http.StatusOK, uin)
	default:
		writeMethodNotAllowed(writer, http.MethodPut, http.MethodDelete)
	}
}

func (server *Server) rejectOnlineDestructiveMutation(writer http.ResponseWriter, uin uint32) bool {
	if server.accountOnline == nil || !server.accountOnline(uin) {
		return false
	}
	writeError(writer, http.StatusConflict, "账号当前在线，请先让对应客户端正常退出")
	return true
}

func (server *Server) handleLoadout(writer http.ResponseWriter, request *http.Request, uin uint32) {
	if request.Method != http.MethodPut {
		writeMethodNotAllowed(writer, http.MethodPut)
		return
	}
	var input loadoutUpdateRequest
	if !decodeJSONBody(writer, request, &input) {
		return
	}
	definition, known := server.equipmentCatalog.Lookup(input.ItemID)
	if !known || definition.Slot != input.Slot || input.RoleID == 0 {
		writeError(writer, http.StatusBadRequest, "角色、装备槽或装扽物品不匹配")
		return
	}
	if err := server.players.ApplyEquipmentChanges(request.Context(), uin, []equipment.Change{{
		RoleID: input.RoleID, Slot: input.Slot, ItemID: input.ItemID, Equipped: input.Equipped,
	}}); err != nil {
		writeError(writer, http.StatusBadRequest, err.Error())
		return
	}
	server.writeAccount(writer, request.Context(), http.StatusOK, uin)
}

func (server *Server) handleItems(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	query := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("q")))
	kind := strings.TrimSpace(request.URL.Query().Get("kind"))
	images := strings.TrimSpace(request.URL.Query().Get("images"))
	if images != "" && images != "local" {
		writeError(writer, http.StatusBadRequest, "图片筛选值无效")
		return
	}
	allItems := server.allItems()
	selectedIDs := map[uint32]bool{}
	if raw := request.URL.Query().Get("ids"); raw != "" {
		parts := strings.Split(raw, ",")
		if len(parts) > 100 {
			writeError(writer, http.StatusBadRequest, "一次最多查询100个物品")
			return
		}
		for _, part := range parts {
			id, err := strconv.ParseUint(part, 10, 32)
			if err != nil || id == 0 {
				writeError(writer, http.StatusBadRequest, "物品编号列表无效")
				return
			}
			selectedIDs[uint32(id)] = true
		}
	}
	materials := request.URL.Query().Get("activity_materials")
	if materials != "" && materials != "1" {
		writeError(writer, http.StatusBadRequest, "活动材料筛选值无效")
		return
	}
	limit := queryInt(request.URL.Query().Get("limit"), 60, 1, 100)
	offset := queryInt(request.URL.Query().Get("offset"), 0, 0, len(allItems))
	preferredRole := byte(queryInt(request.URL.Query().Get("role"), 7, 1, 22))
	filtered := make([]itemView, 0, limit)
	total := 0
	for _, item := range allItems {
		if len(selectedIDs) > 0 && !selectedIDs[item.ID] {
			continue
		}
		if materials == "1" && (item.ID > 65535 || !server.activityMaterial(uint16(item.ID))) {
			continue
		}
		if kind != "" && item.Kind != kind {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(fmt.Sprintf("%d %s %s %s", item.ID, item.Name, item.Description, strings.Join(item.Categories, " "))), query) {
			continue
		}
		if images == "local" {
			if _, hasImage := server.resolveItemImage(item, preferredRole); !hasImage {
				continue
			}
		}
		if total >= offset && len(filtered) < limit {
			filtered = append(filtered, server.itemView(item, preferredRole))
		}
		total++
	}
	kinds := make([]string, 0)
	seenKinds := make(map[string]struct{})
	for _, item := range allItems {
		if _, seen := seenKinds[item.Kind]; seen {
			continue
		}
		seenKinds[item.Kind] = struct{}{}
		kinds = append(kinds, item.Kind)
	}
	sort.Strings(kinds)
	writeJSON(writer, http.StatusOK, map[string]any{"items": filtered, "total": total, "offset": offset, "limit": limit, "kinds": kinds})
}

func (server *Server) handlePets(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	query := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("q")))
	limit := queryInt(request.URL.Query().Get("limit"), 80, 1, 100)
	preferredRole := byte(queryInt(request.URL.Query().Get("role"), 7, 1, 255))
	all := make([]petCatalogView, 0, len(server.petCatalog.Definitions)+len(server.petCatalog.UnmappedModels))
	for _, definition := range server.petCatalog.Definitions {
		view := petCatalogView{
			PetTypeID: definition.PetTypeID, Name: definition.Name, TypeName: definition.Name,
			Level1ResourceID: definition.Level1ResourceID, Level4ResourceID: definition.Level4ResourceID,
			Level7ResourceID: definition.Level7ResourceID, Assignable: definition.Assignable,
			ResourceStatus: definition.ResourceStatus, Source: definition.Source,
		}
		if link, linked := server.petCardByType[definition.PetTypeID]; linked {
			view.Name = link.Name
			view.Description = link.Description
			view.CardItemID = link.ItemID
			view.CardResourceID = link.ResourceID
			view.ImageURL = fmt.Sprintf("/gm/api/items/%d/image", link.ItemID)
			if item, ok := server.itemByID[link.ItemID]; ok {
				_, view.HasImage = server.resolveItemImage(item, preferredRole)
			}
		}
		if !view.HasImage {
			view.ModelImageID = preferredPetModelImage(definition.Level1ResourceID, definition.Level4ResourceID, definition.Level7ResourceID)
			if view.ModelImageID != 0 {
				_, view.HasImage = server.resolvePetModelImage(view.ModelImageID)
				if view.HasImage {
					view.ImageURL = fmt.Sprintf("/gm/api/pet-models/%d/image", view.ModelImageID)
				}
			}
		}
		searchable := fmt.Sprintf("%d %s %s %s %d %d %d %d %d", view.PetTypeID, view.Name, view.TypeName, view.Description,
			view.CardItemID, view.CardResourceID, view.Level1ResourceID, view.Level4ResourceID, view.Level7ResourceID)
		if query == "" || strings.Contains(strings.ToLower(searchable), query) {
			all = append(all, view)
		}
	}
	if server.activityContent != nil {
		if r := server.activityContent.Current(); r != nil {
			for _, x := range r.Catalog.Items {
				if x.Pet == nil {
					continue
				}
				m := x.Models()
				view := petCatalogView{PetTypeID: x.ID, Name: x.Name, TypeName: x.Name, Description: x.DisplayDescription(), CardItemID: x.ID, CardResourceID: x.ID, ImageURL: fmt.Sprintf("/gm/api/items/%d/image", x.ID), HasImage: true, Level1ResourceID: m[0], Level4ResourceID: m[1], Level7ResourceID: m[2], Assignable: true, ResourceStatus: "complete", Source: "published-content"}
				if query == "" || strings.Contains(strings.ToLower(fmt.Sprintf("%d %s %s", x.ID, x.Name, x.DisplayDescription())), query) {
					all = append(all, view)
				}
			}
		}
	}
	for _, model := range server.petCatalog.UnmappedModels {
		view := petCatalogView{
			Name: model.Name, Level4ResourceID: model.JuvenileResourceID, Level7ResourceID: model.AdultResourceID,
			Assignable: false, ResourceStatus: model.ResourceStatus, Source: model.Source, Reason: model.Reason,
		}
		view.ModelImageID = preferredPetModelImage(0, model.JuvenileResourceID, model.AdultResourceID)
		if view.ModelImageID != 0 {
			_, view.HasImage = server.resolvePetModelImage(view.ModelImageID)
			if view.HasImage {
				view.ImageURL = fmt.Sprintf("/gm/api/pet-models/%d/image", view.ModelImageID)
			}
		}
		if query == "" || strings.Contains(strings.ToLower(fmt.Sprintf("%s %d %d", view.Name, view.Level4ResourceID, view.Level7ResourceID)), query) {
			all = append(all, view)
		}
	}
	total := len(all)
	offset := queryInt(request.URL.Query().Get("offset"), 0, 0, total)
	all = all[offset:min(offset+limit, total)]
	writeJSON(writer, http.StatusOK, map[string]any{
		"pets": all, "total": total, "limit": limit, "offset": offset,
		"linked_card_count": len(server.petCatalog.CardLinks),
		"note":              "宠物卡 ItemID 与宠物实体 PetTypeID 是两套编号；已按原客户端配置关联，没有 PetTypeID 映射的模型只读展示。",
	})
}

func (server *Server) itemView(item itemcatalog.Entry, preferredRole byte) itemView {
	image, hasImage := server.resolveItemImage(item, preferredRole)
	appearance, hasAppearance := server.resolveItemAppearance(item, preferredRole)
	view := itemView{
		Entry: item, ImageURL: fmt.Sprintf("/gm/api/items/%d/image", item.ID), HasImage: hasImage, ImageSource: image.source,
		ActivityMaterial: item.ID <= 65535 && server.activityMaterial(uint16(item.ID)),
		HasAppearance:    hasAppearance, AppearanceSource: appearance.source,
		ResourceNamespace: "account-inventory", ResourceKey: accountResourceKey(item), SceneIDCollision: item.ClientSceneFactorySupported,
	}
	switch item.ID {
	case uint32(functionitem.VIPActiveItemID):
		view.Name = "VIP 已生效权益（不可作永久道具奖励）"
		view.Description = "该编号用于已激活的 VIP 权益；发放可使用的卡片请选择 30121（1 日）、30123（3 日）或 30122（7 日）。"
		view.RewardBlockedReason = view.Description
	case uint32(functionitem.VIPOneDayStockID):
		view.Name = "VIP 1 日卡（待使用）"
		view.Description = "领取后在背包点击使用，激活后享有 1 日 VIP 权益；已有 VIP 时不消耗卡片。"
	case uint32(functionitem.VIPSevenDayStockID):
		view.Name = "VIP 7 日卡（待使用）"
		view.Description = "领取后在背包点击使用，激活后享有 7 日 VIP 权益；已有 VIP 时不消耗卡片。"
	case uint32(functionitem.VIPThreeDayStockID):
		view.Name = "VIP 3 日卡（待使用）"
		view.Description = "领取后在背包点击使用，激活后享有 3 日 VIP 权益；已有 VIP 时不消耗卡片。"
	}
	if item.ID <= 0xFFFF {
		if definition, ok := server.equipmentCatalog.Lookup(uint16(item.ID)); ok {
			view.Equipment = true
			view.Slot = definition.Slot
			view.EquipmentID = definition.ID
		}
	}
	return view
}

func (server *Server) handleItemImage(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/gm/api/items/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[1] != "image" {
		writeError(writer, http.StatusNotFound, "物品图片路径无效")
		return
	}
	id64, err := strconv.ParseUint(parts[0], 10, 32)
	item, known := server.knownItem(uint32(id64))
	if err != nil || !known {
		writeError(writer, http.StatusNotFound, "物品不存在")
		return
	}
	preferredRole := byte(queryInt(request.URL.Query().Get("role"), 7, 1, 22))
	appearanceValue := strings.TrimSpace(request.URL.Query().Get("appearance"))
	if appearanceValue != "" && appearanceValue != "0" && appearanceValue != "1" {
		writeError(writer, http.StatusBadRequest, "物品图片展示模式无效")
		return
	}
	appearance := appearanceValue == "1"
	animateValue := strings.TrimSpace(request.URL.Query().Get("animate"))
	if animateValue != "" && animateValue != "0" && animateValue != "1" {
		writeError(writer, http.StatusBadRequest, "物品图片动画模式无效")
		return
	}
	animate := animateValue == "1"
	var imageRef itemImageRef
	var hasImage bool
	if appearance {
		imageRef, hasImage = server.resolveItemAppearance(item, preferredRole)
	}
	if !hasImage {
		imageRef, hasImage = server.resolveItemImage(item, preferredRole)
	}
	server.writeDIMGResponse(writer, fmt.Sprintf("item/%d/%d/%t/%t", item.ID, preferredRole, appearance, animate), imageRef, hasImage, animate, fallbackSVG(item))
}

func (server *Server) handlePetModelImage(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeMethodNotAllowed(writer, http.MethodGet)
		return
	}
	path := strings.Trim(strings.TrimPrefix(request.URL.Path, "/gm/api/pet-models/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || parts[1] != "image" {
		writeError(writer, http.StatusNotFound, "宠物模型图片路径无效")
		return
	}
	id64, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil || id64 == 0 {
		writeError(writer, http.StatusNotFound, "宠物模型不存在")
		return
	}
	modelID := uint32(id64)
	imageRef, hasImage := server.resolvePetModelImage(modelID)
	server.writeDIMGResponse(writer, fmt.Sprintf("pet-model/%d", modelID), imageRef, hasImage, false, fallbackSVG(itemcatalog.Entry{ID: modelID, Kind: "pet-model"}))
}

func (server *Server) writeDIMGResponse(writer http.ResponseWriter, cacheKey string, imageRef itemImageRef, hasImage, animate bool, fallback string) {
	if cached, ok := server.imageCache.Load(cacheKey); ok {
		image := cached.(cachedItemImage)
		writer.Header().Set("Content-Type", image.contentType)
		writer.Header().Set("Cache-Control", "no-store")
		_, _ = writer.Write(image.data)
		return
	}
	if hasImage {
		data, readErr := server.readItemImage(imageRef)
		if readErr == nil {
			var imageData []byte
			contentType := "image/png"
			var decodeErr error
			if imageRef.tightFrame && animate {
				preview, previewErr := itemcatalog.DIMGToPreview(data)
				decodeErr = previewErr
				if previewErr == nil {
					imageData, contentType = preview.Data, preview.ContentType
				}
			} else if imageRef.tightFrame {
				imageData, decodeErr = itemcatalog.DIMGFrameToPNG(data)
			} else {
				imageData, decodeErr = itemcatalog.DIMGToPNG(data)
			}
			if decodeErr == nil {
				server.imageCache.Store(cacheKey, cachedItemImage{data: imageData, contentType: contentType})
				writer.Header().Set("Content-Type", contentType)
				writer.Header().Set("Cache-Control", "no-store")
				_, _ = writer.Write(imageData)
				return
			}
		}
	}
	writer.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	// A missing resource can be restored while the GM service is running. Never
	// let the browser pin this placeholder at the same image URL.
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(writer, fallback)
}

func fallbackSVG(item itemcatalog.Entry) string {
	label := item.Kind
	if label == "" {
		label = "item"
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="72" height="72" viewBox="0 0 72 72"><rect width="72" height="72" rx="16" fill="#eaf5ff"/><path d="M18 21h36v30H18z" fill="#fff" stroke="#78add5" stroke-width="2"/><text x="36" y="39" text-anchor="middle" font-family="sans-serif" font-size="12" fill="#32678d">%d</text><text x="36" y="63" text-anchor="middle" font-family="sans-serif" font-size="7" fill="#6c8da3">%s</text></svg>`, item.ID, html.EscapeString(label))
}

func queryInt(value string, fallback, minimum, maximum int) int {
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	if parsed < minimum {
		return minimum
	}
	if parsed > maximum {
		return maximum
	}
	return parsed
}

func decodeJSONBody(writer http.ResponseWriter, request *http.Request, target any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, 64*1024)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(writer, http.StatusBadRequest, "请求 JSON 无效："+err.Error())
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(writer, http.StatusBadRequest, "请求只能包含一个 JSON 对象")
		return false
	}
	return true
}

func writeStoreError(writer http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(writer, http.StatusNotFound, "账号不存在")
		return
	}
	if errors.Is(err, persistence.ErrPetCapacityReduction) {
		writeError(writer, http.StatusConflict, "现有宠物数量超过移除后的宠物栏上限，请先移除多余宠物")
		return
	}
	if errors.Is(err, persistence.ErrInventoryKindLimitReached) {
		writeError(writer, http.StatusConflict, fmt.Sprintf("背包种类已满，最多 %d 种物品；本次未增加库存", game.MaxInventoryKindCount))
		return
	}
	writeInternalError(writer, err)
}

func (server *Server) handleBroadcast(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodPost)
		return
	}

	if server.broadcast == nil {
		writeError(writer, http.StatusServiceUnavailable, "广播功能未启用")
		return
	}

	var payload struct {
		Message string `json:"message"`
		// Retained only so older GM pages do not fail strict JSON decoding.
		SectionID uint16 `json:"section_id"`
	}

	if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
		writeError(writer, http.StatusBadRequest, "无效的请求数据")
		return
	}

	payload.Message = strings.TrimSpace(payload.Message)
	if payload.Message == "" {
		writeError(writer, http.StatusBadRequest, "消息内容不能为空")
		return
	}

	if utf8.RuneCountInString(payload.Message) > 200 {
		writeError(writer, http.StatusBadRequest, "消息内容过长（最多200字符）")
		return
	}

	if err := server.store.RecordGMBroadcast(request.Context(), server.historyActor(), payload.Message); err != nil {
		writeStoreError(writer, err)
		return
	}
	server.broadcast(payload.Message)

	writeJSON(writer, http.StatusOK, map[string]string{
		"status":  "success",
		"message": "广播发送成功",
	})
}

// 处罚名单（禁言 / 拉黑）
//
// 面板与游戏内「/禁言」「/拉黑」命令共用同一份存档字段（profile.MutedUntil /
// MutedReason 与 profile.BannedUntil / BanReason），所以后台的列表、延长、解除与
// 游戏内执法永远一致：禁言由 muteStatusForSession 在每个聊天包上实时读存档拦截，
// 拉黑在登录握手时读存档拒绝，都不需要重启服务端或让目标重新登录。
type penaltyKind string

const (
	penaltyKindMute penaltyKind = "mute"
	penaltyKindBan  penaltyKind = "ban"
)

// 面板可编辑的上限刻意比游戏内命令更宽（游戏内禁言上限 12 小时、拉黑上限 30 天）：
// 后台的操作者就是服主本人。
const (
	penaltyMaximumMuteHours = 9999
	penaltyMaximumBanDays   = 3650
)

// penaltyEntry 是一条仍在生效的处罚。同一账号同时被禁言和拉黑会出现两条，因为
// 两者独立解除。
type penaltyEntry struct {
	UIN       uint32 `json:"uin"`
	Nickname  string `json:"nickname"`
	Kind      string `json:"kind"`
	Until     int64  `json:"until"`
	Permanent bool   `json:"permanent"`
	Remaining string `json:"remaining"`
	Reason    string `json:"reason"`
	Online    bool   `json:"online"`
}

func (server *Server) handlePenalties(writer http.ResponseWriter, request *http.Request) {
	if server.store == nil {
		writeError(writer, http.StatusServiceUnavailable, "处罚名单服务未启用")
		return
	}
	switch request.Method {
	case http.MethodGet:
		server.listPenalties(writer, request)
	case http.MethodPut:
		server.updatePenalty(writer, request)
	case http.MethodDelete:
		server.liftPenalty(writer, request)
	default:
		writeMethodNotAllowed(writer, http.MethodGet, http.MethodPut, http.MethodDelete)
	}
}

// listPenalties 遍历本地账号并投影游戏服务端自己读取的那份处罚状态，所以面板
// 永远不会和玩家实际遭遇的处罚不一致。
func (server *Server) listPenalties(writer http.ResponseWriter, request *http.Request) {
	uins, err := server.store.ListUINs(request.Context())
	if err != nil {
		writeInternalError(writer, err)
		return
	}
	online := server.onlineUINSet()
	now := time.Now()
	entries := make([]penaltyEntry, 0, len(uins))
	for _, uin := range uins {
		profile, loadErr := server.store.Load(request.Context(), uin)
		if loadErr != nil {
			// 列出与读取之间被删除的账号直接跳过，而不是让整份名单失败。
			continue
		}
		if request.URL.Query().Get("exclude_permanent") == "1" && profile.BanPermanent() {
			continue
		}
		isOnline := server.penaltyTargetOnline(uin, online)
		if profile.MuteActive(now) {
			entries = append(entries, penaltyEntry{
				UIN: uin, Nickname: profile.Nickname, Kind: string(penaltyKindMute),
				Until: profile.MutedUntil, Permanent: profile.MutePermanent(),
				Remaining: profile.MuteRemainingLabel(now), Reason: profile.MutedReason, Online: isOnline,
			})
		}
		if profile.BanActive(now) {
			entries = append(entries, penaltyEntry{
				UIN: uin, Nickname: profile.Nickname, Kind: string(penaltyKindBan),
				Until: profile.BannedUntil, Permanent: profile.BanPermanent(),
				Remaining: profile.BanRemainingLabel(now), Reason: profile.BanReason, Online: isOnline,
			})
		}
	}
	writeJSON(writer, http.StatusOK, map[string]any{"entries": entries})
}

// updatePenalty 调整一条已生效的处罚：延长/缩短剩余时长、改成永久、改写原因。
// 游戏服务端读的是同一批字段，所以改动会在下一句聊天或下一次登录尝试时立刻生效，
// 无需重启。面板允许永久禁言与永久拉黑——游戏内命令刻意拒绝永久拉黑。
func (server *Server) updatePenalty(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		UIN       uint32 `json:"uin"`
		Kind      string `json:"kind"`
		Permanent bool   `json:"permanent"`
		Hours     int    `json:"hours"`
		Days      int    `json:"days"`
		Reason    string `json:"reason"`
	}
	if !decodeJSONBody(writer, request, &body) {
		return
	}
	if body.UIN == 0 {
		writeError(writer, http.StatusBadRequest, "uin 不能为空")
		return
	}
	if !validPenaltyReason(body.Reason) {
		writeError(writer, http.StatusBadRequest, "处罚原因最多 200 字")
		return
	}
	now := time.Now()
	reason := strings.TrimSpace(body.Reason)
	var until int64
	switch penaltyKind(body.Kind) {
	case penaltyKindMute:
		if body.Permanent {
			until = game.MutedUntilForever
		} else {
			if body.Hours < 1 || body.Hours > penaltyMaximumMuteHours {
				writeError(writer, http.StatusBadRequest,
					fmt.Sprintf("禁言时长必须是 1–%d 小时，或勾选永久", penaltyMaximumMuteHours))
				return
			}
			until = now.Add(time.Duration(body.Hours) * time.Hour).Unix()
		}
	case penaltyKindBan:
		if body.Permanent {
			until = game.BannedUntilForever
		} else {
			if body.Days < 1 || body.Days > penaltyMaximumBanDays {
				writeError(writer, http.StatusBadRequest,
					fmt.Sprintf("拉黑时长必须是 1–%d 天，或勾选永久", penaltyMaximumBanDays))
				return
			}
			until = now.AddDate(0, 0, body.Days).Unix()
		}
	default:
		writeError(writer, http.StatusBadRequest, "kind 必须是 mute 或 ban")
		return
	}
	server.penaltyMu.Lock()
	defer server.penaltyMu.Unlock()
	if err := server.players.UpdateStoredProfile(request.Context(), body.UIN, func(profile *game.PlayerProfile) error {
		if penaltyKind(body.Kind) == penaltyKindBan {
			profile.BannedUntil, profile.BanReason = until, reason
		} else {
			profile.MutedUntil, profile.MutedReason = until, reason
		}
		return nil
	}); err != nil {
		writeStoreError(writer, err)
		return
	}
	kicked := 0
	if penaltyKind(body.Kind) == penaltyKindBan {
		if err := server.store.OverrideAdventureGuardBan(request.Context(), body.UIN, until, reason); err != nil {
			writeStoreError(writer, err)
			return
		}
	}
	server.notifyPenaltyChanged(body.UIN)
	if penaltyKind(body.Kind) == penaltyKindBan && server.accountBanChanged != nil {
		kicked = server.accountBanChanged(body.UIN)
	}
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true, "kicked": kicked})
}

// liftPenalty 清空一条处罚的字段对并保存账号。
func (server *Server) liftPenalty(writer http.ResponseWriter, request *http.Request) {
	var body struct {
		UIN  uint32 `json:"uin"`
		Kind string `json:"kind"`
	}
	if !decodeJSONBody(writer, request, &body) {
		return
	}
	if body.UIN == 0 {
		writeError(writer, http.StatusBadRequest, "uin 不能为空")
		return
	}
	switch penaltyKind(body.Kind) {
	case penaltyKindMute:
	case penaltyKindBan:
	default:
		writeError(writer, http.StatusBadRequest, "kind 必须是 mute 或 ban")
		return
	}
	server.penaltyMu.Lock()
	defer server.penaltyMu.Unlock()
	if err := server.players.UpdateStoredProfile(request.Context(), body.UIN, func(profile *game.PlayerProfile) error {
		if penaltyKind(body.Kind) == penaltyKindBan {
			profile.BannedUntil, profile.BanReason = 0, ""
		} else {
			profile.MutedUntil, profile.MutedReason = 0, ""
		}
		return nil
	}); err != nil {
		writeStoreError(writer, err)
		return
	}
	if penaltyKind(body.Kind) == penaltyKindBan {
		if err := server.store.OverrideAdventureGuardBan(request.Context(), body.UIN, 0, ""); err != nil {
			writeStoreError(writer, err)
			return
		}
	}
	server.notifyPenaltyChanged(body.UIN)
	writeJSON(writer, http.StatusOK, map[string]any{"ok": true})
}

func validPenaltyReason(reason string) bool {
	return utf8.ValidString(reason) && utf8.RuneCountInString(strings.TrimSpace(reason)) <= 200
}

// onlineUINSet 收集当前已连接玩家的 UIN，用于在面板上标出正在承受处罚的人。
func (server *Server) onlineUINSet() map[uint32]struct{} {
	result := make(map[uint32]struct{})
	if server.onlineUsers == nil {
		return result
	}
	for _, user := range server.onlineUsers() {
		result[user.UIN] = struct{}{}
	}
	return result
}

// penaltyTargetOnline 先查在线集合，取不到时再退回逐个账号的在线判定，避免把
// 一个确实在线的受罚账号显示成离线。
func (server *Server) penaltyTargetOnline(uin uint32, online map[uint32]struct{}) bool {
	if _, ok := online[uin]; ok {
		return true
	}
	if server.accountOnline != nil {
		return server.accountOnline(uin)
	}
	return false
}

// notifyPenaltyChanged 让游戏服务端把改写后的存档拉进在线会话快照。禁言与拉黑的
// 执法本身每次直读存档，这里只是保持会话快照（玩家资料、大厅列表）同步。
func (server *Server) notifyPenaltyChanged(uin uint32) {
	if server.profileReload != nil {
		server.profileReload(uin)
	}
}

func writeInternalError(writer http.ResponseWriter, err error) {
	writeError(writer, http.StatusInternalServerError, "GM 操作失败："+err.Error())
}

func writeMethodNotAllowed(writer http.ResponseWriter, methods ...string) {
	writer.Header().Set("Allow", strings.Join(methods, ", "))
	writeError(writer, http.StatusMethodNotAllowed, "不支持该请求方法")
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writeJSON(writer, status, map[string]string{"error": message})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}
