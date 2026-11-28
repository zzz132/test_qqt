package probe

import (
	"context"
	"fmt"
	"sort"
	"time"

	"qqtang/internal/protocol/game"
)

// Call under session.mu. A durable reload excludes expired rentals, but does
// not itself tell the legacy client's separate inventory cache to remove them.
func (session *connectionSession) trackInventoryExpiries(items []game.ItemInfo) {
	for _, item := range items {
		if item.NumOfItem == 0 || item.BuyTime == 0 || item.AvailPeriod == 0 || item.AvailPeriod == game.LocalPermanentAvailablePeriod {
			delete(session.inventoryExpiries, item.ItemID)
			continue
		}
		if session.inventoryExpiries == nil {
			session.inventoryExpiries = make(map[uint16]game.ItemInfo)
		}
		session.inventoryExpiries[item.ItemID] = item
	}
}

// Expiry already disables effects in persistence and settlement. A connected
// client's ITEM_INFO cache also needs an absolute refresh, even while idle in
// the hall. Only accounts with an expired visible item cause a database read.
func (server *Server) refreshExpiredInventories(now time.Time) {
	if server.playerStore == nil {
		return
	}
	server.liveMu.RLock()
	sessions := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session != nil && session.liveUIN.Load() != 0 {
			sessions = append(sessions, session)
		}
	}
	server.liveMu.RUnlock()
	for _, session := range sessions {
		if !session.mu.TryLock() {
			continue // The next tick retries a busy account.
		}
		server.refreshExpiredInventoryLocked(session, now)
		session.mu.Unlock()
	}
}

func (server *Server) refreshExpiredInventoryLocked(session *connectionSession, now time.Time) {
	if session.UIN == 0 || session.auxiliary {
		return
	}
	session.trackInventoryExpiries(session.Profile.Inventory)
	server.applyPendingSessionProfile(session)
	var expired []game.ItemInfo
	for _, item := range session.inventoryExpiries {
		if item.NumOfItem > 0 && item.ExpiredAt(now) {
			expired = append(expired, item)
		}
	}
	if len(expired) == 0 {
		return
	}
	sort.Slice(expired, func(i, j int) bool { return expired[i].ItemID < expired[j].ItemID })
	// Re-read once: a rental may have been renewed on an auxiliary shop socket
	// since this session last received its profile. Never delete that renewal.
	profile, err := server.playerStore.Load(context.Background(), session.UIN)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "inventory_expiry_refresh_failed",
			AccountID: fmt.Sprint(session.UIN), ErrorContext: err.Error()})
		return
	}
	for index, item := range expired {
		if current, ok := inventoryItemByID(profile.Inventory, item.ItemID); ok && current.ActiveAt(now) {
			expired[index] = current
		} else {
			item.NumOfItem, item.ItemStatus = 0, game.ItemStatusAvailable
			expired[index] = item
		}
	}
	// Keep the expired durable rental row for renewal; unused permanent cards
	// and permanent marriage rings are never candidates for this operation.
	session.replaceProfile(profile)
	for _, item := range expired {
		if item.NumOfItem == 0 {
			delete(session.inventoryExpiries, item.ItemID)
		}
	}
	server.sendPrimaryInventoryItemsRefresh(session.UIN, 0, expired)
}
