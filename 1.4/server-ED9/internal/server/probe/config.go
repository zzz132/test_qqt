package probe

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/game/chatfilter"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
	"qqtang/internal/server/networksetup"
	"qqtang/internal/server/registrationip"
)

// RequestGuardConfig tunes the default-on ingress protection. Every field uses
// the same convention: 0 selects the documented default and a negative value
// disables that layer only. Limits are per observed source (an IP for TCP/HTTP
// and an ip:port for UDP), so a shared NAT is never banned for one member.
// They drop or close the offending request; no account or address is banned.
type RequestGuardConfig struct {
	// Live sockets that have not proven an account identity yet. A claimed
	// UIN (session.authProofUIN) or the QSV1 magic never counts as proof.
	MaxUnauthenticatedTCPConnections   int `json:"max_unauthenticated_tcp_connections,omitempty"`
	MaxUnauthenticatedConnectionsPerIP int `json:"max_unauthenticated_connections_per_ip,omitempty"`
	// Newly accepted sockets per source, so reconnect floods stay bounded.
	NewConnectionsPerMinutePerIP int `json:"new_connections_per_minute_per_ip,omitempty"`
	// Process-wide accept churn backstop for distributed short-lived sockets.
	NewConnectionsPerSecondTotal int `json:"new_connections_per_second_total,omitempty"`
	// Hello, Proof and Register attempts per source before any database or
	// PBKDF2 work.
	LoginAttemptsPerMinutePerIP int `json:"login_attempts_per_minute_per_ip,omitempty"`
	// Concurrent password derivations. A small fraction of the machine is
	// deliberate; the wait queue is capped and excess attempts are rejected.
	MaxConcurrentPasswordVerifications int `json:"max_concurrent_password_verifications,omitempty"`
	// Per connection, split so 256 FPS input never shares a budget with
	// stateful commands or spectator image frames.
	RequestsPerSecondPerConnection         int `json:"requests_per_second_per_connection,omitempty"`
	RequestBytesPerSecondPerConnection     int `json:"request_bytes_per_second_per_connection,omitempty"`
	BusinessRequestsPerSecondPerConnection int `json:"business_requests_per_second_per_connection,omitempty"`
	ScreenRequestsPerSecondPerConnection   int `json:"screen_requests_per_second_per_connection,omitempty"`
	ScreenBytesPerSecondPerConnection      int `json:"screen_bytes_per_second_per_connection,omitempty"`
	// Datagram budgets per observed ip:port plus the aggregate backstop.
	UDPDatagramsPerSecondPerSource int `json:"udp_datagrams_per_second_per_source,omitempty"`
	UDPDatagramsPerSecondTotal     int `json:"udp_datagrams_per_second_total,omitempty"`
	// HTTP requests per source on the GM and public resource listeners.
	HTTPRequestsPerSecondPerSource int `json:"http_requests_per_second_per_source,omitempty"`
	// Concurrent accepted HTTP connections per listener. Headers are also
	// bounded by time, but these caps stop slow-header goroutine growth.
	GMHTTPMaxConnections          int `json:"gm_http_max_connections,omitempty"`
	ContentHTTPMaxConnections     int `json:"content_http_max_connections,omitempty"`
	MobileSpectatorMaxConnections int `json:"mobile_spectator_max_connections,omitempty"`
}

