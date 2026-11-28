package probe

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

// Include the real primary transport and postResponse publisher. A fixture with
// no packet template returns before entering the nested inventory account lock.
func TestActivityRewardsPostResponseReleasesAccountForRelogin(t *testing.T) {
	for _, action := range []string{"draw-one", "draw-ten", "signin", "buy-candy", "exchange"} {
		t.Run(action, func(t *testing.T) {
			server, session, peer := committedCurrencyFixture(t)
			if err := peer.SetReadDeadline(time.Time{}); err != nil {
				t.Fatal(err)
			}
			go func() { _, _ = io.Copy(io.Discard, peer) }()
			wire := retryTimerRecordWires(server, []*connectionSession{session})[0]
			players, err := server.players()
			if err != nil {
				t.Fatal(err)
			}
			profile, err := players.UpdateProfile(t.Context(), session.UIN, func(p *game.PlayerProfile) error {
				p.GameInfo.Money = 1000000
				p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 100), game.NewPermanentItemInfo(activities.GiftBoxID, 100)}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			session.replaceProfile(profile)
			cfg := activities.DefaultConfigs()[0]
			command, quantity := action, "1"
			if strings.HasPrefix(action, "draw") {
				cfg = activities.DefaultConfigs()[1]
				command = "draw"
			}
			if action == "draw-ten" {
				quantity = "10"
			}
			if action == "exchange" {
				command = "exchange-" + cfg.Offers[0].ID
			}
			cfg, err = players.GetActivityConfig(t.Context(), cfg.ID)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			cfg.StartsAt = now.Add(-time.Hour)
			cfg.EarnEndsAt = now.Add(24 * time.Hour)
			cfg.ClaimEndsAt = cfg.EarnEndsAt
			cfg.CleanupAt = cfg.ClaimEndsAt
			if cfg.Convert != nil {
				cfg.Convert.StartsAt = now
				cfg.Convert.EndsAt = cfg.ClaimEndsAt
			}
			cfg, err = players.SaveActivityConfig(t.Context(), cfg, "transport-test")
			if err != nil {
				t.Fatal(err)
			}
			rid := strings.Repeat("a", 32)
			args := []string{"activities", rid, "act", cfg.ID, command, quantity, strconv.FormatUint(cfg.Revision, 10), "ui2"}
			perform := func() protocolMessageResult {
				session.mu.Lock()
				defer session.mu.Unlock()
				return server.handleActivitiesCommand(session, session.packetTemplate(), args)
			}
			result := perform()
			if result.postResponse == nil {
				t.Fatal("missing post response")
			}
			before, err := server.playerStore.ListActivityTransactions(t.Context(), session.UIN, cfg.ID, 100)
			if err != nil || len(before) != 1 {
				t.Fatal("action did not commit", len(before), err)
			}
			savedBefore, err := server.playerStore.Load(t.Context(), session.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if command == "draw" {
				want := 1
				if quantity == "10" {
					want = 10
				}
				receipt := before[0].Result
				if receipt.MoneyCost != uint64(5000*want) || (want == 10 && len(receipt.Draws) != 10) || (want == 1 && receipt.PrizeID == "") {
					t.Fatal("invalid draw receipt", before[0].Result)
				}
			}
			finish := func(result protocolMessageResult) {
				t.Helper()
				done := make(chan error, 1)
				go func() {
					result.postResponse()
					_, err := players.LoadOrCreate(context.Background(), session.UIN, game.DefaultPlayerProfile())
					done <- err
				}()
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("activity postResponse retained account lock; relogin cannot load profile")
				}
			}
			finish(result)
			// A retry uses the same durable request, with no second debit or prize.
			finish(perform())
			savedAfter, err := server.playerStore.Load(t.Context(), session.UIN)
			if err != nil {
				t.Fatal(err)
			}
			if savedAfter.GameInfo.Money != savedBefore.GameInfo.Money || !reflect.DeepEqual(savedAfter.Inventory, savedBefore.Inventory) {
				t.Fatal("retry changed reward or balance")
			}
			after, err := players.ListActivityTransactions(t.Context(), session.UIN, cfg.ID, 100)
			if err != nil || len(after) != 1 {
				t.Fatal("duplicate transaction", len(after), err)
			}
			if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "activity-reply-barrier") {
				t.Fatal("sender failed")
			}
			stream, _ := wire.snapshot()
			// Inventory is independently scheduled after the complete receipt.
			until := time.Now().Add(3 * time.Second)
			for !activityStreamHasInventory(stream) && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
				stream, _ = wire.snapshot()
			}
			parts := map[int]string{}
			total := 0
			inventory := false
			for _, frame := range frameLocalPackets(stream) {
				packet, err := game.InspectLocalPacket(frame)
				if err != nil {
					t.Fatal(err)
				}
				if packet.Command == game.PlayerItemAddNotifyCommand {
					inventory = true
				}
				if packet.Command != game.SectionChatNotifyCommand {
					continue
				}
				size := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
				text := string(packet.Payload[6 : 6+size])
				fields := strings.Split(text, "|")
				if len(fields) != 6 || fields[0] != "QQTACT1" || fields[2] != rid {
					continue
				}
				index, _ := strconv.Atoi(fields[3])
				total, _ = strconv.Atoi(fields[4])
				parts[index] = fields[5]
			}
			if !inventory || total == 0 || len(parts) != total {
				t.Fatal("missing inventory or result fragments", inventory, total, len(parts))
			}
			var encoded []byte
			for i := 1; i <= total; i++ {
				b, err := hex.DecodeString(parts[i])
				if err != nil {
					t.Fatal(err)
				}
				encoded = append(encoded, b...)
			}
			decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(encoded)
			if err != nil {
				t.Fatal(err)
			}
			rows := string(decoded)
			if !strings.Contains(rows, "result\t1\t") {
				t.Fatal("no success receipt", rows)
			}
			if action == "draw-ten" && (!strings.Contains(rows, "draw-batch\t10\t50000") || strings.Count(rows, "draw-item\t") != 10) {
				t.Fatal("missing ordered ten-draw receipt", rows)
			}
			t.Logf("%s: committed, published %d fragments, login account loaded, retry preserved one transaction", action, total)
		})
	}
}

