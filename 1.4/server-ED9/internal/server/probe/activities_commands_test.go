package probe

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// activityWireServer prepares the real transport/store for menu commands.
// Individual activities are loaded by the test under the current release gate;
// an excluded event is not a prerequisite for testing an allowed Lucky period.
func activityWireServer(t *testing.T) *activityProbeFixture {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "activity-wire.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	server.mapCatalog = footballDurationCatalog(t)
	for _, player := range []*connectionSession{owner, peer} {
		player.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, player.Profile.SectionID, player.UIN, nil))
		player.Profile.Inventory = nil
		player.Profile.GameInfo.Money = 100000
		player.temporaryPlayerID = player.Profile.PlayerID
		if err = store.Save(t.Context(), player.UIN, player.Profile); err != nil {
			t.Fatal(err)
		}
	}
	return &activityProbeFixture{server: server, owner: owner, peer: peer}
}

func TestActivityProtocolGBKFragmentsReassembleAcrossCharacterBoundary(t *testing.T) {
	rid := strings.Repeat("a", 32)
	text := strings.Repeat("x", 159) + "万圣节材料和欢乐星\n" + strings.Repeat("糖果", 240)
	packets, err := activityPackets(1000001, rid, text)
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) < 3 {
		t.Fatalf("expected fragmented reply, got %d", len(packets))
	}
	var joined []byte
	for i, packet := range packets {
		parts := strings.Split(packet, "|")
		if len(parts) != 6 || parts[0] != "QQTACT1" || parts[1] != "1000001" || parts[2] != rid || parts[3] != strconv.Itoa(i+1) || parts[4] != strconv.Itoa(len(packets)) {
			t.Fatal(parts)
		}
		data, err := hex.DecodeString(parts[5])
		if err != nil || len(data) > 160 {
			t.Fatalf("fragment %d: %v", i, err)
		}
		joined = append(joined, data...)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(joined)
	if err != nil || string(decoded) != text {
		t.Fatalf("lost Chinese character across chunks: %v", err)
	}
	if _, err = activityPackets(1000001, rid, strings.Repeat("x", 10241)); err == nil {
		t.Fatal("unbounded response accepted")
	}
}

func TestLuckyStarDailyFreeDrawWire(t *testing.T) {
	f := activityWireServer(t)
	s := f.server
	cleanupTestTCPSenders(t, s)
	f.owner.CurrentGameID = 0
	wire := retryTimerRecordWires(s, []*connectionSession{f.owner})[0]
	cfg, err := s.playerStore.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-time.Hour), now.Add(time.Hour), now.Add(time.Hour)
	cfg.Lottery.FirstRarePity = 1
	cfg, err = s.playerStore.SaveActivityConfig(t.Context(), cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	command := func(tag string, args ...string) string {
		t.Helper()
		rid := strings.Repeat(tag, 32)
		previous, _ := wire.snapshot()
		result := s.handleActivitiesCommand(f.owner, nil, append([]string{"activities", rid}, args...))
		if !result.handled || result.postResponse == nil {
			t.Fatal("missing command response", args)
		}
		result.postResponse()
		if !s.writeTCP(f.owner.connection, f.owner.connectionID, "local", f.owner.remoteAddress, nil, "lucky-free-barrier") {
			t.Fatal("could not flush command response")
		}
		stream, _ := wire.snapshot()
		receipt, err := simplifiedchinese.GBK.NewDecoder().String(activityStreamReceipt(stream[len(previous):], rid))
		if err != nil || receipt == "" {
			t.Fatal("missing decoded receipt", err)
		}
		return receipt
	}
	if got := command("a", "view", cfg.ID); strings.Contains(got, "lottery-free") || !strings.Contains(got, "lottery\t") {
		t.Fatal(got)
	}
	if got := command("b", "view", cfg.ID, "ui2"); !strings.Contains(got, "lottery-free\t0\t") {
		t.Fatal(got)
	}
	rev := strconv.FormatUint(cfg.Revision, 10)
	if got := command("c", "act", cfg.ID, "free-draw", "10", rev, "ui2"); !strings.Contains(got, "result\t0\t") || !strings.Contains(got, "lottery-free\t0\t") {
		t.Fatal(got)
	}
	for _, tag := range []string{"d", "d", "e"} {
		got := command(tag, "act", cfg.ID, "free-draw", "1", rev, "ui2")
		if !strings.Contains(got, "lottery-free\t1\t") || !strings.Contains(got, "wallet\t100000\t") {
			t.Fatal(got)
		}
		if tag == "d" && (!strings.Contains(got, "draw-result\t"+cfg.Lottery.RarePrizeID+"\t1") || strings.Contains(got, "draw-batch")) {
			t.Fatal(got)
		}
		if tag == "e" && (!strings.Contains(got, "result\t0\t") || strings.Contains(got, "draw-result")) {
			t.Fatal(got)
		}
	}
	state, err := s.playerStore.ActivityState(t.Context(), f.owner.UIN, cfg.ID, now)
	if err != nil || state.DrawCount != 1 {
		t.Fatal(state, err)
	}
}