type Config struct {
	RequestGuards       RequestGuardConfig     `json:"request_guards,omitempty"`
	NativeDataHooks     NativeDataHookConfig   `json:"native_data_hooks,omitempty"`
	CaptureRoot         string                 `json:"capture_root"`
	CapturePackets      bool                   `json:"capture_packets,omitempty"`
	CaptureMaxMB        int                    `json:"capture_max_mb,omitempty"`
	LogFile             string                 `json:"log_file"`
	LogFileMaxMB        int                    `json:"log_file_max_mb,omitempty"`
	LogFileBackups      int                    `json:"log_file_backups,omitempty"`
	LogLevel            string                 `json:"log_level,omitempty"`
	ClientRoot          string                 `json:"client_root,omitempty"`
	DatabasePath        string                 `json:"database_path,omitempty"`
	SeedUIN             uint32                 `json:"seed_uin,omitempty"`
	InitialAccounts     []InitialAccountConfig `json:"initial_accounts,omitempty"`
	AdventureRulesPath  string                 `json:"adventure_rules_path,omitempty"`
	RoleRulesPath       string                 `json:"role_rules_path,omitempty"`
	EquipmentSeedsPath  string                 `json:"equipment_seeds_path,omitempty"`
	CombineRecipesPath  string                 `json:"combine_recipes_path,omitempty"`
	BreakEggRewardsPath string                 `json:"break_egg_rewards_path,omitempty"`
	// Old installers preserve administrator JSON. Accept these former paths
	// during upgrades, but always use the rules embedded in the server binary.
	IgnoredLegacyCompetitiveMapRulesPath string `json:"competitive_map_rules_path,omitempty"`
	IgnoredLegacyForgeRulesPath          string `json:"forge_rules_path,omitempty"`
	// ForgeApplySuccessPercent is retained for compatibility with older local
	// server packages. Forge success is now read from the forge rules catalog.
	ForgeApplySuccessPercent   int                    `json:"forge_apply_success_percent,omitempty"`
	ItemImageAliasesPath       string                 `json:"item_image_aliases_path,omitempty"`
	ChatFilterPath             string                 `json:"chat_filter_path,omitempty"`
	NetworkSettingsPath        string                 `json:"network_settings_path,omitempty"`
	GMHTTPAddress              string                 `json:"gm_http_address,omitempty"`
	ActivityContentHTTPAddress string                 `json:"activity_content_http_address,omitempty"`
	GMAuthPath                 string                 `json:"gm_auth_path,omitempty"`
	GMSettingsPath             string                 `json:"gm_settings_path,omitempty"`
	MobileSpectator            *MobileSpectatorConfig `json:"mobile_spectator,omitempty"`
	RequireSpectatorRewards    bool                   `json:"require_spectator_rewards"` // Legacy input; no longer enabled by loaded server configuration.
	DirectoryHall              *DirectoryHallConfig   `json:"directory_hall,omitempty"`
	AdventureRewards           AdventureRewardConfig  `json:"adventure_rewards,omitempty"`
	WelcomeGift                WelcomeGiftConfig      `json:"welcome_gift,omitempty"`
	// Old installations may retain this setting. Accept it during upgrade,
	// but do not use it: pseudo-secondary relay was removed.
	IgnoredLegacyAdventureDelayMS uint32                                   `json:"adventure_pseudo_latency_ms,omitempty"`
	DailyPointRules               DailyPointRules                          `json:"daily_point_rules,omitempty"`
	PetExperienceSeconds          uint32                                   `json:"pet_experience_seconds,omitempty"`
	MultiClientRules              MultiClientRules                         `json:"multi_client,omitempty"`
	CompetitiveBossRewards        map[string][]CompetitiveBossRewardConfig `json:"competitive_boss_rewards,omitempty"`
	CompetitiveAI                 CompetitiveAIConfig                      `json:"competitive_ai,omitempty"`
	ClientCompatibility           ClientCompatibilityConfig                `json:"client_compatibility,omitempty"`
	RegistrationIP                registrationip.Config                    `json:"registration_ip,omitempty"`
	MaxPacketSize                 int                                      `json:"max_packet_bytes"`
	// Emergency compatibility rollback; existing configs enable route compaction.
	DisableRoomPeerRouteCompaction bool `json:"disable_room_peer_route_compaction,omitempty"`
	// Only authenticated, explicitly capable recipients receive smaller envelopes.
	DisableRoomPeerCompression bool `json:"disable_room_peer_compression,omitempty"`
	// Emergency rollback to the original synchronous UDP receive/handle loop.
	DisableUDPReceiveQueue bool `json:"disable_udp_receive_queue,omitempty"`
	// Opt-in authenticated reachability measurement only; never bypasses relay.
	EnableRoomPeerDirectProbe bool `json:"enable_room_peer_direct_probe,omitempty"`
	// Local opt-in NPC presentation protocol; legacy gameplay remains authoritative.
	EnableNPCIntent bool `json:"enable_npc_intent,omitempty"`
	// Per authenticated account, per UTC calendar minute. Zero keeps legacy
	// delivery. Type-2 retries/ACK payloads are packets too; calibrate first.
	RoomPeerInputPacketsPerMinute uint64 `json:"room_peer_input_packets_per_minute,omitempty"`
	// Count and report excess without dropping it while validating a threshold.
	RoomPeerInputLimitObserveOnly bool `json:"room_peer_input_limit_observe_only,omitempty"`
	// Optional bounded input mix/top-account diagnostics, once per >=60s.
	// Reuses existing decode results; does not alter delivery or enable a cap.
	EnableRoomPeerInputObservation bool `json:"enable_room_peer_input_observation,omitempty"`
	// Explicit hard gameplay policy; missing movement coverage never means zero.
	EnableTeamStepBossRule bool `json:"enable_team_step_boss_rule,omitempty"`
	// Optional human-review observations only; never enables automated penalties.
	EnableGameplaySecurityObservation bool `json:"enable_gameplay_security_observation,omitempty"`
	// Test build only: client-reported sample fingerprints and self-target effects.
	EnableSecurityEffectTest bool `json:"enable_security_effect_test,omitempty"`
	// Separately enables the user-confirmed ordinary-adventure HP/time bans.
	EnableAdventureClearGuard bool `json:"enable_adventure_clear_guard,omitempty"`
	// Explicit rollback of inferred gameplay checks and automatic behavior
	// penalties. Transport identity, room isolation and normal accounting remain.
	EnableGameplayCompatibilityMode bool `json:"enable_gameplay_compatibility_mode,omitempty"`
	// Explicitly restore adventure time-based experience deductions while
	// retaining transport/gameplay compatibility and its other sanction gates.
	EnableAdventureExperiencePenalties bool `json:"enable_adventure_experience_penalties,omitempty"`
	// User-approved weekend admission only, limited to the Golden City maps 217
	// (金甲票) and 218 (将军令); other maps, Bosses and the forest keep normal
	// tickets. Omitted keeps existing servers unchanged.
	EnableWeekendFreeTickets bool `json:"enable_weekend_free_tickets,omitempty"`
	// Narrow user-authorized policies. These never restore the suspended
	// observation/admission/HP or other legacy automatic-sanction chains.
	// Evidence-only mode is explicit and mutually exclusive with the old ban.
	// Independent window-v1 evidence/health only; old deployments remain opt-out.
	EnableMemoryWindowMonitor bool `json:"enable_memorywindow_monitor,omitempty"`
	// Independent v2 full-instruction evidence only. Zero values keep it off.
	EnableMemoryWindowV2Monitor bool `json:"enable_memorywindow_v2_monitor,omitempty"`
	// Legacy singleton compatibility is exclusive with the new bounded table.
	MemoryWindowV2ApprovedCatalogSHA256 string                         `json:"memorywindow_v2_approved_catalog_sha256,omitempty"`
	MemoryWindowV2ApprovedCatalogs      MemoryWindowV2CatalogApprovals `json:"memorywindow_v2_approved_catalogs,omitempty"`
	EnableIntegrity15Monitor            bool                           `json:"enable_integrity15_monitor,omitempty"`
	EnableIntegrity15DirectBan          bool                           `json:"enable_integrity15_direct_ban,omitempty"`
	EnableMinimumVictoryPenalty         bool                           `json:"enable_minimum_victory_penalty,omitempty"`
	// Restore continuous lobby-card pushes to players inside rooms if needed.
	DisableRoomLobbyLazyUpdates bool `json:"disable_room_lobby_lazy_updates,omitempty"`
	// Roll back only the worker scheduling; durable receipts/outbox remain readable.
	DisableCompetitiveSettlementWorkers bool `json:"disable_competitive_settlement_workers,omitempty"`
	IdleTimeoutMS                       int  `json:"idle_timeout_ms"`
	// Zero preserves old JSON while enabling bounded TCP ingress defaults.
	MaxTCPConnections int                 `json:"max_tcp_connections,omitempty"`
	TCPFrameTimeoutMS int                 `json:"tcp_frame_timeout_ms,omitempty"`
	PlayerProfile     *game.PlayerProfile `json:"player_profile,omitempty"`
	Listeners         []ListenerConfig    `json:"listeners"`

	NetworkSettings        networksetup.Settings   `json:"-"`
	GMCredentials          *gmserver.Credentials   `json:"-"`
	GMSettings             *gmserver.SettingsStore `json:"-"`
	ChatFilter             *chatfilter.Filter      `json:"-"`
	ChatFilterPathExplicit bool                    `json:"-"` // Strict legacy import on the first DB-backed launch only.
}

func (config *Config) applyDiagnosticDefaults() {
	if config.CaptureRoot == "" {
		config.CaptureRoot = "runtime/captures"
	}
	if config.CaptureMaxMB == 0 {
		config.CaptureMaxMB = 64
	}
	if config.LogFileMaxMB == 0 {
		config.LogFileMaxMB = 16
	}
	if config.LogFileBackups == 0 {
		config.LogFileBackups = 3
	}
	if config.LogLevel == "" {
		config.LogLevel = "info"
	}
}

func (config Config) validateIntegrity15Mode() error {
	if config.EnableIntegrity15Monitor && config.EnableIntegrity15DirectBan {
		return fmt.Errorf("enable_integrity15_monitor and enable_integrity15_direct_ban are mutually exclusive")
	}
	return nil
}

func (config Config) validateDiagnosticSettings() error {
	if config.CaptureMaxMB < 1 || config.CaptureMaxMB > 1024 {
		return fmt.Errorf("capture_max_mb must be between 1 and 1024")
	}
	if config.LogFileMaxMB < 1 || config.LogFileMaxMB > 1024 {
		return fmt.Errorf("log_file_max_mb must be between 1 and 1024")
	}
	if config.LogFileBackups < 1 || config.LogFileBackups > 10 {
		return fmt.Errorf("log_file_backups must be between 1 and 10")
	}
	if config.LogLevel != "info" && config.LogLevel != "debug" {
		return fmt.Errorf("log_level must be info or debug")
	}
	return nil
}

