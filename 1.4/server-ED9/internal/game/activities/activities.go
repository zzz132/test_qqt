// Package activities defines versioned, server-authoritative event rules.
package activities

import (
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"
)

const (
	HalloweenID       = "halloween-2026"
	LuckyStarID       = "lucky-star-2026"
	SourceCompetitive = "competitive"
	SourceBoss5       = "boss5"
	SourceBossHigh    = "boss_high"
	MaxOffers         = 60
	MaxDropSources    = 8
	MaxLotteryPrizes  = 32
	MaxItemAmounts    = 30
	// A UTF-8 byte budget is conservative for GBK display text; the GM layer also validates GBK encoding and total payload size.
	MaxTitleBytes        = 80
	CandyID       uint16 = 32005
	GiftBoxID     uint16 = 32006
)

var (
	Beijing             = time.FixedZone("Asia/Shanghai", 8*60*60)
	ErrInvalid          = errors.New("活动请求或配置无效")
	ErrNotFound         = errors.New("活动不存在")
	ErrClosed           = errors.New("当前不在活动开放时间内，或此功能已关闭")
	ErrDailyLimit       = errors.New("今日次数或材料额度已用完")
	ErrAlreadyClaimed   = errors.New("本账号本期已领取或兑换")
	ErrRequestConflict  = errors.New("请求编号已被另一操作使用")
	ErrRevisionConflict = errors.New("活动配置已更新，请刷新后重试")
	ErrPickupClaimed    = errors.New("此地面道具已经被领取")
)