func TestBubbleLotteryCommandUsesCardAndRefreshesTerm(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.owner.CurrentGameID = 0
	now := time.Now()
	cfg := activities.BubbleLotteryTemplate()
	cfg.ID, cfg.Status, cfg.DisplayEnabled, cfg.ClaimEnabled = "probe-bubble-card", "published", true, true
	cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-time.Hour), now.Add(time.Hour), now.Add(time.Hour)
	cfg.Lottery.FirstRarePity = 1
	var err error
	cfg, err = f.server.playerStore.SaveActivityConfig(t.Context(), cfg, "gm")
	if err != nil {
		t.Fatal(err)
	}
	f.owner.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4237, 2)}
	if err = f.server.playerStore.Save(t.Context(), f.owner.UIN, f.owner.Profile); err != nil {
		t.Fatal(err)
	}
	act := []string{"activities", strings.Repeat("b", 32), "act", cfg.ID, "draw", "1", strconv.FormatUint(cfg.Revision, 10)}
	for range 2 {
		r := f.server.handleActivitiesCommand(f.owner, nil, act)
		if !r.handled || r.postResponse == nil {
			t.Fatal("draw command not handled")
		}
	}
	state, err := f.server.playerStore.ActivityState(t.Context(), f.owner.UIN, cfg.ID, now)
	if err != nil || state.DrawCount != 1 || state.Inventory[4237] != 1 || state.Inventory[1621] != 1 || state.Balance != 100000 {
		t.Fatal(state, err)
	}
	txs, err := f.server.playerStore.ListActivityTransactions(t.Context(), f.owner.UIN, cfg.ID, 10)
	if err != nil || len(txs) != 1 || !txs[0].Result.Draws[0].Guaranteed {
		t.Fatal(txs, err)
	}
	rows := bubbleLotteryReceiptRows(txs[0].Result)
	if len(rows) != 1 || rows[0] != "bubble-award\t0\t1621\t七星龙珠\tS\t180\t1" {
		t.Fatal(rows)
	}
	if entries := cardLotteryEntryRows(activities.BubbleLotteryKind, []activities.Config{cfg}, now); !strings.Contains(entries[0], cfg.ID) {
		t.Fatal(entries)
	}
	if strings.Contains(strings.Join(activityListRows([]activities.Config{cfg}, now, 0), "\n"), cfg.ID) {
		t.Fatal("bubble pool exposed in special activities")
	}
}