// ClientCompatibilityConfig controls the launcher package gate. A zero
// minimum keeps the pre-gate protocol compatible with older launchers.
type ClientCompatibilityConfig struct {
	MinimumLauncherVersion uint32 `json:"minimum_launcher_version,omitempty"`
	UpdateMessage          string `json:"update_message,omitempty"`
}

// WelcomeGiftConfig is an operator-armed opening campaign. Keeping enabled
// false while preparing a server prevents test logins from consuming the
// once-per-account opening gift before the public launch.
type WelcomeGiftConfig struct {
	Enabled           bool                     `json:"enabled"`
	CampaignID        string                   `json:"campaign_id"`
	Money             uint32                   `json:"money"`
	PetTypeID         uint32                   `json:"pet_type_id"`
	PetName           string                   `json:"pet_name"`
	PurpleDiamondDays uint16                   `json:"purple_diamond_days"`
	Items             []game.ItemInfo          `json:"items"`
	TimedItems        []WelcomeTimedItemConfig `json:"timed_items,omitempty"`
}

type WelcomeTimedItemConfig struct {
	ItemID        uint16 `json:"id"`
	DurationDays  uint16 `json:"duration_days,omitempty"`
	DurationYears uint8  `json:"duration_years,omitempty"`
}

// CompetitiveAIConfig gates the experimental live rule-1 virtual-player
// adapter. Disabled is the zero value and preserves every existing room.
// ModelPath points to the actor artifact selected by Backend. ONNX Runtime
// reads the exported metadata sidecar next to the model and additionally
// requires the shared library; every path is resolved relative to the server
// config file.
type CompetitiveAIConfig struct {
	Enabled           bool   `json:"enabled,omitempty"`
	Backend           string `json:"backend,omitempty"`
	ModelPath         string `json:"model_path,omitempty"`
	MetadataPath      string `json:"metadata_path,omitempty"`
	SharedLibraryPath string `json:"shared_library_path,omitempty"`
	IntraOpThreads    int    `json:"intra_op_threads,omitempty"`
	InterOpThreads    int    `json:"inter_op_threads,omitempty"`
	TickMS            uint32 `json:"tick_ms,omitempty"`
	SearchEnabled     bool   `json:"search_enabled,omitempty"`
}

type DirectoryHallConfig struct {
	ServerIP          string `json:"server_ip"`
	ServerPort        uint16 `json:"server_port"`
	ServerUDPPort     uint16 `json:"server_udp_port"`
	ShopServerID      uint32 `json:"shop_server_id,omitempty"`
	ShopServerIP      string `json:"shop_server_ip,omitempty"`
	ShopServerPort    uint16 `json:"shop_server_port,omitempty"`
	ShopServerUDPPort uint16 `json:"shop_server_udp_port,omitempty"`
	DealServerID      uint32 `json:"deal_server_id,omitempty"`
	DealServerIP      string `json:"deal_server_ip,omitempty"`
	DealServerPort    uint16 `json:"deal_server_port,omitempty"`
	DealServerUDPPort uint16 `json:"deal_server_udp_port,omitempty"`
}

func (config DirectoryHallConfig) NativeConfig() (directory.LocalHallNativeConfig, error) {
	native := directory.DefaultLocalHallNativeConfig()
	address, err := netip.ParseAddr(strings.TrimSpace(config.ServerIP))
	if err != nil || !address.Is4() {
		return native, fmt.Errorf("directory_hall.server_ip %q is not IPv4", config.ServerIP)
	}
	if !address.IsLoopback() && !address.IsPrivate() && !address.IsGlobalUnicast() {
		return native, fmt.Errorf("directory_hall.server_ip %q must be a unicast IPv4 address", address)
	}
	if config.ServerPort == 0 || config.ServerUDPPort == 0 {
		return native, fmt.Errorf("directory_hall server ports must be non-zero")
	}
	native.ServerIP = address
	native.ServerPort = config.ServerPort
	native.ServerUDPPort = config.ServerUDPPort
	shopConfigured := config.ShopServerID != 0 || strings.TrimSpace(config.ShopServerIP) != "" || config.ShopServerPort != 0 || config.ShopServerUDPPort != 0
	if shopConfigured {
		if config.ShopServerID == 0 || config.ShopServerPort == 0 || config.ShopServerUDPPort == 0 {
			return native, fmt.Errorf("directory_hall shop server ID and ports must all be non-zero")
		}
		shopAddress := address
		if value := strings.TrimSpace(config.ShopServerIP); value != "" {
			shopAddress, err = netip.ParseAddr(value)
			if err != nil || !shopAddress.Is4() {
				return native, fmt.Errorf("directory_hall.shop_server_ip %q is not IPv4", config.ShopServerIP)
			}
			if !shopAddress.IsLoopback() && !shopAddress.IsPrivate() && !shopAddress.IsGlobalUnicast() {
				return native, fmt.Errorf("directory_hall.shop_server_ip %q must be a unicast IPv4 address", shopAddress)
			}
		}
		native.AdditionalServers = append(native.AdditionalServers, directory.LocalHallServerConfig{
			ServerID: config.ShopServerID, ServerIP: shopAddress,
			ServerPort: config.ShopServerPort, ServerUDPPort: config.ShopServerUDPPort,
		})
	}
	dealConfigured := config.DealServerID != 0 || strings.TrimSpace(config.DealServerIP) != "" || config.DealServerPort != 0 || config.DealServerUDPPort != 0
	if dealConfigured {
		if config.DealServerID == 0 || config.DealServerPort == 0 || config.DealServerUDPPort == 0 {
			return native, fmt.Errorf("directory_hall deal server ID and ports must all be non-zero")
		}
		dealAddress := address
		if value := strings.TrimSpace(config.DealServerIP); value != "" {
			dealAddress, err = netip.ParseAddr(value)
			if err != nil || !dealAddress.Is4() {
				return native, fmt.Errorf("directory_hall.deal_server_ip %q is not IPv4", config.DealServerIP)
			}
			if !dealAddress.IsLoopback() && !dealAddress.IsPrivate() && !dealAddress.IsGlobalUnicast() {
				return native, fmt.Errorf("directory_hall.deal_server_ip %q must be a unicast IPv4 address", dealAddress)
			}
		}
		native.AdditionalServers = append(native.AdditionalServers, directory.LocalHallServerConfig{
			ServerID: config.DealServerID, ServerIP: dealAddress,
			ServerPort: config.DealServerPort, ServerUDPPort: config.DealServerUDPPort,
		})
	}
	return native, nil
}

// AdventureRewardConfig is the explicit local-server score policy for the
// result extension fields. The client adds every FieldValue2 score to its
// adventure growth value; QQT_GAME_RESULT_DATA.Point is a separate field and
// must not be mislabeled as experience.
type AdventureRewardConfig struct {
	NPCKillScore      uint32 `json:"npc_kill_score"`
	PlayerRescueScore uint32 `json:"player_rescue_score"`
	ItemPickupScore   uint32 `json:"item_pickup_score"`
}

