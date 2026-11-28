package gm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"qqtang/internal/game/moneyreward"
	"strings"
	"sync"
	"unicode/utf8"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const (
	DefaultClientRegistrationDisabledMessage  = "当前未开放自主注册"
	maxClientRegistrationDisabledMessageRunes = 200
	RegistrationClosed                        = "closed"
	RegistrationDirect                        = "direct"
	RegistrationApproval                      = "approval"
)

// Settings contains the small set of runtime switches exposed by the GM
// backend. The store keeps the live value shared by the GM HTTP handlers and
// the game server's authentication path.
type Settings struct {
	MoneyRewards                      *moneyreward.Config                    `json:"money_rewards,omitempty"`
	MoneyRewardHistory                []MoneyRewardVersion                   `json:"money_reward_history,omitempty"`
	ClientRegistrationEnabled         bool                                   `json:"client_registration_enabled"`
	ClientRegistrationDisabledMessage string                                 `json:"client_registration_disabled_message"`
	RegistrationMode                  string                                 `json:"registration_mode"`
	RegistrationDirectMessage         string                                 `json:"registration_direct_message"`
	RegistrationApprovalMessage       string                                 `json:"registration_approval_message"`
	RegistrationIPLimit               int                                    `json:"registration_ip_limit"`
	RegistrationInitial               RegistrationInitial                    `json:"registration_initial"`
	RegistrationReward                persistence.RegistrationRewardTemplate `json:"registration_reward"`
	CompetitiveExperienceExtra        *float64                               `json:"competitive_experience_extra"`
	AdventureExperienceExtra          *float64                               `json:"adventure_experience_extra"`
	ExperienceMultiplier              float64                                `json:"experience_multiplier"`
	CourageExperienceMultiplier       float64                                `json:"courage_experience_multiplier"`
	CompetitiveBossSmallPointCap      uint32                                 `json:"competitive_boss_small_point_cap"`
	CompetitiveBossLargePointCap      uint32                                 `json:"competitive_boss_large_point_cap"`
	CompetitiveOrdinaryPointCap       uint32                                 `json:"competitive_ordinary_point_cap"`
	CompetitiveDailyPointCap          uint32                                 `json:"competitive_daily_point_cap"`
	CompetitiveDailyExperienceBase    uint32                                 `json:"competitive_daily_experience_base"`
	// Legacy config/API compatibility only. Daily selection now comes from
	// daily_competitive_modes and the date-scoped tomorrow reservation.
	CompetitiveDailyMode uint32 `json:"competitive_daily_mode"`
}

type RegistrationInitial struct {
	Degree          uint16 `json:"degree"`
	Points          uint32 `json:"points"`
	AdventurePoints int64  `json:"adventure_points"`
	Money           uint32 `json:"money"`
	Wins            uint32 `json:"wins"`
	Losses          uint32 `json:"losses"`
	Draws           uint32 `json:"draws"`
	BunModeLevel    uint16 `json:"bun_mode_level"`
	MatchModeLevel  uint16 `json:"match_mode_level"`
	HeroModeLevel   uint16 `json:"hero_mode_level"`
	Identity        uint32 `json:"identity"`
}

func (initial RegistrationInitial) Apply(profile *game.PlayerProfile) {
	profile.Identity = initial.Identity
	profile.GameInfo.Degree = initial.Degree
	profile.GameInfo.Point = initial.Points
	profile.GameInfo.ExtPoint = initial.AdventurePoints
	profile.GameInfo.Money = initial.Money
	profile.GameInfo.WinNum = initial.Wins
	profile.GameInfo.LossNum = initial.Losses
	profile.GameInfo.EqualNum = initial.Draws
	profile.MigrateLegacyPatternModes()
	profile.PatternPoints = nil
	for _, entry := range []struct {
		mode  game.PatternGameMode
		level uint16
	}{
		{game.PatternGameModeBun, initial.BunModeLevel},
		{game.PatternGameModeMatch, initial.MatchModeLevel},
		{game.PatternGameModeSculpture, initial.HeroModeLevel},
	} {
		points := uint32(0)
		if entry.level > 1 {
			points = game.PatternLevelRequirement(entry.level - 1)
		}
		game.SetPatternScore(profile, entry.mode, points)
	}
}