func activityStreamHasInventory(stream []byte) bool {
	for _, frame := range frameLocalPackets(stream) {
		packet, err := game.InspectLocalPacket(frame)
		if err == nil && packet.Command == game.PlayerItemAddNotifyCommand {
			return true
		}
	}
	return false
}

func activityStreamReceipt(stream []byte, rid string) string {
	parts := map[int]string{}
	total := 0
	for _, frame := range frameLocalPackets(stream) {
		packet, err := game.InspectLocalPacket(frame)
		if err != nil || packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		size := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if size > len(packet.Payload)-6 {
			continue
		}
		fields := strings.Split(string(packet.Payload[6:6+size]), "|")
		if len(fields) != 6 || fields[0] != "QQTACT1" || fields[2] != rid {
			continue
		}
		index, _ := strconv.Atoi(fields[3])
		total, _ = strconv.Atoi(fields[4])
		parts[index] = fields[5]
	}
	if total < 1 || len(parts) != total {
		return ""
	}
	var body strings.Builder
	for i := 1; i <= total; i++ {
		decoded, err := hex.DecodeString(parts[i])
		if err != nil {
			return ""
		}
		body.Write(decoded)
	}
	return body.String()
}

func TestActivityReceiptPrecedesBlockedInventoryProjection(t *testing.T) {
	server, session, peer := committedCurrencyFixture(t)
	if err := peer.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	wire := retryTimerRecordWires(server, []*connectionSession{session})[0]
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	profile, err := players.UpdateProfile(t.Context(), session.UIN, func(p *game.PlayerProfile) error {
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 1000), game.NewPermanentItemInfo(activities.GiftBoxID, 1000)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	session.replaceProfile(profile)
	cfg, err := players.GetActivityConfig(t.Context(), activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = now.Add(-time.Hour), now.Add(time.Hour), now.Add(time.Hour)
	cfg.CleanupAt = cfg.ClaimEndsAt
	if cfg.Convert != nil {
		cfg.Convert.StartsAt, cfg.Convert.EndsAt = now, cfg.ClaimEndsAt
	}
	cfg, err = players.SaveActivityConfig(t.Context(), cfg, "receipt-priority-test")
	if err != nil {
		t.Fatal(err)
	}
	rid := strings.Repeat("b", 32)
	session.mu.Lock()
	outcome := server.handleActivitiesCommand(session, session.packetTemplate(), []string{"activities", rid, "act", cfg.ID, "exchange-" + cfg.Offers[0].ID, "1", strconv.FormatUint(cfg.Revision, 10), "ui2"})
	session.mu.Unlock()
	if outcome.postResponse == nil {
		t.Fatal("missing receipt publisher")
	}
	// Hold a real account projection after commit. The old ordering blocked
	// both the response and this connection's next command on this mutex.
	entered, release, lockDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		lockDone <- players.ReadProfileSnapshot(t.Context(), session.UIN, func(game.PlayerProfile) error {
			close(entered)
			<-release
			return nil
		})
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("projection did not acquire account")
	}
	published := make(chan struct{})
	go func() { outcome.postResponse(); close(published) }()
	select {
	case <-published:
	case <-time.After(time.Second):
		t.Fatal("inventory projection blocked activity confirmation")
	}
	if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "activity-priority-barrier") {
		t.Fatal("receipt could not drain")
	}
	stream, _ := wire.snapshot()
	if receipt := activityStreamReceipt(stream, rid); !strings.Contains(receipt, "result\t1\t") {
		t.Fatal("success receipt was not delivered while inventory was blocked", receipt)
	}
	if activityStreamHasInventory(stream) {
		t.Fatal("inventory unexpectedly bypassed account projection")
	}
	close(release)
	if err := <-lockDone; err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(3 * time.Second)
	for !activityStreamHasInventory(stream) && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
		stream, _ = wire.snapshot()
	}
	if !activityStreamHasInventory(stream) {
		t.Fatal("independent committed inventory refresh never arrived")
	}
}