// MultiClientRules is the internal-test anti-multi-boxing policy. When
// enabled, a login from an IP that already has another live account is
// recorded as one warning; after WarningsBeforeBan warnings the account is
// banned for BanBase^(ban count) days (first ban BanBase days, then
// BanBase squared, and so on).
type MultiClientRules struct {
	Enabled           bool   `json:"enabled,omitempty"`
	WarningsBeforeBan uint32 `json:"warnings_before_ban,omitempty"`
	BanBase           uint32 `json:"ban_base,omitempty"`
}

// DailyPointRules is the local-server competitive point policy: a flat
// divisor, a short-round anti-farm gate, a per-account daily cap with a
// midnight rollover, and a diminishing rate above the full-rate threshold.
// MinimumRoundSeconds remains a legacy currency-policy input. ShortRoundPoints
// is accepted for config compatibility; competitive XP always requires >=30s.
type DailyPointRules struct {
	PointDivisor        uint32 `json:"point_divisor,omitempty"`
	MinimumRoundSeconds uint32 `json:"minimum_round_seconds,omitempty"`
	ShortRoundPoints    uint32 `json:"short_round_points,omitempty"`
	DailyCap            uint32 `json:"daily_cap,omitempty"`
	FullRatePoints      uint32 `json:"full_rate_points,omitempty"`
	AboveRatePercent    uint32 `json:"above_rate_percent,omitempty"`
}

// CompetitiveBossRewardConfig is a reconstructed server-side BOSS_INFO
// inventory entry. ItemID belongs to the battlefield scene-element namespace,
// not the account inventory namespace. Slice order is significant to the
// native rule-1 random picker and therefore remains explicit in JSON.
// ChancePercent is a deterministic server-side eligibility roll. Zero keeps
// older configurations source-compatible and means 100 percent. Known scene
// rewards use BOSS_INFO.NormalItems; permanent inventory pickups use
// OutfitItems and therefore the lethal path.
type CompetitiveBossRewardConfig struct {
	ItemID        uint32 `json:"item_id"`
	ItemCount     uint16 `json:"item_count"`
	DropTime      uint16 `json:"drop_time,omitempty"`
	ChancePercent uint8  `json:"chance_percent,omitempty"`
}

// InitialAccountConfig describes one account created only while initializing a
// brand-new local database. It is deliberately separate from PlayerProfile:
// these values are never projected over a persisted account at login or while
// entering a room.
type InitialAccountConfig struct {
	UIN      uint32  `json:"uin"`
	Nickname *string `json:"nickname,omitempty"`
	Gender   *byte   `json:"gender,omitempty"`
	IconID   *byte   `json:"icon_id,omitempty"`
	Identity *uint32 `json:"identity,omitempty"`
}

type ListenerConfig struct {
	Name     string         `json:"name"`
	Network  string         `json:"network"`
	Address  string         `json:"address"`
	Response ResponseConfig `json:"response"`

	response []byte
}

type ResponseConfig struct {
	OnConnectHex          string `json:"on_connect_hex,omitempty"`
	AfterReceiveHex       string `json:"after_receive_hex,omitempty"`
	AfterReceiveFile      string `json:"after_receive_file,omitempty"`
	EchoAfterReceive      bool   `json:"echo_after_receive,omitempty"`
	QQTDirectoryResponse  bool   `json:"qqt_directory_response,omitempty"`
	QQTLoginSuccess       bool   `json:"qqt_login_success,omitempty"`
	QQTLoginSuccessCopies int    `json:"qqt_login_success_copies,omitempty"`
	QQTRoomList           bool   `json:"qqt_room_list,omitempty"`
	QQTPlayerList         bool   `json:"qqt_player_list,omitempty"`
	QQTCreateRoomSuccess  bool   `json:"qqt_create_room_success,omitempty"`
	QQTStartGameSuccess   bool   `json:"qqt_start_game_success,omitempty"`
	QQTGameBegin          bool   `json:"qqt_game_begin,omitempty"`
	// QQTAdventureGame is the legacy configuration name retained so older
	// release bundles still load. The handler itself is category-neutral.
	QQTAdventureGame    bool `json:"qqt_adventure_game,omitempty"`
	QQTGameEventRelay   bool `json:"qqt_game_event_relay,omitempty"`
	QQTShopCatalog      bool `json:"qqt_shop_catalog,omitempty"`
	QQTShopType2Session bool `json:"qqt_shop_type2_session,omitempty"`
	MaxSends            int  `json:"max_sends,omitempty"`
}

func (response ResponseConfig) shopEnabled() bool {
	return response.QQTShopCatalog || response.QQTShopType2Session
}

func (response ResponseConfig) gameBeginEnabled() bool {
	return response.QQTGameBegin || response.QQTAdventureGame
}

func (response ResponseConfig) dynamicQQTSession() bool {
	return response.QQTLoginSuccess || response.QQTRoomList || response.QQTPlayerList ||
		response.QQTCreateRoomSuccess || response.QQTStartGameSuccess ||
		response.QQTGameEventRelay || response.gameBeginEnabled() || response.shopEnabled()
}