type ItemAmount struct {
	ItemID   uint16 `json:"item_id"`
	Quantity uint32 `json:"quantity"`
}
type Reward struct {
	Money uint32       `json:"money,omitempty"`
	Items []ItemAmount `json:"items,omitempty"`
}
type LoginRule struct {
	ItemID   uint16 `json:"item_id"`
	Quantity uint32 `json:"quantity"`
}
type BuyRule struct {
	ItemID     uint16 `json:"item_id"`
	UnitPrice  uint32 `json:"unit_price"`
	DailyLimit uint32 `json:"daily_limit"`
}
type ConvertRule struct {
	ItemID    uint16    `json:"item_id"`
	UnitMoney uint32    `json:"unit_money"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
}
type DropRule struct {
	WeekendQuantities
	QuotaSource string `json:"quota_source,omitempty"`
	// Strictly greater than this server-measured round duration; zero disables the gate.
	MinElapsedSeconds uint32   `json:"min_elapsed_seconds,omitempty"`
	MapID             uint32   `json:"-"` // Resolved from a map-specific Boss entry.
	Source            string   `json:"source"`
	ItemID            uint16   `json:"item_id"`
	ChanceBPS         uint32   `json:"chance_bps"`
	Quantity          uint32   `json:"quantity"`
	DailyLimit        uint32   `json:"daily_limit"`
	MinRealPlayers    uint32   `json:"min_real_players"`
	DelayMinSeconds   uint32   `json:"delay_min_seconds,omitempty"`
	DelayMaxSeconds   uint32   `json:"delay_max_seconds,omitempty"`
	BossIDs           []string `json:"boss_ids,omitempty"`
	PoolName          string   `json:"pool_name,omitempty"`
}
type Offer struct {
	ID            string       `json:"id"`
	Title         string       `json:"title"`
	Costs         []ItemAmount `json:"costs,omitempty"`
	Reward        Reward       `json:"reward"`
	OncePerPeriod bool         `json:"once_per_period"`
	MaxPerPeriod  uint32       `json:"max_per_period,omitempty"`
	DurationDays  uint32       `json:"duration_days,omitempty"`
}

// PeriodLimit reads both the legacy one-time flag and explicit offer limits.
func (o Offer) PeriodLimit() uint32 {
	if o.MaxPerPeriod > 0 {
		return o.MaxPerPeriod
	}
	if o.OncePerPeriod {
		return 1
	}
	return 0
}

// Grade is presentation metadata; weights and first-rare pity remain independent.
func (p Prize) DisplayGrade() string {
	if p.Grade != "" {
		return p.Grade
	}
	// Existing periods keep their config revisions and account progress.
	if g := map[string]string{"frost-moon-cat": "S", "purple-crystal": "A", "blue-crystal": "B", "cyan-crystal": "C", "money": "D"}[p.ID]; g != "" {
		return g
	}
	return "D"
}

type Prize struct {
	DurationDays   uint32 `json:"duration_days,omitempty"`
	UniquePerRound bool   `json:"unique_per_round,omitempty"`
	Grade          string `json:"grade,omitempty"`
	ID             string `json:"id"`
	Title          string `json:"title"`
	Weight         uint32 `json:"weight"`
	Reward         Reward `json:"reward"`
}
type LotteryRule struct {
	Price         uint32  `json:"price"`
	FirstRarePity uint32  `json:"first_rare_pity"`
	RarePrizeID   string  `json:"rare_prize_id"`
	Prizes        []Prize `json:"prizes"`
}
type Config struct {
	Notice         *NoticeDocument `json:"notice,omitempty"`
	NoticeDraft    *NoticeDocument `json:"notice_draft,omitempty"`
	Carrier        *CarrierRule    `json:"carrier,omitempty"`
	BossDrops      *BossDropConfig `json:"boss_drops,omitempty"`
	Adventure      *AdventureRule  `json:"adventure,omitempty"`
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Description    string          `json:"description,omitempty"`
	Kind           string          `json:"kind"`
	Revision       uint64          `json:"revision"`
	Status         string          `json:"status"`
	DisplayEnabled bool            `json:"display_enabled"`
	ClaimEnabled   bool            `json:"claim_enabled"`
	DropEnabled    bool            `json:"drop_enabled"`
	StartsAt       time.Time       `json:"starts_at"`
	EarnEndsAt     time.Time       `json:"earn_ends_at"`
	ClaimEndsAt    time.Time       `json:"claim_ends_at"`
	CleanupAt      time.Time       `json:"cleanup_at,omitempty"`
	CleanupItemIDs []uint16        `json:"cleanup_item_ids,omitempty"`
	Login          *LoginRule      `json:"login,omitempty"`
	Buy            *BuyRule        `json:"buy,omitempty"`
	Convert        *ConvertRule    `json:"convert,omitempty"`
	DropSources    []DropRule      `json:"drop_sources,omitempty"`
	Offers         []Offer         `json:"offers,omitempty"`
	Lottery        *LotteryRule    `json:"lottery,omitempty"`
}
type ConfigHistory struct {
	Config  Config    `json:"config"`
	Actor   string    `json:"actor"`
	SavedAt time.Time `json:"saved_at"`
}
type Request struct {
	ExpectedItemID uint16 `json:"expected_item_id,omitempty"`
	ActivityID     string `json:"activity_id"`
	RequestID      string `json:"request_id"`
	Action         string `json:"action"`
	ConfigRevision uint64 `json:"config_revision,omitempty"`
	OfferID        string `json:"offer_id,omitempty"`
	Quantity       uint32 `json:"quantity,omitempty"`
	Source         string `json:"source,omitempty"`
	PickupID       string `json:"pickup_id,omitempty"`
}
type State struct {
	BubbleLottery     *BubbleLotteryState `json:"bubble_lottery,omitempty"`
	LotteryRound      uint64              `json:"lottery_round,omitempty"`
	RoundPrizes       []string            `json:"round_prizes,omitempty"`
	ActivityID        string              `json:"activity_id"`
	Revision          uint64              `json:"revision"`
	Day               string              `json:"day"`
	Balance           uint32              `json:"balance"`
	Inventory         map[uint16]uint32   `json:"inventory"`
	DailyCounts       map[string]uint32   `json:"daily_counts"`
	ClaimedOffers     []string            `json:"claimed_offers"`
	OfferClaims       map[string]uint32   `json:"offer_claims,omitempty"`
	DrawCount         uint64              `json:"draw_count"`
	FirstRareObtained bool                `json:"first_rare_obtained"`
	DailyFreeDrawUsed bool                `json:"daily_free_draw_used,omitempty"`
}

// DrawAward is an immutable receipt entry, in draw order (including repeats).
type DrawAward struct {
	DurationDays uint32 `json:"duration_days,omitempty"`
	Grade        string `json:"grade,omitempty"`
	Round        uint64 `json:"round,omitempty"`
	PrizeID      string `json:"prize_id"`
	Title        string `json:"title"`
	Reward       Reward `json:"reward"`
	Guaranteed   bool   `json:"guaranteed"`
}
type Result struct {
	ItemCost   *ItemAmount `json:"item_cost,omitempty"`
	DrawRound  uint64      `json:"draw_round,omitempty"`
	ActivityID string      `json:"activity_id"`
	RequestID  string      `json:"request_id"`
	Action     string      `json:"action"`
	Revision   uint64      `json:"revision"`
	Reward     Reward      `json:"reward"`
	PrizeID    string      `json:"prize_id,omitempty"`
	// DurationDays is the last drawn prize's term in seconds-based days; zero
	// means the prize keeps permanent ownership.
	DurationDays uint32      `json:"duration_days,omitempty"`
	Guaranteed   bool        `json:"guaranteed,omitempty"`
	Draws        []DrawAward `json:"draws,omitempty"`
	MoneyCost    uint64      `json:"money_cost,omitempty"`
	Replayed     bool        `json:"replayed"`
	State        State       `json:"state"`
}
type CleanupResult struct {
	ItemIDs      []uint16 `json:"item_ids"`
	Accounts     []uint32 `json:"accounts"`
	ItemsRemoved uint64   `json:"items_removed"`
}

func DayKey(at time.Time) string             { return at.In(Beijing).Format("2006-01-02") }
func inWindow(at, start, end time.Time) bool { return !at.Before(start) && at.Before(end) }
func (c Config) Visible(at time.Time) bool {
	return c.Status == "published" && c.DisplayEnabled && inWindow(at, c.StartsAt, c.ClaimEndsAt)
}
func (c Config) ClaimOpen(at time.Time) bool {
	return c.Status == "published" && c.ClaimEnabled && inWindow(at, c.StartsAt, c.ClaimEndsAt)
}
func (c Config) EarnOpen(at time.Time) bool {
	return c.Status == "published" && inWindow(at, c.StartsAt, c.EarnEndsAt)
}
func (c Config) DropOpen(at time.Time) bool { return c.DropEnabled && c.EarnOpen(at) }
func (c Config) Drop(source string) (DropRule, bool) {
	if isBossDropSource(source) {
		return c.bossDrop(source)
	}
	if source == SourceAdventureCandy || source == SourceAdventureBox {
		if c.Adventure == nil || !c.Adventure.Enabled {
			return DropRule{}, false
		}
		d, ok := c.Drop(QuotaSource(source))
		d.Source = source
		return d, ok
	}
	for _, d := range c.DropSources {
		if d.Source != source {
			continue
		}
		if d.QuotaSource == "" {
			return d, true
		}
		for _, pool := range c.DropSources {
			if pool.Source == d.QuotaSource {
				d.DailyLimit = pool.DailyLimit
				return d, true
			}
		}
		break
	}
	return DropRule{}, false
}

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }
func (r Request) Validate() error {
	if !ValidID(r.ActivityID) || !ValidID(r.RequestID) || len(r.PickupID) > 200 {
		return ErrInvalid
	}
	if r.Action != "pickup" && r.ExpectedItemID != 0 {
		return ErrInvalid
	}
	switch r.Action {
	case "free-draw":
		if r.Quantity != 1 || r.OfferID != "" || r.Source != "" || r.PickupID != "" {
			return ErrInvalid
		}
	case "draw":
		// Zero is the legacy server-side spelling of a single draw.
		if (r.Quantity != 0 && r.Quantity != 1 && r.Quantity != 10) || r.OfferID != "" || r.Source != "" || r.PickupID != "" {
			return ErrInvalid
		}
	case "login":
		if r.Quantity > 1 || r.OfferID != "" || r.Source != "" || r.PickupID != "" {
			return ErrInvalid
		}
	case "buy", "convert":
		if r.Quantity == 0 || r.OfferID != "" || r.Source != "" || r.PickupID != "" {
			return ErrInvalid
		}
	case "redeem":
		if !ValidID(r.OfferID) || r.Quantity > 1 || r.Source != "" || r.PickupID != "" {
			return ErrInvalid
		}
	case "pickup":
		if r.ExpectedItemID == 0 || r.Quantity != 1 || !ValidID(r.Source) || r.PickupID == "" || r.OfferID != "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}
func validItems(items []ItemAmount) bool {
	seen := map[uint16]bool{}
	if len(items) > MaxItemAmounts {
		return false
	}
	for _, i := range items {
		if i.ItemID == 0 || i.Quantity == 0 || seen[i.ItemID] {
			return false
		}
		seen[i.ItemID] = true
	}
	return true
}
func validReward(r Reward) bool {
	return (r.Money > 0 || len(r.Items) > 0) && r.Money <= 99999999 && validItems(r.Items)
}
func validTitle(title string) bool {
	return title != "" && len(title) <= MaxTitleBytes && utf8.ValidString(title)
}
func (c Config) Validate() error {
	if err := c.ValidateNotices(); err != nil {
		return err
	}
	if err := c.validateCarrier(); err != nil {
		return err
	}
	bad := func(s string) error { return fmt.Errorf("%s: %w", s, ErrInvalid) }
	if !ValidID(c.ID) || !validTitle(c.Title) || len(c.Description) > 8000 || (c.Kind != "exchange" && c.Kind != "lottery" && c.Kind != "gift" && !IsCardLottery(c.Kind)) || (c.Status != "draft" && c.Status != "published") {
		return bad("活动基础字段")
	}
	if len(c.Offers) > MaxOffers || len(c.DropSources) > MaxDropSources {
		return bad("活动内容超过客户端容量")
	}
	if c.Status == "published" && (c.StartsAt.IsZero() || !c.StartsAt.Before(c.EarnEndsAt) || c.EarnEndsAt.After(c.ClaimEndsAt)) {
		return bad("活动开始/产出/兑换时间")
	}
	if len(c.CleanupItemIDs) > 0 && (c.CleanupAt.IsZero() || c.CleanupAt.Before(c.ClaimEndsAt)) {
		return bad("材料清理时间")
	}
	seenCleanup := map[uint16]bool{}
	for _, id := range c.CleanupItemIDs {
		if id == 0 || seenCleanup[id] {
			return bad("清理材料ID")
		}
		seenCleanup[id] = true
	}
	if c.Login != nil && (c.Login.ItemID == 0 || c.Login.Quantity == 0) {
		return bad("签到奖励")
	}
	if c.Buy != nil && (c.Buy.ItemID == 0 || c.Buy.UnitPrice == 0 || c.Buy.UnitPrice > 99999999 || c.Buy.DailyLimit == 0) {
		return bad("购买规则")
	}
	if c.Convert != nil && (c.Convert.ItemID == 0 || c.Convert.UnitMoney == 0 || c.Convert.UnitMoney > 99999999 || !c.Convert.StartsAt.Before(c.Convert.EndsAt) || c.Convert.StartsAt.Before(c.StartsAt) || c.Convert.EndsAt.After(c.ClaimEndsAt)) {
		return bad("末日兑换规则")
	}
	seen := map[string]bool{}
	for _, d := range c.DropSources {
		if d.PoolName != "" && !validTitle(d.PoolName) {
			return bad("共享池名称")
		}
		unlimitedBossPool := c.BossDrops != nil && (d.Source == SourceBoss5 || d.Source == SourceBossHigh) && d.ChanceBPS == 0 && len(d.BossIDs) == 0
		if d.MinElapsedSeconds > 900 || !ValidID(d.Source) || seen[d.Source] || d.ItemID == 0 || !d.WeekendQuantities.valid(d.Quantity) || d.DailyLimit == 0 && !unlimitedBossPool && d.QuotaSource == "" || d.ChanceBPS > 10000 || d.MinRealPlayers < 1 || d.MinRealPlayers > 8 || d.DelayMinSeconds > d.DelayMaxSeconds {
			return bad("掉落来源")
		}
		if d.QuotaSource != "" {
			if d.Source != SourceCompetitive || (d.QuotaSource != SourceBoss5 && d.QuotaSource != SourceBossHigh) {
				return bad("掉落共享额度")
			}
			if _, ok := c.Drop(d.QuotaSource); !ok {
				return bad("缺少掉落共享额度")
			}
		}
		seen[d.Source] = true
	}
	if err := c.validateBossDrops(); err != nil {
		return err
	}
	if err := c.validateAdventure(); err != nil {
		return err
	}
	seen = map[string]bool{}
	for _, o := range c.Offers {
		if !ValidID(o.ID) || seen[o.ID] || !validTitle(o.Title) || !validItems(o.Costs) || !validReward(o.Reward) || o.PeriodLimit() == 0 || o.MaxPerPeriod > 9999 || o.DurationDays > 3650 || o.DurationDays != 0 && len(o.Reward.Items) == 0 {
			return bad("兑换/礼包规则")
		}
		seen[o.ID] = true
	}
	if IsCardLottery(c.Kind) {
		return c.validateCardLottery()
	}
	if c.Lottery != nil {
		l := c.Lottery
		sum := uint64(0)
		rare := false
		seen = map[string]bool{}
		if l.Price == 0 || l.Price > 99999999 || l.FirstRarePity == 0 || len(l.Prizes) == 0 || len(l.Prizes) > MaxLotteryPrizes {
			return bad("抽奖规则")
		}
		for _, p := range l.Prizes {
			// A prize may carry its own term (for example a 30-day appearance).
			// Zero keeps every existing permanent prize exactly as configured.
			if !ValidID(p.ID) || seen[p.ID] || !validTitle(p.Title) || p.Weight == 0 || p.DurationDays > 3650 || p.DurationDays != 0 && len(p.Reward.Items) == 0 || !validReward(p.Reward) || (p.Grade != "" && p.Grade != "S" && p.Grade != "A" && p.Grade != "B" && p.Grade != "C" && p.Grade != "D") {
				return bad("抽奖奖品")
			}
			seen[p.ID] = true
			sum += uint64(p.Weight)
			rare = rare || p.ID == l.RarePrizeID
		}
		if sum != 10000 || !rare {
			return bad("奖池概率须合计10000且包含保底奖")
		}
	}
	if c.Status == "published" && c.Kind == "lottery" && c.Lottery == nil {
		return bad("缺少奖池")
	}
	return nil
}

// PrizeAt accepts only a uniform value generated by the server.
func (l LotteryRule) PrizeAt(value uint32, draws uint64, obtained bool) (Prize, bool, error) {
	if value >= 10000 || l.FirstRarePity == 0 {
		return Prize{}, false, ErrInvalid
	}
	guaranteed := !obtained && draws >= uint64(l.FirstRarePity-1)
	if guaranteed {
		for _, p := range l.Prizes {
			if p.ID == l.RarePrizeID {
				return p, true, nil
			}
		}
		return Prize{}, false, ErrInvalid
	}
	for _, p := range l.Prizes {
		if value < p.Weight {
			return p, false, nil
		}
		value -= p.Weight
	}
	return Prize{}, false, ErrInvalid
}

type Transaction struct {
	ID        uint64    `json:"id"`
	UIN       uint32    `json:"uin"`
	Request   Request   `json:"request"`
	Result    Result    `json:"result"`
	CreatedAt time.Time `json:"created_at"`
}
