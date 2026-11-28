package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type chatTomeReloadFailureRepository struct {
	*persistence.PlayerStore
	failNextLoad bool
}

func (repository *chatTomeReloadFailureRepository) ActivateTimedEffect(ctx context.Context, uin uint32, kind string, itemID uint16, now time.Time, duration time.Duration) (uint32, time.Time, error) {
	remaining, expiry, err := repository.PlayerStore.ActivateTimedEffect(ctx, uin, kind, itemID, now, duration)
	if err == nil {
		repository.failNextLoad = true
	}
	return remaining, expiry, err
}

func (repository *chatTomeReloadFailureRepository) Load(ctx context.Context, uin uint32) (game.PlayerProfile, error) {
	if repository.failNextLoad {
		repository.failNextLoad = false
		return game.PlayerProfile{}, fmt.Errorf("injected post-activation reload failure")
	}
	return repository.PlayerStore.Load(ctx, uin)
}

func TestChatTomeDailyCacheInvalidatedByAuxiliaryUseAndMidnight(t *testing.T) {
	for _, reloadFailure := range []bool{false, true} {
		t.Run(fmt.Sprintf("reload_failure_%t", reloadFailure), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "players.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			const uin uint32 = 1_000_001
			profile := game.DefaultPlayerProfile()
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 2)}
			if err := store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			primary := newChatSession(uin, 1, 1, 0, nil, nil)
			auxConn, auxClient := net.Pipe()
			defer auxConn.Close()
			defer auxClient.Close()
			auxiliary := &connectionSession{UIN: uin, Profile: profile, auxiliary: true, connection: auxConn}
			auxiliary.boundUIN.Store(uin)
			server := newChatTestServer(t, map[net.Conn]*connectionSession{nil: primary, auxConn: auxiliary})
			server.playerStore = store
			now := time.Date(2026, 10, 5, 12, 0, 0, 0, time.FixedZone("Beijing", 8*60*60))
			if got, err := server.chatIdleMultiplier(primary, now); err != nil || got != 1 {
				t.Fatalf("initial multiplier = %d, %v", got, err)
			}
			if reloadFailure {
				server.playerService, err = application.NewPlayerService(&chatTomeReloadFailureRepository{PlayerStore: store}, nil)
				if err != nil {
					t.Fatal(err)
				}
			}
			payload := binary.BigEndian.AppendUint32(nil, uin)
			payload = binary.BigEndian.AppendUint32(payload, uint32(now.Unix()))
			payload = binary.BigEndian.AppendUint32(payload, 4052)
			packet := testLocalRoutedPacketWithPayload(t, game.UseItemInRoomCommand, 3, 0xffff, 1, uin, payload)
			primary.mu.Lock() // Cross-socket invalidation must not take this actor lock.
			result := server.handleRoomInventoryItemMessageAt(auxiliary, "aux-tome", packet, now)
			primary.mu.Unlock()
			wantResult := "timed_card_4052_activated"
			if reloadFailure {
				wantResult = "room_item_rejected"
			}
			if result.result != wantResult || primary.chatTomeBonusEpoch.Load() == 0 {
				t.Fatalf("auxiliary activation did not invalidate the primary: %+v", result)
			}
			if got, err := server.chatIdleMultiplier(primary, now); err != nil || got != 2 {
				t.Fatalf("activated multiplier = %d, %v", got, err)
			}
			primary.UIN = uin + 1
			if got, err := server.chatIdleMultiplier(primary, now); err != nil || got != 1 {
				t.Fatalf("session rebind reused another account's bonus: %d, %v", got, err)
			}
			primary.UIN = uin
			if got, err := server.chatIdleMultiplier(primary, now); err != nil || got != 2 {
				t.Fatalf("original account's multiplier = %d, %v", got, err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			// Same-day grants reuse a scalar without touching even a closed database.
			if got, err := server.chatIdleMultiplier(primary, now); err != nil || got != 2 {
				t.Fatalf("cached multiplier unnecessarily queried the database: %d, %v", got, err)
			}
			if _, err := server.chatIdleMultiplier(primary, persistence.ChatTomeDayStart(now).Add(24*time.Hour)); err == nil {
				t.Fatal("yesterday's cached multiplier survived midnight")
			}
			store, err = persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			server.playerStore = store
			if got, err := server.chatIdleMultiplier(primary, persistence.ChatTomeDayStart(now).Add(24*time.Hour)); err != nil || got != 1 {
				t.Fatalf("expired one-day tome after restart = %d, %v", got, err)
			}
		})
	}
}

func TestChatTomeMidnightTimerUsesBeijingRatherThanHostTimezone(t *testing.T) {
	before := time.Date(2026, 10, 6, 0, 59, 59, 0, time.FixedZone("Tokyo", 9*60*60))
	if got := untilNextChatTomeMidnight(before); got != time.Second {
		t.Fatalf("midnight timer = %v, want 1 second", got)
	}
	if got := untilNextChatTomeMidnight(before.Add(time.Second)); got != 24*time.Hour {
		t.Fatalf("next midnight timer = %v, want 24 hours", got)
	}
}

func TestChatTomeProtocolUseAcrossMidnightIgnoresClientClock(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	member := newChatSession(uin, 1, 1, 0, nil, nil)
	member.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(4052, 2)}
	if err := store.Save(t.Context(), uin, member.Profile); err != nil {
		t.Fatal(err)
	}
	server := newChatTestServer(t, map[net.Conn]*connectionSession{nil: member})
	server.playerStore = store
	before := time.Date(2026, 10, 5, 23, 59, 59, 0, time.FixedZone("Beijing", 8*60*60))
	payload := binary.BigEndian.AppendUint32(nil, uin)
	payload = binary.BigEndian.AppendUint32(payload, 0xffffffff) // Forged client year 2106.
	payload = binary.BigEndian.AppendUint32(payload, 4052)
	packet := testLocalRoutedPacketWithPayload(t, game.UseItemInRoomCommand, 3, 0xffff, 1, uin, payload)
	for index, at := range []time.Time{before, before.Add(time.Second)} {
		if index == 1 {
			if got, err := server.chatIdleMultiplier(member, at); err != nil || got != 1 {
				t.Fatalf("first one-day tome survived midnight: %d, %v", got, err)
			}
		}
		result := server.handleRoomInventoryItemMessageAt(member, "midnight-use", packet, at)
		if result.result != "timed_card_4052_activated" {
			t.Fatalf("use at %v: %+v", at, result)
		}
		_, expiry, active, err := store.ActiveTimedEffect(t.Context(), uin, persistence.TimedEffectChatTome, at)
		if err != nil || !active || !expiry.Equal(persistence.ChatTomeDayStart(at).Add(24*time.Hour)) {
			t.Fatalf("client timestamp changed the server's day: %v/%t, %v", expiry, active, err)
		}
		if got, err := server.chatIdleMultiplier(member, at); err != nil || got != 2 {
			t.Fatalf("new day's explicit activation did not update the bonus: %d, %v", got, err)
		}
	}
}