func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if err := validateMemoryWindowV2ConfigJSON(data); err != nil {
		return Config{}, fmt.Errorf("decode monitoring approval config: %w", err)
	}
	config := Config{}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	// Spectator availability is a viewing feature, not a reward condition.
	// Accept the old field for installer/config compatibility, but also retire
	// an explicitly saved true value so upgrades cannot silently keep zero XP.
	config.RequireSpectatorRewards = false
	// Old installers preserve administrator JSON. Migrate only the former
	// absent/30-second, 0/1-point defaults; don't overwrite custom policies,
	// network endpoints, account storage, or daily caps on upgrade.
	if (config.DailyPointRules.MinimumRoundSeconds == 0 || config.DailyPointRules.MinimumRoundSeconds == 30) && config.DailyPointRules.ShortRoundPoints <= 1 {
		config.DailyPointRules.MinimumRoundSeconds = 30
		config.DailyPointRules.ShortRoundPoints = 2
	}
	if config.CaptureRoot == "" {
		config.CaptureRoot = "runtime/captures"
	}
	config.applyDiagnosticDefaults()
	if config.MaxPacketSize == 0 {
		config.MaxPacketSize = 64 * 1024
	}
	if config.IdleTimeoutMS == 0 {
		config.IdleTimeoutMS = int((5 * time.Minute) / time.Millisecond)
	}
	base := filepath.Dir(path)
	if config.RegistrationIP.RulesPath != "" && !filepath.IsAbs(config.RegistrationIP.RulesPath) {
		config.RegistrationIP.RulesPath = filepath.Join(base, config.RegistrationIP.RulesPath)
	}
	if config.MobileSpectator != nil {
		for _, value := range []*string{&config.MobileSpectator.Certificate, &config.MobileSpectator.PrivateKey} {
			if *value != "" && !filepath.IsAbs(*value) {
				*value = filepath.Join(base, *value)
			}
		}
	}
	if config.ClientRoot == "" {
		config.ClientRoot = filepath.Join(base, "..", "runtime", "client-patched")
	} else if !filepath.IsAbs(config.ClientRoot) {
		config.ClientRoot = filepath.Join(base, config.ClientRoot)
	}
	config.ClientRoot = filepath.Clean(config.ClientRoot)
	if config.CompetitiveAI.Enabled {
		config.CompetitiveAI.Backend = strings.ToLower(strings.TrimSpace(config.CompetitiveAI.Backend))
		if config.CompetitiveAI.Backend == "" {
			config.CompetitiveAI.Backend = "native"
		}
		if config.CompetitiveAI.Backend != "native" && config.CompetitiveAI.Backend != "onnxruntime" {
			return Config{}, fmt.Errorf("competitive_ai.backend %q is unsupported", config.CompetitiveAI.Backend)
		}
		if strings.TrimSpace(config.CompetitiveAI.ModelPath) == "" {
			return Config{}, fmt.Errorf("competitive_ai.model_path is required when live AI is enabled")
		}
		resolveAIPath := func(value string) string {
			if !filepath.IsAbs(value) {
				value = filepath.Join(base, value)
			}
			return filepath.Clean(value)
		}
		config.CompetitiveAI.ModelPath = resolveAIPath(config.CompetitiveAI.ModelPath)
		if config.CompetitiveAI.Backend == "onnxruntime" {
			if strings.TrimSpace(config.CompetitiveAI.MetadataPath) == "" {
				config.CompetitiveAI.MetadataPath = config.CompetitiveAI.ModelPath + ".json"
			} else {
				config.CompetitiveAI.MetadataPath = resolveAIPath(config.CompetitiveAI.MetadataPath)
			}
			if strings.TrimSpace(config.CompetitiveAI.SharedLibraryPath) == "" {
				config.CompetitiveAI.SharedLibraryPath, err = bundledONNXRuntimePath(runtime.GOOS, runtime.GOARCH)
				if err != nil {
					return Config{}, err
				}
			}
			config.CompetitiveAI.SharedLibraryPath = resolveAIPath(config.CompetitiveAI.SharedLibraryPath)
		}
		if config.CompetitiveAI.IntraOpThreads < 0 || config.CompetitiveAI.InterOpThreads < 0 {
			return Config{}, fmt.Errorf("competitive_ai thread counts must be non-negative")
		}
		if config.CompetitiveAI.TickMS == 0 {
			config.CompetitiveAI.TickMS = 100
		}
		if config.CompetitiveAI.TickMS < 20 || config.CompetitiveAI.TickMS > 250 {
			return Config{}, fmt.Errorf("competitive_ai.tick_ms %d is outside 20..250", config.CompetitiveAI.TickMS)
		}
	}
	if err := config.resolveClientDealServerID(); err != nil {
		return Config{}, err
	}
	if config.DatabasePath != "" && !filepath.IsAbs(config.DatabasePath) {
		config.DatabasePath = filepath.Clean(filepath.Join(base, config.DatabasePath))
	}
	if config.AdventureRulesPath != "" && !filepath.IsAbs(config.AdventureRulesPath) {
		config.AdventureRulesPath = filepath.Clean(filepath.Join(base, config.AdventureRulesPath))
	}
	if config.RoleRulesPath != "" && !filepath.IsAbs(config.RoleRulesPath) {
		config.RoleRulesPath = filepath.Clean(filepath.Join(base, config.RoleRulesPath))
	}
	if config.EquipmentSeedsPath != "" && !filepath.IsAbs(config.EquipmentSeedsPath) {
		config.EquipmentSeedsPath = filepath.Clean(filepath.Join(base, config.EquipmentSeedsPath))
	}
	if config.CombineRecipesPath != "" && !filepath.IsAbs(config.CombineRecipesPath) {
		config.CombineRecipesPath = filepath.Clean(filepath.Join(base, config.CombineRecipesPath))
	}
	if config.BreakEggRewardsPath != "" && !filepath.IsAbs(config.BreakEggRewardsPath) {
		config.BreakEggRewardsPath = filepath.Clean(filepath.Join(base, config.BreakEggRewardsPath))
	}
	if config.ItemImageAliasesPath != "" && !filepath.IsAbs(config.ItemImageAliasesPath) {
		config.ItemImageAliasesPath = filepath.Clean(filepath.Join(base, config.ItemImageAliasesPath))
	}
	config.ChatFilterPathExplicit = config.ChatFilterPath != ""
	if config.ChatFilterPath == "" {
		config.ChatFilterPath = filepath.Join(base, "chat-filter.json")
	} else if !filepath.IsAbs(config.ChatFilterPath) {
		config.ChatFilterPath = filepath.Clean(filepath.Join(base, config.ChatFilterPath))
	}
	if config.DatabasePath != "" {
		// A migrated DB must boot even if the old release JSON is missing or
		// corrupt. Import validation happens in the player-runtime bootstrap.
		config.ChatFilter = chatfilter.Default()
	} else if config.ChatFilterPathExplicit {
		config.ChatFilter, err = chatfilter.Load(config.ChatFilterPath)
	} else {
		config.ChatFilter, err = chatfilter.LoadOrDefault(config.ChatFilterPath)
	}
	if err != nil {
		return Config{}, err
	}
	if config.GMAuthPath != "" {
		if !filepath.IsAbs(config.GMAuthPath) {
			config.GMAuthPath = filepath.Clean(filepath.Join(base, config.GMAuthPath))
		}
	}
	if config.GMSettingsPath == "" {
		config.GMSettingsPath = filepath.Join(base, "gm-settings.json")
	} else if !filepath.IsAbs(config.GMSettingsPath) {
		config.GMSettingsPath = filepath.Clean(filepath.Join(base, config.GMSettingsPath))
	}
	gmSettings, settingsErr := gmserver.LoadSettings(config.GMSettingsPath)
	if settingsErr != nil {
		return Config{}, settingsErr
	}
	config.GMSettings = gmSettings
	config.NetworkSettings = networksetup.Default()
	if config.NetworkSettingsPath != "" {
		if !filepath.IsAbs(config.NetworkSettingsPath) {
			config.NetworkSettingsPath = filepath.Clean(filepath.Join(base, config.NetworkSettingsPath))
		}
		settings, loadErr := networksetup.Load(config.NetworkSettingsPath)
		if loadErr != nil {
			return Config{}, loadErr
		}
		config.NetworkSettings = settings
		if !settings.RunsServer() {
			return Config{}, fmt.Errorf("network mode %s does not run a local server; use the client launcher", settings.Mode)
		}
		if err := config.applyNetworkSettings(); err != nil {
			return Config{}, err
		}
	}
	// Loopback GM deliberately needs no credentials. A password becomes
	// mandatory only when the operator explicitly exposes GM to LAN/Internet.
	if config.NetworkSettings.GMRemote && config.GMAuthPath != "" {
		credentials, loadErr := gmserver.LoadCredentials(config.GMAuthPath)
		if loadErr == nil {
			config.GMCredentials = credentials
		} else if !errors.Is(loadErr, os.ErrNotExist) {
			return Config{}, loadErr
		}
	}
	if err := config.validate(base); err != nil {
		return Config{}, err
	}
	return config, nil
}