var ErrInvalidSettings = errors.New("invalid GM settings")

type SettingsStore struct {
	path     string
	mu       sync.RWMutex
	settings Settings
}

// NewSettingsStore creates an in-memory store. A non-empty path makes updates
// durable; an empty path is useful for tests and embedded callers.
func NewSettingsStore(path string) *SettingsStore {
	path = strings.TrimSpace(path)
	if path != "" {
		path = filepath.Clean(path)
	}
	settings, _ := normalizeSettings(Settings{})
	return &SettingsStore{path: path, settings: settings}
}

// LoadSettings loads the store from disk. A missing file means all switches
// remain at their safe default value and is created on the first update.
func LoadSettings(path string) (*SettingsStore, error) {
	store := NewSettingsStore(path)
	if store.path == "" {
		return store, nil
	}
	data, err := os.ReadFile(store.path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read GM settings: %w", err)
	}
	// Explicit null is not an absent legacy field: never silently remigrate it.
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawFields); err != nil {
		return nil, fmt.Errorf("decode GM settings: %w", err)
	}
	if raw, exists := rawFields["competitive_experience_extra"]; exists && strings.TrimSpace(string(raw)) == "null" {
		return nil, fmt.Errorf("decode GM settings: competitive_experience_extra must be a number, not null")
	}
	if raw, exists := rawFields["adventure_experience_extra"]; exists && strings.TrimSpace(string(raw)) == "null" {
		return nil, fmt.Errorf("decode GM settings: adventure_experience_extra must be a number, not null")
	}
	var settings Settings
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&settings); err != nil {
		return nil, fmt.Errorf("decode GM settings: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("decode GM settings: expected one JSON object")
	}
	settings, err = normalizeSettings(settings)
	if err != nil {
		return nil, fmt.Errorf("decode GM settings: %w", err)
	}
	store.settings = settings
	return store, nil
}