func TestActivityInventoryRefreshDoesNotWaitForBusySessionOrNetwork(t *testing.T) {
	server, session, peer := committedCurrencyFixture(t)
	wire := retryTimerRecordWires(server, []*connectionSession{session})[0]
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	_, err = players.UpdateProfile(t.Context(), session.UIN, func(p *game.PlayerProfile) error {
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 7)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		server.refreshActivityInventory(session.UIN, []uint16{activities.CandyID, activities.GiftBoxID, activities.CandyID})
		_, err := players.LoadOrCreate(context.Background(), session.UIN, game.DefaultPlayerProfile())
		done <- err
	}()
	// No peer is reading yet. Publication must only enqueue, even while the
	// primary session is busy, and must release the account for the next login.
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("activity refresh waited for a busy session, network, or account lock")
	}
	if session.pendingProfile.Load() == nil {
		t.Fatal("missing pending profile for busy session")
	}
	if err := peer.SetReadDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "activity-busy-reply-barrier") {
		t.Fatal("sender failed")
	}
	stream, _ := wire.snapshot()
	var inventoryPackets int
	for _, frame := range frameLocalPackets(stream) {
		packet, err := game.InspectLocalPacket(frame)
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command != game.PlayerItemAddNotifyCommand {
			continue
		}
		inventoryPackets++
		notice, err := game.ParsePlayerItemAddNotification(packet.Payload)
		if err != nil {
			t.Fatal(err)
		}
		want := []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 7), game.NewPermanentItemInfo(activities.GiftBoxID, 0)}
		if !reflect.DeepEqual(notice.Items, want) {
			t.Fatalf("wrong committed inventory or removal: %+v", notice.Items)
		}
	}
	if inventoryPackets != 1 {
		t.Fatalf("want one deduplicated inventory batch, got %d", inventoryPackets)
	}
}