// resolveClientDealServerID keeps the deal-server advertisement aligned with
// the original client's DLVersion.ini. Shop and deal servers are distinct
// QQTDir candidate classes even when both services share one TCP endpoint:
// GetRandShopServerID reads the shop table, while [deal] dealsvrdid identifies
// the separate deal table. Treating dealsvrdid as ShopServerID leaves the
// native shop table empty and makes the selector return zero.
func (config *Config) resolveClientDealServerID() error {
	if config.DirectoryHall == nil {
		return nil
	}
	hall := config.DirectoryHall
	dealConfigured := hall.DealServerID != 0 || strings.TrimSpace(hall.DealServerIP) != "" ||
		hall.DealServerPort != 0 || hall.DealServerUDPPort != 0
	if !dealConfigured {
		return nil
	}
	path := filepath.Join(config.ClientRoot, "config", "DLVersion.ini")
	contents, err := os.ReadFile(path)
	if err != nil {
		// Explicit IDs remain supported for isolated protocol tests and custom
		// client trees that intentionally omit the original configuration file.
		if hall.DealServerID != 0 && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read client deal-server configuration %s: %w", path, err)
	}
	serverID, err := parseClientDealServerID(contents)
	if err != nil {
		return fmt.Errorf("parse client deal-server configuration %s: %w", path, err)
	}
	if hall.DealServerID != 0 && hall.DealServerID != serverID {
		return fmt.Errorf("directory_hall.deal_server_id %d conflicts with client dealsvrdid %d", hall.DealServerID, serverID)
	}
	hall.DealServerID = serverID
	return nil
}

func parseClientDealServerID(contents []byte) (uint32, error) {
	inDealSection := false
	for _, rawLine := range strings.Split(string(contents), "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if comment := strings.IndexByte(line, ';'); comment >= 0 {
			line = strings.TrimSpace(line[:comment])
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inDealSection = strings.EqualFold(strings.TrimSpace(line[1:len(line)-1]), "deal")
			continue
		}
		if !inDealSection {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "dealsvrdid") {
			continue
		}
		parsed, parseErr := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if parseErr != nil || parsed == 0 {
			return 0, fmt.Errorf("dealsvrdid %q is not a non-zero uint32", strings.TrimSpace(value))
		}
		return uint32(parsed), nil
	}
	return 0, fmt.Errorf("[deal] dealsvrdid is absent")
}

func (config *Config) applyNetworkSettings() error {
	serverAddress, err := config.NetworkSettings.ResolveServerIPv4()
	if err != nil {
		return err
	}
	serverIP := serverAddress.String()
	bindIP := config.NetworkSettings.BindIP()
	for index := range config.Listeners {
		_, port, err := net.SplitHostPort(config.Listeners[index].Address)
		if err != nil {
			return fmt.Errorf("listener %q address: %w", config.Listeners[index].Name, err)
		}
		config.Listeners[index].Address = net.JoinHostPort(bindIP, port)
	}
	if config.DirectoryHall != nil {
		config.DirectoryHall.ServerIP = serverIP
		if config.DirectoryHall.ShopServerID != 0 {
			config.DirectoryHall.ShopServerIP = serverIP
		}
		if config.DirectoryHall.DealServerID != 0 {
			config.DirectoryHall.DealServerIP = serverIP
		}
	}
	if config.ActivityContentHTTPAddress != "" {
		_, port, err := net.SplitHostPort(config.ActivityContentHTTPAddress)
		if err != nil {
			return fmt.Errorf("activity_content_http_address: %w", err)
		}
		config.ActivityContentHTTPAddress = net.JoinHostPort(bindIP, port)
	}
	if config.GMHTTPAddress != "" {
		_, port, err := net.SplitHostPort(config.GMHTTPAddress)
		if err != nil {
			return fmt.Errorf("gm_http_address: %w", err)
		}
		gmHost := "127.0.0.1"
		if config.NetworkSettings.GMRemote {
			gmHost = bindIP
		}
		config.GMHTTPAddress = net.JoinHostPort(gmHost, port)
	}
	return nil
}