func (store *SettingsStore) Snapshot() Settings {
	if store == nil {
		settings, _ := normalizeSettings(Settings{})
		return settings
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	settings := store.settings
	if settings.CompetitiveExperienceExtra != nil {
		extra := *settings.CompetitiveExperienceExtra
		settings.CompetitiveExperienceExtra = &extra
	}
	if settings.AdventureExperienceExtra != nil {
		extra := *settings.AdventureExperienceExtra
		settings.AdventureExperienceExtra = &extra
	}
	settings = cloneMoneySettings(settings)
	settings.RegistrationReward = settings.RegistrationReward.Clone()
	if strings.TrimSpace(settings.ClientRegistrationDisabledMessage) == "" {
		settings.ClientRegistrationDisabledMessage = DefaultClientRegistrationDisabledMessage
	}
	return settings
}

// Legacy rewards (including non-featured Boss) share this final-XP cap.
// Ordinary and featured-mode battles use separate frozen budgets. Use integer
// hundredths for the validated two-decimal GM multiplier, avoiding rounding
// surprises such as 1.13 * 100000. Courage has no corresponding daily cap.
func (settings Settings) CompetitiveDailyExperienceLimit() uint32 {
	limit := uint64(settings.CompetitiveDailyExperienceBase) * uint64(math.Round(settings.ExperienceMultiplier*100)) / 100
	return uint32(min(limit*2, uint64(^uint32(0))))
}

// CompetitiveExperienceExtraHundredths is the additive non-Boss setting.
// Callers receive integers; all new calendar/award arithmetic stays exact.
func (settings Settings) CompetitiveExperienceExtraHundredths() int64 {
	if settings.CompetitiveExperienceExtra != nil {
		return int64(math.Round(*settings.CompetitiveExperienceExtra * 100))
	}
	if settings.ExperienceMultiplier == 0 {
		return 0
	}
	return int64(math.Round(settings.ExperienceMultiplier*100)) - 100
}

// AdventureExperienceExtraHundredths adds to the adventure calendar baseline:
// weekdays 1 + extra, Beijing Saturday/Sunday 2 + extra. An explicit zero
// remains zero when an older multiplier is also present in the config.
func (settings Settings) AdventureExperienceExtraHundredths() int64 {
	if settings.AdventureExperienceExtra != nil {
		return int64(math.Round(*settings.AdventureExperienceExtra * 100))
	}
	legacy := settings.CourageExperienceMultiplier
	if legacy == 0 {
		legacy = settings.ExperienceMultiplier
	}
	if legacy == 0 {
		return 0
	}
	return int64(math.Round(legacy*100)) - 100
}

// Update persists the new value before publishing it to readers. A failed
// write therefore never leaves the running server ahead of its config file.
func (store *SettingsStore) Update(settings Settings) error {
	if store == nil {
		return fmt.Errorf("GM settings store is nil")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.updateLocked(settings)
}

// GeneralExperienceUpdate carries request presence for the independently
// scoped XP controls. Nil means omitted, rather than an old snapshot value.
type GeneralExperienceUpdate struct {
	Multiplier        *float64
	Extra             *float64
	AdventureExtra    *float64
	CourageMultiplier *float64
	DailyMode         *uint32
	DailyBase         *uint32
}

// UpdateGeneralSettings commits fields owned by the ordinary settings endpoint.
// That endpoint cannot edit RegistrationReward, so a stale request snapshot
// must never overwrite a more recently saved template.
func (store *SettingsStore) UpdateGeneralSettings(settings Settings, experience ...GeneralExperienceUpdate) error {
	if store == nil {
		return fmt.Errorf("GM settings store is nil")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	settings.MoneyRewards = store.settings.MoneyRewards
	settings.MoneyRewardHistory = store.settings.MoneyRewardHistory
	settings.RegistrationReward = store.settings.RegistrationReward.Clone()
	if len(experience) > 1 {
		return fmt.Errorf("multiple general experience field updates")
	}
	// Preserve the new extra for old in-process callers too. HTTP callers
	// provide both presence bits, so an extra-only request likewise cannot
	// overwrite a newer Boss multiplier captured after its initial Snapshot.
	settings.CompetitiveExperienceExtra = store.settings.CompetitiveExperienceExtra
	settings.AdventureExperienceExtra = store.settings.AdventureExperienceExtra
	if len(experience) == 1 {
		settings.CourageExperienceMultiplier = store.settings.CourageExperienceMultiplier
		if legacy := experience[0].CourageMultiplier; legacy != nil {
			settings.CourageExperienceMultiplier = *legacy
			extra := float64(int64(math.Round(*legacy*100))-100) / 100
			settings.AdventureExperienceExtra = &extra
		}
		if experience[0].AdventureExtra != nil {
			settings.AdventureExperienceExtra = experience[0].AdventureExtra
		}
		settings.CompetitiveDailyMode = store.settings.CompetitiveDailyMode
		settings.CompetitiveDailyExperienceBase = store.settings.CompetitiveDailyExperienceBase
		if experience[0].DailyMode != nil {
			settings.CompetitiveDailyMode = *experience[0].DailyMode
		}
		if experience[0].DailyBase != nil {
			settings.CompetitiveDailyExperienceBase = *experience[0].DailyBase
		}
		settings.ExperienceMultiplier = store.settings.ExperienceMultiplier
		if experience[0].Multiplier != nil {
			settings.ExperienceMultiplier = *experience[0].Multiplier
		}
		if experience[0].Extra != nil {
			settings.CompetitiveExperienceExtra = experience[0].Extra
		}
	}
	return store.updateLocked(settings)
}

// updateLocked validates, persists and publishes while the caller holds mu.
func (store *SettingsStore) updateLocked(settings Settings) error {
	normalized, err := normalizeSettings(settings)
	if err != nil {
		return err
	}
	if store.path != "" {
		if err := saveSettingsFile(store.path, normalized); err != nil {
			return err
		}
	}
	store.settings = normalized
	return nil
}

func SaveSettings(path string, settings Settings) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("GM settings path is empty")
	}
	normalized, err := normalizeSettings(settings)
	if err != nil {
		return err
	}
	return saveSettingsFile(path, normalized)
}

// allowedInitialIdentity accepts the identities the GM panel offers for the
// seeded registration profile: 普通玩家 / 紫钻贵族, plus 主播 / 裁判 / 巡查 /
// 网管 either bare or with the purple-diamond perk bit that
// IdentityWithStaffPerks adds. Unknown extra bits are rejected so a typo in the
// settings file cannot plant an identity the client would render as garbage.
func allowedInitialIdentity(identity uint32) bool {
	switch identity {
	case uint32(game.IdentityOrdinary), uint32(game.IdentityPurpleDiamond):
		return true
	}
	if identity&uint32(game.IdentityStaffMask|game.IdentityStreamer) == 0 {
		return false
	}
	return identity == game.IdentityWithStaffPerks(identity)
}

func normalizeSettings(settings Settings) (Settings, error) {
	if settings.MoneyRewards == nil {
		c := moneyreward.Default()
		settings.MoneyRewards = &c
	}
	if settings.MoneyRewards.AdventureCoinRoutes == nil && len(settings.MoneyRewardHistory) == 0 &&
		(settings.MoneyRewards.Routes != nil || settings.MoneyRewards.GroundRoutes != nil) {
		settings.MoneyRewardHistory = []MoneyRewardVersion{{Config: settings.MoneyRewards.Clone()}}
	}
	money := settings.MoneyRewards.WithAdventureCoinDefaults()
	settings.MoneyRewards = &money
	if err := settings.MoneyRewards.Validate(); err != nil {
		return Settings{}, fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	switch settings.CompetitiveDailyMode {
	case 0, 1, 2, 3, 4, 5, 6, 7, 8, 13:
	default:
		return Settings{}, fmt.Errorf("%w: unsupported competitive daily mode", ErrInvalidSettings)
	}
	settings = cloneMoneySettings(settings)
	settings.RegistrationReward = settings.RegistrationReward.Clone()
	if err := settings.RegistrationReward.Validate(); err != nil {
		return Settings{}, fmt.Errorf("%w: new-registration reward: %v", ErrInvalidSettings, err)
	}
	if settings.RegistrationReward.Enabled && uint64(settings.RegistrationInitial.Money)+uint64(settings.RegistrationReward.Money) > uint64(game.MaxGameMoney) {
		return Settings{}, fmt.Errorf("%w: initial money plus new-registration reward exceeds account limit", ErrInvalidSettings)
	}
	if settings.CourageExperienceMultiplier == 0 {
		// Old installations used ExperienceMultiplier for both currencies.
		// Preserve that courage baseline once while introducing the separate
		// setting; subsequent GM updates persist both independent values.
		settings.CourageExperienceMultiplier = settings.ExperienceMultiplier
		if settings.CourageExperienceMultiplier == 0 {
			settings.CourageExperienceMultiplier = 1
		}
	}
	if math.IsNaN(settings.CourageExperienceMultiplier) || math.IsInf(settings.CourageExperienceMultiplier, 0) ||
		settings.CourageExperienceMultiplier < 0.1 || settings.CourageExperienceMultiplier > 100 ||
		math.Abs(settings.CourageExperienceMultiplier*100-math.Round(settings.CourageExperienceMultiplier*100)) > 1e-8 {
		return Settings{}, fmt.Errorf("%w: courage experience multiplier must be 0.1–100 with at most two decimal places", ErrInvalidSettings)
	}
	if settings.AdventureExperienceExtra == nil {
		extra := float64(int64(math.Round(settings.CourageExperienceMultiplier*100))-100) / 100
		settings.AdventureExperienceExtra = &extra
	} else {
		extra := *settings.AdventureExperienceExtra
		if math.IsNaN(extra) || math.IsInf(extra, 0) || extra < -0.9 || extra > 100 ||
			math.Abs(extra*100-math.Round(extra*100)) > 1e-8 {
			return Settings{}, fmt.Errorf("%w: adventure extra must be -0.9–100 with at most two decimal places", ErrInvalidSettings)
		}
		settings.AdventureExperienceExtra = &extra
	}
	if settings.ExperienceMultiplier == 0 {
		settings.ExperienceMultiplier = 1
	}
	if math.IsNaN(settings.ExperienceMultiplier) || math.IsInf(settings.ExperienceMultiplier, 0) ||
		settings.ExperienceMultiplier < 0.1 || settings.ExperienceMultiplier > 100 ||
		math.Abs(settings.ExperienceMultiplier*100-math.Round(settings.ExperienceMultiplier*100)) > 1e-8 {
		return Settings{}, fmt.Errorf("%w: experience multiplier must be 0.1–100 with at most two decimal places", ErrInvalidSettings)
	}
	// A pointer distinguishes an explicit new zero from an absent legacy field.
	// Convert the legacy change relative to its old default exactly once.
	// Keep ExperienceMultiplier itself unchanged for Boss and other old paths.
	if settings.CompetitiveExperienceExtra == nil {
		extra := float64(int64(math.Round(settings.ExperienceMultiplier*100))-100) / 100
		settings.CompetitiveExperienceExtra = &extra
	} else {
		extra := *settings.CompetitiveExperienceExtra
		if math.IsNaN(extra) || math.IsInf(extra, 0) || extra < -0.9 || extra > 100 ||
			math.Abs(extra*100-math.Round(extra*100)) > 1e-8 {
			return Settings{}, fmt.Errorf("%w: competitive extra multiplier must be -0.9–100 with at most two decimal places", ErrInvalidSettings)
		}
		// Never retain a caller-owned pointer in the concurrent settings store.
		settings.CompetitiveExperienceExtra = &extra
	}
	if settings.CompetitiveBossSmallPointCap == 0 {
		settings.CompetitiveBossSmallPointCap = 900
	}
	if settings.CompetitiveBossLargePointCap == 0 {
		settings.CompetitiveBossLargePointCap = 1_800
	}
	if settings.CompetitiveOrdinaryPointCap == 0 {
		settings.CompetitiveOrdinaryPointCap = 300
	}
	if settings.CompetitiveDailyPointCap == 0 {
		settings.CompetitiveDailyPointCap = 9_999_999
	}
	if settings.CompetitiveDailyExperienceBase == 0 {
		settings.CompetitiveDailyExperienceBase = 200_000
	}
	if settings.CompetitiveBossSmallPointCap > 1_000_000 || settings.CompetitiveBossLargePointCap > 1_000_000 || settings.CompetitiveOrdinaryPointCap > 1_000_000 {
		return Settings{}, fmt.Errorf("%w: competitive point caps must be 1–1000000", ErrInvalidSettings)
	}
	if settings.CompetitiveDailyPointCap > 1_000_000_000 {
		return Settings{}, fmt.Errorf("%w: competitive daily point cap must be 1–1000000000", ErrInvalidSettings)
	}
	if settings.CompetitiveDailyExperienceBase < 10 || settings.CompetitiveDailyExperienceBase > 10_000_000 {
		return Settings{}, fmt.Errorf("%w: competitive daily experience base must be 10–10000000", ErrInvalidSettings)
	}
	initial := &settings.RegistrationInitial
	if initial.Degree == 0 {
		initial.Degree = 1
	}
	if initial.BunModeLevel == 0 {
		initial.BunModeLevel = 1
	}
	if initial.MatchModeLevel == 0 {
		initial.MatchModeLevel = 1
	}
	if initial.HeroModeLevel == 0 {
		initial.HeroModeLevel = 1
	}
	rank, err := game.CompetitiveRankByDegree(initial.Degree)
	if err != nil || initial.Points < rank.MinPoints || initial.Points > rank.MaxPoints {
		return Settings{}, fmt.Errorf("%w: initial competitive points are outside the selected degree", ErrInvalidSettings)
	}
	if initial.AdventurePoints < 0 || initial.AdventurePoints > game.MaxAdventureExperience || initial.Money > game.MaxGameMoney {
		return Settings{}, fmt.Errorf("%w: initial adventure points or money exceed client limits", ErrInvalidSettings)
	}
	for _, level := range []uint16{initial.BunModeLevel, initial.MatchModeLevel, initial.HeroModeLevel} {
		if level > game.PatternLevelMaximum {
			return Settings{}, fmt.Errorf("%w: initial mode level exceeds client maximum", ErrInvalidSettings)
		}
	}
	if !allowedInitialIdentity(initial.Identity) {
		return Settings{}, fmt.Errorf("%w: initial identity is invalid", ErrInvalidSettings)
	}
	if settings.RegistrationMode == "" {
		settings.RegistrationMode = RegistrationClosed
		if settings.ClientRegistrationEnabled {
			settings.RegistrationMode = RegistrationDirect
		}
	}
	switch settings.RegistrationMode {
	case RegistrationClosed, RegistrationDirect, RegistrationApproval:
	default:
		return Settings{}, fmt.Errorf("%w: invalid registration mode", ErrInvalidSettings)
	}
	settings.ClientRegistrationEnabled = settings.RegistrationMode != RegistrationClosed
	if settings.RegistrationIPLimit == 0 {
		settings.RegistrationIPLimit = 1
	}
	if settings.RegistrationIPLimit < 1 || settings.RegistrationIPLimit > 1000 {
		return Settings{}, fmt.Errorf("%w: registration IP limit must be 1–1000", ErrInvalidSettings)
	}
	if settings.RegistrationDirectMessage == "" {
		settings.RegistrationDirectMessage = "注册成功"
	}
	if settings.RegistrationApprovalMessage == "" {
		settings.RegistrationApprovalMessage = "注册申请已提交，请等待 GM 审批"
	}
	for _, message := range []string{settings.RegistrationDirectMessage, settings.RegistrationApprovalMessage} {
		if !utf8.ValidString(message) || len(message) > 200 {
			return Settings{}, fmt.Errorf("%w: registration message must be valid UTF-8 and at most 200 bytes", ErrInvalidSettings)
		}
	}
	settings.ClientRegistrationDisabledMessage = strings.TrimSpace(settings.ClientRegistrationDisabledMessage)
	if settings.ClientRegistrationDisabledMessage == "" {
		settings.ClientRegistrationDisabledMessage = DefaultClientRegistrationDisabledMessage
	}
	if !utf8.ValidString(settings.ClientRegistrationDisabledMessage) {
		return Settings{}, fmt.Errorf("%w: client registration message is not valid UTF-8", ErrInvalidSettings)
	}
	if utf8.RuneCountInString(settings.ClientRegistrationDisabledMessage) > maxClientRegistrationDisabledMessageRunes || len(settings.ClientRegistrationDisabledMessage) > 200 {
		return Settings{}, fmt.Errorf("%w: client registration message must be at most %d characters", ErrInvalidSettings, maxClientRegistrationDisabledMessageRunes)
	}
	return settings, nil
}

func saveSettingsFile(path string, settings Settings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("encode GM settings: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create GM settings directory: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".gm-settings-*.json")
	if err != nil {
		return fmt.Errorf("create GM settings temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.Write(append(data, '\n')); err == nil {
		err = temporary.Sync()
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write GM settings: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace GM settings: %w", err)
	}
	return nil
}