func TestWingLotteryCommandsRespectGlobalSwitchAndReplay(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	s := f.server
	cleanupTestTCPSenders(t, s)
	f.owner.CurrentGameID = 0
	wire := retryTimerRecordWires(s, []*connectionSession{f.owner})[0]
	cfg, err := s.playerStore.GetActivityConfig(t.Context(), activities.WingLotteryDraft().ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg.Status, cfg.DisplayEnabled, cfg.ClaimEnabled = "published", true, true
	cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-time.Hour), now.Add(time.Hour), now.Add(time.Hour)
	p := cfg.Lottery.Prizes[0]
	p.Weight, p.DurationDays, p.Grade, p.UniquePerRound = 10000, 30, "S", true
	cfg.Lottery.Prizes, cfg.Lottery.FirstRarePity, cfg.Lottery.RarePrizeID = []activities.Prize{p}, 1, p.ID
	cfg, err = s.playerStore.SaveActivityConfig(t.Context(), cfg, "gm")
	if err != nil {
		t.Fatal(err)
	}
	f.owner.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4238, 2), game.NewPermanentItemInfo(4237, 3)}
	if err = s.playerStore.Save(t.Context(), f.owner.UIN, f.owner.Profile); err != nil {
		t.Fatal(err)
	}
	command := func(tag string, args ...string) string {
		t.Helper()
		rid := strings.Repeat(tag, 32)
		previous, _ := wire.snapshot()
		result := s.handleActivitiesCommand(f.owner, nil, append([]string{"activities", rid}, args...))
		if !result.handled || result.postResponse == nil {
			t.Fatal("missing command response", args)
		}
		result.postResponse()
		if !s.writeTCP(f.owner.connection, f.owner.connectionID, "local", f.owner.remoteAddress, nil, "wing-card-barrier") {
			t.Fatal("could not flush command response")
		}
		stream, _ := wire.snapshot()
		receipt, err := simplifiedchinese.GBK.NewDecoder().String(activityStreamReceipt(stream[len(previous):], rid))
		if err != nil || receipt == "" {
			t.Fatal("missing decoded receipt", err)
		}
		return receipt
	}
	if got := command("a", "wing-lotteries"); !strings.Contains(got, "抽奖活动已关闭") || strings.Contains(got, cfg.ID) {
		t.Fatal(got)
	}
	if err = s.playerStore.SetCardLotteryEnabled(t.Context(), cfg.Kind, true); err != nil {
		t.Fatal(err)
	}
	if got := command("b", "wing-lotteries"); !strings.Contains(got, "activity\t"+cfg.ID) {
		t.Fatal(got)
	}
	if got := command("c", "view", cfg.ID); !strings.Contains(got, "bubble\t2\t") {
		t.Fatal(got)
	}
	act := []string{"act", cfg.ID, "draw", "1", strconv.FormatUint(cfg.Revision, 10)}
	if got := command("d", act...); !strings.Contains(got, "card-kind\twing") || !strings.Contains(got, "bubble-award\t0\t1863\t") {
		t.Fatal(got)
	}
	if err = s.playerStore.SetCardLotteryEnabled(t.Context(), cfg.Kind, false); err != nil {
		t.Fatal(err)
	}
	if got := command("e", act...); !strings.Contains(got, "抽奖活动已关闭") || strings.Contains(got, "bubble-award") {
		t.Fatal(got)
	}
	if got := command("d", act...); !strings.Contains(got, "card-kind\twing") || !strings.Contains(got, "bubble-award\t0\t1863\t") {
		t.Fatal(got)
	}
	rows, err := s.playerStore.ListActivityTransactions(t.Context(), f.owner.UIN, cfg.ID, 10)
	if err != nil || len(rows) != 1 || rows[0].Result.ItemCost.ItemID != 4238 {
		t.Fatal(rows, err)
	}
}
func TestActivityProtocolRejectsStaleDisplayedPriceAndReplaysCurrentRevision(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.owner.CurrentGameID = 0
	ctx := context.Background()
	cfg, err := f.server.playerStore.GetActivityConfig(ctx, activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	original := cfg.Revision
	cfg.Buy.UnitPrice = 6000
	cfg, err = f.server.playerStore.SaveActivityConfig(ctx, cfg, "gm")
	if err != nil {
		t.Fatal(err)
	}
	rid := strings.Repeat("1", 32)
	act := func(revision uint64) {
		args := []string{"activity", rid, "act", cfg.ID, "buy-candy", "1", strconv.FormatUint(revision, 10)}
		result := f.server.handleActivitiesCommand(f.owner, nil, args)
		if !result.handled {
			t.Fatal("activity command not handled")
		}
	}
	act(original)
	state := f.state(t, f.owner)
	if state.Balance != 100000 || state.DailyCounts["buy"] != 0 || state.Inventory[activities.CandyID] != 0 {
		t.Fatalf("stale displayed price was charged: %+v", state)
	}
	act(cfg.Revision)
	state = f.state(t, f.owner)
	if state.Balance != 94000 || state.DailyCounts["buy"] != 1 || state.Inventory[activities.CandyID] != 1 {
		t.Fatalf("new displayed price failed: %+v", state)
	}
	cfg.Description += " changed"
	cfg, err = f.server.playerStore.SaveActivityConfig(ctx, cfg, "gm")
	if err != nil {
		t.Fatal(err)
	}
	act(cfg.Revision)
	state = f.state(t, f.owner)
	if state.Balance != 94000 || state.DailyCounts["buy"] != 1 || state.Inventory[activities.CandyID] != 1 {
		t.Fatalf("retry after config edit charged twice: %+v", state)
	}
	transactions, err := f.server.playerStore.ListActivityTransactions(ctx, f.owner.UIN, cfg.ID, 100)
	if err != nil || len(transactions) != 1 {
		t.Fatalf("transactions %d %v", len(transactions), err)
	}
}
func TestActivityProtocolRejectsPublicPickupShapeAndDraftClaims(t *testing.T) {
	f := newActivityProbeFixture(t, "")
	f.owner.CurrentGameID = 0
	rid := strings.Repeat("2", 32)
	for _, args := range [][]string{
		{"activity", rid, "act", activities.HalloweenID, "pickup", "1", "2"},
		{"activity", rid, "pickup"},
		{"activity", rid, "act", activities.HalloweenID, "buy-candy", "4294967296", "2"},
		{"activity", rid, "act", "new-version-gift", "exchange-free", "1", "1"},
	} {
		result := f.server.handleActivitiesCommand(f.owner, nil, args)
		if !result.handled {
			t.Fatal("request not handled")
		}
	}
	state := f.state(t, f.owner)
	if state.Balance != 100000 || state.Inventory[activities.CandyID] != 0 {
		t.Fatal(state)
	}
}
func TestActivityProtocolRowsExposeIndependentQuotasAndPool(t *testing.T) {
	cfg := activities.DefaultConfigs()[0]
	state := activities.State{ActivityID: cfg.ID, Balance: 10000, Inventory: map[uint16]uint32{activities.CandyID: 9, activities.GiftBoxID: 2}, DailyCounts: map[string]uint32{"login": 1, "buy": 2, "drop:competitive": 8, "drop:boss5": 4, "drop:boss_high": 3}, ClaimedOffers: []string{"background"}}
	rows := strings.Join(activityStateRows(cfg, state, cfg.StartsAt.Add(time.Hour)), "\n")
	for _, part := range []string{"wallet\t10000\t9\t2", "quota\tcompetitive\t普通竞技\t8\t8", "quota\tboss5\t挑战糖果池\t4\t6", "quota\tboss_high\t挑战礼盒池\t3\t8"} {
		if !strings.Contains(rows, part) {
			t.Fatalf("missing %q in %s", part, rows)
		}
	}
	cfg = activities.DefaultConfigs()[1]
	rows = strings.Join(activityStateRows(cfg, state, cfg.StartsAt.Add(time.Hour)), "\n")
	if strings.Count(rows, "prize\t") != 13 || !strings.Contains(rows, "lottery\t5000\t50\t200") {
		t.Fatal(rows)
	}
}

func TestActivityCleanupRefreshesOnlineSessionsWithoutResurrection(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle-dispatcher", true: "busy-dispatcher"}[busy], func(t *testing.T) {
			f := newActivityProbeFixture(t, "")
			ctx := context.Background()
			players, err := f.server.players()
			if err != nil {
				t.Fatal(err)
			}
			for _, session := range []*connectionSession{f.owner, f.peer} {
				profile, err := players.UpdateProfile(ctx, session.UIN, func(p *game.PlayerProfile) error {
					prop := game.NewPermanentItemInfo(20043, 2)
					prop.ItemStatus, prop.ItemRoleID = game.ItemStatusActive, session.Profile.GameInfo.RoleID
					p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 3), game.NewPermanentItemInfo(activities.GiftBoxID, 2), prop}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				session.replaceProfile(profile)
			}
			stale := clonePlayerProfile(f.owner.Profile)
			cfg, err := players.GetActivityConfig(ctx, activities.HalloweenID)
			if err != nil {
				t.Fatal(err)
			}
			cleaned, err := players.CleanupExpiredActivities(ctx, cfg.CleanupAt)
			if err != nil || len(cleaned.Accounts) != 2 || cleaned.ItemsRemoved != 10 {
				t.Fatalf("cleanup=%+v err=%v", cleaned, err)
			}
			quantity := func(p game.PlayerProfile, id uint16) uint32 {
				for _, item := range p.Inventory {
					if item.ItemID == id {
						return item.NumOfItem
					}
				}
				return 0
			}
			for _, session := range []*connectionSession{f.owner, f.peer} {
				durable, err := f.server.playerStore.Load(ctx, session.UIN)
				if err != nil || quantity(durable, activities.CandyID) != 0 || quantity(durable, activities.GiftBoxID) != 0 {
					t.Fatalf("durable cleanup: %+v %v", durable.Inventory, err)
				}
				if quantity(session.Profile, activities.CandyID) != 3 {
					t.Fatal("fixture lacks stale online cache")
				}
			}
			locked := false
			if busy {
				f.owner.mu.Lock()
				locked = true
			}
			defer func() {
				if locked {
					f.owner.mu.Unlock()
				}
			}()
			finished := make(chan struct{})
			go func() {
				for _, uin := range cleaned.Accounts {
					f.server.refreshActivityInventory(uin, cleaned.ItemIDs)
				}
				close(finished)
			}()
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("refresh deadlocked under an account/session lock")
			}
			if busy {
				if f.owner.pendingProfile.Load() == nil {
					t.Fatal("busy dispatcher was not invalidated")
				}
				f.server.applyPendingSessionProfile(f.owner)
				f.owner.mu.Unlock()
				locked = false
			}
			for _, session := range []*connectionSession{f.owner, f.peer} {
				if quantity(session.Profile, activities.CandyID) != 0 || quantity(session.Profile, activities.GiftBoxID) != 0 || quantity(session.Profile, 20043) != 2 {
					t.Fatalf("online cache after cleanup: %+v", session.Profile.Inventory)
				}
			}
			// A later ordinary prop action may still carry a snapshot captured
			// before expiry. Its durable reload must not restore expired stacks.
			updated, remaining, err := players.ConsumePreparedItem(ctx, f.owner.UIN, stale.GameInfo.RoleID, stale, 20043)
			if err != nil || remaining.NumOfItem != 1 {
				t.Fatalf("ordinary consume: %+v %v", remaining, err)
			}
			f.owner.replaceProfile(updated)
			durable, err := f.server.playerStore.Load(ctx, f.owner.UIN)
			if err != nil || quantity(durable, activities.CandyID) != 0 || quantity(durable, activities.GiftBoxID) != 0 || quantity(durable, 20043) != 1 {
				t.Fatalf("old snapshot resurrected material: %+v %v", durable.Inventory, err)
			}
			if quantity(f.owner.Profile, activities.CandyID) != 0 || quantity(f.owner.Profile, activities.GiftBoxID) != 0 {
				t.Fatal("consume restored expired material in online cache")
			}
		})
	}
}