func (config *Config) validate(configBase string) error {
	if err := config.validateMemoryWindowV2Catalogs(); err != nil {
		return err
	}
	if err := config.validateIntegrity15Mode(); err != nil {
		return err
	}
	if config.ActivityContentHTTPAddress != "" {
		host, _, err := net.SplitHostPort(config.ActivityContentHTTPAddress)
		if err != nil || net.ParseIP(host) == nil || config.GMHTTPAddress == "" || config.DatabasePath == "" {
			return fmt.Errorf("activity_content_http_address requires an explicit IP, activity database and GM configuration")
		}
	}
	if err := registrationip.Validate(config.RegistrationIP); err != nil {
		return err
	}
	if err := config.validateDiagnosticSettings(); err != nil {
		return err
	}
	if err := config.validateTCPIngressSettings(); err != nil {
		return err
	}
	if err := config.validateRequestGuardSettings(); err != nil {
		return err
	}
	if config.MaxPacketSize < 1 || config.MaxPacketSize > 1024*1024 {
		return fmt.Errorf("max_packet_bytes must be between 1 and 1048576")
	}
	if config.IdleTimeoutMS < 1 || config.IdleTimeoutMS > int((24*time.Hour)/time.Millisecond) {
		return fmt.Errorf("idle_timeout_ms is outside the safe range")
	}
	if len([]byte(config.ClientCompatibility.UpdateMessage)) > int(accountauth.MaxReasonBytes) {
		return fmt.Errorf("client_compatibility.update_message exceeds %d bytes", accountauth.MaxReasonBytes)
	}
	if len(config.Listeners) == 0 {
		return fmt.Errorf("at least one listener is required")
	}
	if config.WelcomeGift.Enabled {
		gift := config.WelcomeGift
		if config.DatabasePath == "" || gift.CampaignID == "" || strings.TrimSpace(gift.CampaignID) != gift.CampaignID || len(gift.CampaignID) > 64 {
			return fmt.Errorf("enabled welcome_gift requires database_path and a 1..64 byte campaign_id")
		}
		if gift.PurpleDiamondDays > 3650 {
			return fmt.Errorf("welcome_gift.purple_diamond_days exceeds 3650")
		}
		if gift.Money > game.MaxGameMoney {
			return fmt.Errorf("welcome_gift.money exceeds client maximum")
		}
		if gift.PetTypeID == 0 && len(gift.Items) == 0 && len(gift.TimedItems) == 0 && gift.PurpleDiamondDays == 0 && gift.Money == 0 {
			return fmt.Errorf("enabled welcome_gift has no rewards")
		}
		seenItems := make(map[uint16]struct{}, len(gift.Items))
		for _, item := range gift.Items {
			if item.ItemID == 0 || item.NumOfItem == 0 {
				return fmt.Errorf("welcome_gift item ID and quantity must be nonzero")
			}
			if _, duplicate := seenItems[item.ItemID]; duplicate {
				return fmt.Errorf("welcome_gift item %d repeats", item.ItemID)
			}
			seenItems[item.ItemID] = struct{}{}
		}
		for _, item := range gift.TimedItems {
			if item.ItemID == 0 || (item.DurationDays == 0) == (item.DurationYears == 0) || item.DurationYears > 50 || item.DurationDays > 3650 {
				return fmt.Errorf("welcome_gift timed item %d requires one valid duration", item.ItemID)
			}
			if _, duplicate := seenItems[item.ItemID]; duplicate {
				return fmt.Errorf("welcome_gift item %d repeats", item.ItemID)
			}
			seenItems[item.ItemID] = struct{}{}
		}
	}
	if config.MultiClientRules.BanBase != 0 && config.MultiClientRules.WarningsBeforeBan == 0 {
		return fmt.Errorf("multi_client ban_base requires warnings_before_ban")
	}
	if config.DailyPointRules.AboveRatePercent > 100 {
		return fmt.Errorf("daily_point_rules above_rate_percent is outside 0..100")
	}
	if config.DailyPointRules.DailyCap != 0 && config.DailyPointRules.FullRatePoints > config.DailyPointRules.DailyCap {
		return fmt.Errorf("daily_point_rules full_rate_points exceeds daily_cap")
	}
	if config.DailyPointRules.AboveRatePercent > 100 {
		return fmt.Errorf("daily_point_rules above_rate_percent is outside 0..100")
	}
	if config.DailyPointRules.DailyCap != 0 && config.DailyPointRules.FullRatePoints > config.DailyPointRules.DailyCap {
		return fmt.Errorf("daily_point_rules full_rate_points exceeds daily_cap")
	}
	if config.PlayerProfile != nil {
		if err := config.PlayerProfile.Validate(); err != nil {
			return err
		}
	}
	if config.SeedUIN != 0 && (config.DatabasePath == "" || config.PlayerProfile == nil) {
		return fmt.Errorf("seed_uin requires database_path and player_profile")
	}
	if config.EquipmentSeedsPath != "" && config.DatabasePath == "" {
		return fmt.Errorf("equipment_seeds_path requires database_path")
	}
	if config.CombineRecipesPath != "" && config.DatabasePath == "" {
		return fmt.Errorf("combine_recipes_path requires database_path")
	}
	if config.BreakEggRewardsPath != "" && config.DatabasePath == "" {
		return fmt.Errorf("break_egg_rewards_path requires database_path")
	}
	for candidateID, rewards := range config.CompetitiveBossRewards {
		if strings.TrimSpace(candidateID) == "" {
			return fmt.Errorf("competitive_boss_rewards contains an empty candidate ID")
		}
		if _, ok := mapdata.LookupCompetitiveBossCandidate(candidateID); !ok {
			return fmt.Errorf("competitive_boss_rewards contains unknown candidate %q", candidateID)
		}
		if _, err := buildCompetitiveBossRewardItems(candidateID, rewards); err != nil {
			return err
		}
	}
	if config.GMHTTPAddress != "" {
		if config.DatabasePath == "" {
			return fmt.Errorf("gm_http_address requires database_path")
		}
		host, _, err := net.SplitHostPort(config.GMHTTPAddress)
		if err != nil {
			return fmt.Errorf("gm_http_address: %w", err)
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return fmt.Errorf("gm_http_address must bind an explicit IPv4 address")
		}
		if !ip.IsLoopback() && config.GMCredentials == nil {
			return fmt.Errorf("non-loopback gm_http_address requires gm_auth_path with valid credentials")
		}
	}
	if config.DirectoryHall != nil {
		if _, err := config.DirectoryHall.NativeConfig(); err != nil {
			return err
		}
	}
	seenInitialAccounts := make(map[uint32]struct{}, len(config.InitialAccounts))
	for index, account := range config.InitialAccounts {
		if config.DatabasePath == "" || config.PlayerProfile == nil {
			return fmt.Errorf("initial_accounts requires database_path and player_profile")
		}
		if account.UIN == 0 {
			return fmt.Errorf("initial_accounts[%d].uin must be non-zero", index)
		}
		if _, duplicate := seenInitialAccounts[account.UIN]; duplicate {
			return fmt.Errorf("initial_accounts contains duplicate UIN %d", account.UIN)
		}
		seenInitialAccounts[account.UIN] = struct{}{}
		if account.Nickname != nil {
			profile := game.DefaultPlayerProfile()
			profile.Nickname = *account.Nickname
			if err := profile.Validate(); err != nil {
				return fmt.Errorf("initial_accounts[%d].nickname: %w", index, err)
			}
		}
		if account.Gender != nil && *account.Gender > 1 {
			return fmt.Errorf("initial_accounts[%d].gender must be 0 or 1", index)
		}
	}
	seen := make(map[string]struct{})
	var shopListeners []*ListenerConfig
	for index := range config.Listeners {
		listener := &config.Listeners[index]
		listener.Network = strings.ToLower(listener.Network)
		if listener.Network != "tcp" && listener.Network != "udp" {
			return fmt.Errorf("listener %q network must be tcp or udp", listener.Name)
		}
		host, _, err := net.SplitHostPort(listener.Address)
		if err != nil {
			return fmt.Errorf("listener %q address: %w", listener.Name, err)
		}
		ip, parseErr := netip.ParseAddr(host)
		allowUnspecified := config.NetworkSettings.Mode == networksetup.ModeLANHost || config.NetworkSettings.Mode == networksetup.ModeRemoteHost
		if parseErr != nil || !ip.Is4() || (!ip.IsLoopback() && !ip.IsPrivate() && !(allowUnspecified && ip.IsUnspecified())) {
			return fmt.Errorf("listener %q has an address not permitted by network mode %s", listener.Name, config.NetworkSettings.Mode)
		}
		key := listener.Network + "/" + listener.Address
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate listener %s", key)
		}
		seen[key] = struct{}{}
		responseModes := 0
		if listener.Response.AfterReceiveHex != "" {
			responseModes++
		}
		if listener.Response.AfterReceiveFile != "" {
			responseModes++
		}
		if listener.Response.EchoAfterReceive {
			responseModes++
		}
		if listener.Response.QQTLoginSuccess || listener.Response.QQTRoomList || listener.Response.QQTPlayerList || listener.Response.QQTCreateRoomSuccess || listener.Response.QQTStartGameSuccess {
			responseModes++
		}
		if responseModes > 1 {
			return fmt.Errorf("listener %q sets multiple after-receive response modes", listener.Name)
		}
		if listener.Response.QQTLoginSuccess && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_login_success is TCP-only", listener.Name)
		}
		if listener.Response.QQTDirectoryResponse {
			if listener.Network != "tcp" {
				return fmt.Errorf("listener %q qqt_directory_response is TCP-only", listener.Name)
			}
			if config.DirectoryHall == nil {
				return fmt.Errorf("listener %q qqt_directory_response requires directory_hall", listener.Name)
			}
			if listener.Response.MaxSends != 0 {
				return fmt.Errorf("listener %q qqt_directory_response is request-gated and must not set probe-only max_sends", listener.Name)
			}
		}
		if listener.Response.QQTLoginSuccessCopies < 0 || listener.Response.QQTLoginSuccessCopies > 4 {
			return fmt.Errorf("listener %q qqt_login_success_copies must be between 0 and 4", listener.Name)
		}
		if listener.Response.QQTLoginSuccessCopies != 0 && !listener.Response.QQTLoginSuccess {
			return fmt.Errorf("listener %q qqt_login_success_copies requires qqt_login_success", listener.Name)
		}
		if listener.Response.QQTRoomList && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_room_list is TCP-only", listener.Name)
		}
		if listener.Response.QQTPlayerList && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_player_list is TCP-only", listener.Name)
		}
		if listener.Response.QQTCreateRoomSuccess && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_create_room_success is TCP-only", listener.Name)
		}
		if listener.Response.QQTStartGameSuccess && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_start_game_success is TCP-only", listener.Name)
		}
		if listener.Response.gameBeginEnabled() && !listener.Response.QQTStartGameSuccess {
			return fmt.Errorf("listener %q qqt_game_begin requires qqt_start_game_success", listener.Name)
		}
		if listener.Response.QQTGameEventRelay && !listener.Response.gameBeginEnabled() {
			return fmt.Errorf("listener %q qqt_game_event_relay requires qqt_game_begin", listener.Name)
		}
		if listener.Response.QQTShopCatalog && listener.Network != "tcp" {
			return fmt.Errorf("listener %q qqt_shop_catalog is TCP-only", listener.Name)
		}
		if listener.Response.QQTShopType2Session && (!listener.Response.QQTLoginSuccess || listener.Network != "tcp") {
			return fmt.Errorf("listener %q qqt_shop_type2_session requires TCP qqt_login_success", listener.Name)
		}
		if listener.Response.QQTShopCatalog || listener.Response.QQTShopType2Session {
			shopListeners = append(shopListeners, listener)
		}
		if listener.Response.MaxSends < 0 || listener.Response.MaxSends > 1000 {
			return fmt.Errorf("listener %q response max_sends must be between 0 and 1000", listener.Name)
		}
		if listener.Response.AfterReceiveHex != "" {
			response, err := hex.DecodeString(strings.Map(func(r rune) rune {
				if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
					return -1
				}
				return r
			}, listener.Response.AfterReceiveHex))
			if err != nil {
				return fmt.Errorf("listener %q response hex: %w", listener.Name, err)
			}
			listener.response = response
		}
		if listener.Response.AfterReceiveFile != "" {
			responsePath := listener.Response.AfterReceiveFile
			if !filepath.IsAbs(responsePath) {
				responsePath = filepath.Join(configBase, responsePath)
			}
			response, err := os.ReadFile(responsePath)
			if err != nil {
				return fmt.Errorf("listener %q response file: %w", listener.Name, err)
			}
			if len(response) > config.MaxPacketSize {
				return fmt.Errorf("listener %q response file exceeds max_packet_bytes", listener.Name)
			}
			listener.response = response
		}
		if listener.Response.OnConnectHex != "" && listener.Network != "tcp" {
			return fmt.Errorf("listener %q on_connect_hex is TCP-only", listener.Name)
		}
		if listener.Response.OnConnectHex != "" {
			response, err := hex.DecodeString(strings.ReplaceAll(listener.Response.OnConnectHex, " ", ""))
			if err != nil {
				return fmt.Errorf("listener %q on-connect response hex: %w", listener.Name, err)
			}
			if len(response) > config.MaxPacketSize {
				return fmt.Errorf("listener %q on-connect response exceeds max_packet_bytes", listener.Name)
			}
			listener.Response.OnConnectHex = hex.EncodeToString(response)
		}
	}
	if len(shopListeners) != 0 {
		if len(shopListeners) != 1 || !shopListeners[0].Response.QQTShopCatalog || !shopListeners[0].Response.QQTShopType2Session {
			return fmt.Errorf("native shop requires one TCP listener combining type-3 catalog and type-2 session traffic")
		}
		if config.DirectoryHall == nil || config.DirectoryHall.ShopServerID == 0 {
			return fmt.Errorf("native shop listener requires directory_hall shop server configuration")
		}
		_, shopPort, _ := net.SplitHostPort(shopListeners[0].Address)
		if shopPort != fmt.Sprint(config.DirectoryHall.ShopServerPort) {
			return fmt.Errorf("directory_hall shop port %d must match native shop listener port %s", config.DirectoryHall.ShopServerPort, shopPort)
		}
	}
	return nil
}

func (config Config) localLoginConfig() game.LocalLoginConfig {
	if config.PlayerProfile == nil {
		return game.DefaultLocalLoginConfig()
	}
	return config.seedPlayerProfile().ToClientLoginConfig()
}

func (config Config) seedPlayerProfile() game.PlayerProfile {
	if config.PlayerProfile == nil {
		return game.DefaultPlayerProfile()
	}
	profile := *config.PlayerProfile
	if profile.RoomCount == 0 {
		profile.RoomCount = game.RoomListMaximumCount
	}
	profile.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
	profile.PlayerID = game.NormalizeHumanPlayerID(profile.PlayerID)
	return profile
}

// playerProfileForUIN keeps the editable seed projection deterministic for
// bootstrap and offline/admin views. A live primary session replaces this
// legacy profile field with a temporary client-visible actor ID before login.
func (config Config) playerProfileForUIN(uin uint32) game.PlayerProfile {
	profile := config.seedPlayerProfile()
	// New accounts begin their mode-rank progression from zero. The seed (and
	// thus the SeedUIN account) may carry earned mode scores from testing;
	// never clone those into a freshly derived account.
	profile.PatternPoints = nil
	if uin != 0 && config.SeedUIN != 0 && uin != config.SeedUIN {
		const playerIDSpace = uint64(game.HumanPlayerIDMaximum)
		var delta uint64
		if uin >= config.SeedUIN {
			delta = uint64(uin-config.SeedUIN) % playerIDSpace
		} else {
			backward := uint64(config.SeedUIN-uin) % playerIDSpace
			delta = (playerIDSpace - backward) % playerIDSpace
		}
		if delta == 0 {
			delta = 1
		}
		profile.PlayerID = uint16((uint64(profile.PlayerID)-1+delta)%playerIDSpace + 1)
		if profile.PlayerID == config.seedPlayerProfile().PlayerID {
			profile.PlayerID = uint16(uint64(profile.PlayerID)%playerIDSpace + 1)
		}
	}
	return profile
}

// registeredPlayerProfileForUIN derives the protocol-safe seed identity while
// resetting player-owned progression so a new registration starts clean.
func (config Config) registeredPlayerProfileForUIN(uin uint32) game.PlayerProfile {
	profile := config.playerProfileForUIN(uin)
	initial := gmserver.RegistrationInitial{Degree: 1, BunModeLevel: 1, MatchModeLevel: 1, HeroModeLevel: 1}
	if config.GMSettings != nil {
		initial = config.GMSettings.Snapshot().RegistrationInitial
	}
	initial.Apply(&profile)
	profile.GameInfo.ExtWinNum = 0
	profile.GameInfo.ExtLossNum = 0
	profile.GameInfo.ExtEqualNum = 0
	return profile
}

func (config Config) initialAccountProfile(account InitialAccountConfig) game.PlayerProfile {
	profile := config.playerProfileForUIN(account.UIN)
	if account.Nickname != nil {
		profile.Nickname = *account.Nickname
	}
	if account.Gender != nil {
		profile.Gender = *account.Gender
	}
	if account.IconID != nil {
		profile.IconID = *account.IconID
	}
	if account.Identity != nil {
		profile.Identity = *account.Identity
	}
	return profile
}

func (config Config) idleTimeout() time.Duration {
	return time.Duration(config.IdleTimeoutMS) * time.Millisecond
}
