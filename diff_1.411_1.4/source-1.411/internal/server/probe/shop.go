package probe

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

// handleShopCatalogMessage handles type-3 traffic on the shop endpoint. Type 3
// and type 2 use independent client TCP objects, but EnterShop supplies both
// objects with the same QQTDir-advertised endpoint.
func (server *Server) handleShopCatalogMessage(session *connectionSession, connectionID string, data []byte) ([]byte, string, bool) {
	request, err := game.DecodeLocalShopListRequest(data)
	if err != nil {
		return nil, "", false
	}
	server.log(logEvent{
		Level: "info", Event: "shop_list_requested", ConnectionID: connectionID,
		AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.ShopListCommand),
		Result: fmt.Sprintf("client_%d_cs_%d_catalog_%d", request.ClientVersion, request.CSVersion, request.ShopListVersion),
	})
	if server.shopCatalog == nil {
		err = fmt.Errorf("shop catalog is unavailable")
	} else if err = server.bindAuxiliaryShopConnection(session, request.UIN); err == nil {
		version := server.shopCatalog.Version()
		response, buildErr := game.BuildLocalShopListCurrentWithReader(data, version, rand.Reader)
		if buildErr == nil {
			return response, fmt.Sprintf("qqt_shop_list_current_%d_client_%d", version, request.ShopListVersion), true
		}
		err = buildErr
	}
	server.log(logEvent{
		Level: "warn", Event: "shop_list_request_rejected", ConnectionID: connectionID,
		AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.ShopListCommand),
		Result: "rejected", ErrorContext: err.Error(),
	})
	return nil, "qqt_shop_list_rejected", true
}

// handleShopDealCommitByUINMessage completes the transaction-center's initial
// item snapshot. QQTDealer sets a native pending flag before sending 0x035C
// and clears it only after parsing the matching 0x0BD2 response. This request
// uses a fresh auxiliary socket, so it must be bound before the common
// authenticated-envelope check runs.
func (server *Server) handleShopDealCommitByUINMessage(session *connectionSession, connectionID string, data []byte) ([]byte, string, bool) {
	request, err := game.DecodeLocalDealCommitByUINRequest(data)
	if err != nil {
		return nil, "", false
	}
	if err = server.bindAuxiliaryShopConnection(session, request.UIN); err != nil {
		server.log(logEvent{
			Level: "warn", Event: "deal_commit_request_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.DealCommitByUINCommand),
			Result: "rejected", ErrorContext: err.Error(),
		})
		return nil, "qqt_deal_commit_rejected", true
	}
	response, err := game.BuildLocalDealCommitByUINSuccess(data)
	if err != nil {
		server.log(logEvent{
			Level: "error", Event: "deal_commit_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.DealCommitByUINCommand),
			Result: "rejected", ErrorContext: err.Error(),
		})
		return nil, "qqt_deal_commit_response_failed", true
	}
	server.log(logEvent{
		Level: "info", Event: "deal_commit_completed", ConnectionID: connectionID,
		AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.DealCommitByUINCommand),
		Result: fmt.Sprintf("empty_item_snapshot_type_%d", request.ItemType),
	})
	return response, "qqt_deal_commit_empty_snapshot", true
}

// handleShopType2SessionMessage handles purchases from the type-2 connection
// on the same QQTDir-advertised shop endpoint. Configuration messages remain
// owned by the login/config dispatcher.
func (server *Server) handleShopType2SessionMessage(session *connectionSession, connectionID string, data []byte) ([]byte, string, bool) {
	request, err := game.DecodeLocalShopBuyRequest(data)
	if err != nil {
		return nil, "", false
	}
	purchaseResponse, outcome, settleErr := server.settleShopPurchaseLocked(session, request)
	if settleErr != nil {
		purchaseResponse.ResultID = game.ShopBuyResultFailed
		purchaseResponse.ResultString = "购买失败，请稍后重试"
		server.log(logEvent{
			Level: "error", Event: "shop_purchase_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.ShopBuyCommand),
			Result: outcome, ErrorContext: settleErr.Error(),
		})
	}
	response, buildErr := game.BuildLocalShopBuyResponse(data, purchaseResponse)
	if buildErr != nil {
		server.log(logEvent{
			Level: "error", Event: "shop_purchase_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.ShopBuyCommand),
			Result: outcome, ErrorContext: buildErr.Error(),
		})
		return nil, "qqt_shop_purchase_response_failed", true
	}
	level := "info"
	if purchaseResponse.ResultID != game.ShopBuyResultSuccess {
		level = "warn"
	}
	serverVersion := uint32(0)
	if server.shopCatalog != nil {
		serverVersion = server.shopCatalog.Version()
	}
	server.log(logEvent{
		Level: level, Event: "shop_purchase_settled", ConnectionID: connectionID,
		AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.ShopBuyCommand),
		Result: fmt.Sprintf("%s_pay_type_%d_mixed_%d_commodity_%d_client_%d_request_catalog_%d_server_catalog_%d",
			outcome, request.PayType, request.AgreeMixedPayment, request.CommodityID,
			request.ClientVersion, request.CommodityVersion, serverVersion),
	})
	if outcome == "insufficient_game_money" {
		server.scheduleShopPurchaseFailureNotice(request.UIN, purchaseResponse.ResultString)
	}
	if purchaseResponse.ResultID == game.ShopBuyResultSuccess && len(purchaseResponse.ItemIDs) != 0 {
		if item, ok := inventoryItemByID(session.Profile.Inventory, uint16(purchaseResponse.ItemIDs[0])); ok {
			// RESPONSE_BUY subtracts the price from the native cached balance;
			// TicketLeft does not replace that sugar balance. Refresh committed
			// account balances and the separate QQTSection inventory. Send them only
			// after the purchase response has had time to clear QQTShop's native
			// busy lock, and deliver it on the primary hall connection rather
			// than the disposable shop socket.
			commodityID := request.CommodityID
			if _, purpleCard := persistence.PurpleStockDays(item.ItemID); purpleCard {
				// Purple cards share a legacy card resource. Refresh the warehouse
				// by its canonical item ID, without the native commodity path.
				commodityID = 0
			}
			server.schedulePurchasedItemRefresh(request.UIN, commodityID, item)
		}
	}
	return response, "qqt_shop_purchase_" + outcome, true
}

func inventoryItemByID(inventory []game.ItemInfo, itemID uint16) (game.ItemInfo, bool) {
	for _, item := range inventory {
		if item.ItemID == itemID {
			return item, true
		}
	}
	return game.ItemInfo{}, false
}

func (server *Server) schedulePurchasedItemRefresh(uin, commodityID uint32, item game.ItemInfo) {
	server.runAfter(100*time.Millisecond, func() {
		server.sendPrimaryShopRefresh(uin, commodityID, []game.ItemInfo{item})
	})
}

// The native buy callback debits its cached sugar balance. Correct that cache
// after it has consumed RESPONSE_BUY, using the proven absolute profile refresh
// that also updates the Python shop label. Read at delivery time so an earlier
// purchase cannot publish its balance over a later reward or purchase.
func (server *Server) sendPrimaryShopBalanceRefresh(uin uint32) {
	server.sendPrimaryShopRefresh(uin, 0, nil)
}

// Balance and purchased rows share one fresh account snapshot, queued while
// its mutation lock is held. Older scheduled purchases cannot publish stale
// balances or rental metadata over a more recent transaction.
func (server *Server) sendPrimaryShopRefresh(uin, commodityID uint32, items []game.ItemInfo) {
	if server.playerStore == nil || uin == 0 {
		return
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, candidate := range server.liveSessions {
		if candidate.liveUIN.Load() == uin && candidate.connection != nil {
			primary = candidate
			break
		}
	}
	server.liveMu.RUnlock()
	if primary == nil {
		return
	}
	primary.mu.Lock()
	defer primary.mu.Unlock()
	if primary.liveUIN.Load() != uin || primary.moderationKicked.Load() {
		return
	}
	template := primary.packetTemplate()
	if len(template) == 0 {
		return
	}
	players, err := server.players()
	if err == nil {
		err = players.ReadProfileSnapshot(context.Background(), uin, func(profile game.PlayerProfile) error {
			profile.PlayerID = primary.Profile.PlayerID
			profile.SectionID = primary.Profile.SectionID
			profile.GameInfo.RoleID = primary.selectedRoleID()
			primary.replaceProfile(profile)
			view, viewErr := server.effectivePublicProfile(context.Background(), uin, profile, time.Now())
			if viewErr != nil {
				return viewErr
			}
			packet, buildErr := game.BuildLocalPointsRefreshNotification(template, game.PointsRefreshNotification{
				UIN: uin, Time: uint32(time.Now().Unix()), GameInfo: view.GameInfo,
				Identity: view.Identity, Honor: view.Honor, Patterns: view.PatternPoints,
			})
			if buildErr != nil {
				return buildErr
			}
			if !server.enqueueTCPIfCurrent(primary.connection, primary.connectionID, primary.localAddress, primary.remoteAddress, packet, "qqt_shop_committed_balances", func() bool {
				return primary.liveUIN.Load() == uin && !primary.transportClosed.Load() && !primary.moderationKicked.Load()
			}) {
				return fmt.Errorf("shop balance refresh was not queued")
			}
			return server.enqueuePrimaryInventorySnapshot(uin, commodityID, items, profile)
		})
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "shop_balance_refresh_failed", ConnectionID: primary.connectionID,
			AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
}

func (server *Server) scheduleShopPurchaseFailureNotice(uin uint32, message string) {
	if uin == 0 || message == "" {
		return
	}
	server.runAfter(100*time.Millisecond, func() {
		server.sendShopPurchaseFailureNotice(uin, message)
	})
}

func (server *Server) sendShopPurchaseFailureNotice(uin uint32, message string) {
	server.sendUINNotification(uin, "qqt_shop_purchase_failed_notice", func(template []byte) ([]byte, error) {
		return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{
			SourceUIN: uin, Nickname: "系统", Content: message,
		})
	})
}

func (server *Server) scheduleInventoryStatusRefresh(uin uint32, items []game.ItemInfo) {
	if len(items) == 0 {
		return
	}
	absolute := append([]game.ItemInfo(nil), items...)
	server.runAfter(100*time.Millisecond, func() {
		server.sendPrimaryInventoryItemsRefresh(uin, 0, absolute)
	})
}

func (server *Server) sendPrimaryInventoryItemRefresh(uin, commodityID uint32, item game.ItemInfo) {
	server.sendPrimaryInventoryItemsRefresh(uin, commodityID, []game.ItemInfo{item})
}

func (server *Server) sendPrimaryInventoryItemsRefresh(uin, commodityID uint32, items []game.ItemInfo) {
	if len(items) == 0 {
		return
	}
	publish := func(profile game.PlayerProfile) error {
		return server.enqueuePrimaryInventorySnapshot(uin, commodityID, items, profile)
	}
	var err error
	if server.playerStore != nil {
		var players *application.PlayerService
		players, err = server.players()
		if err == nil {
			err = players.ReadProfileSnapshot(context.Background(), uin, publish)
		}
	} else {
		err = publish(game.PlayerProfile{Inventory: items})
	}
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "committed_inventory_refresh_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
	}
}

// enqueuePrimaryInventorySnapshot only encodes and enqueues the supplied snapshot.
// A durable caller must hold the account mutation lock. This helper must never
// call PlayerService, reacquire that lock, or wait for network I/O.
func (server *Server) enqueuePrimaryInventorySnapshot(uin, commodityID uint32, items []game.ItemInfo, profile game.PlayerProfile) error {
	if len(items) == 0 {
		return nil
	}
	server.liveMu.RLock()
	var primary *connectionSession
	for _, candidate := range server.liveSessions {
		// Auxiliary shop sockets deliberately keep liveUIN at zero, so the
		// atomic owner identity alone distinguishes the primary hall session.
		if candidate.liveUIN.Load() != uin || candidate.connection == nil {
			continue
		}
		primary = candidate
		break
	}
	server.liveMu.RUnlock()
	if primary == nil {
		server.log(logEvent{
			Level: "warn", Event: "shop_inventory_refresh_skipped", AccountID: fmt.Sprint(uin),
			Result: fmt.Sprintf("items_%d", len(items)), ErrorContext: "primary hall session is unavailable",
		})
		return nil
	}
	template := primary.packetTemplate()
	if len(template) == 0 {
		server.log(logEvent{
			Level: "warn", Event: "shop_inventory_refresh_skipped", ConnectionID: primary.connectionID,
			AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("items_%d", len(items)),
			ErrorContext: "primary hall session has no packet template",
		})
		return nil
	}
	// Expiry/start callers may already own session.mu. Use the account lock
	// and atomic routing identity here; never acquire that session lock again.
	current := func() bool {
		return primary.liveUIN.Load() == uin && !primary.transportClosed.Load() && !primary.moderationKicked.Load()
	}
	if !current() {
		return nil
	}
	latest := make([]game.ItemInfo, 0, len(items))
	seen := make(map[uint16]bool)
	for _, requested := range items {
		if seen[requested.ItemID] {
			continue
		}
		seen[requested.ItemID] = true
		item, ok := inventoryItemByID(profile.Inventory, requested.ItemID)
		if !ok {
			item = game.NewPermanentItemInfo(requested.ItemID, 0)
		}
		latest = append(latest, item)
	}
	for len(latest) != 0 {
		count := min(len(latest), 20)
		packet, err := buildInventoryItemsRefreshPacket(template, uin, commodityID, latest[:count])
		if err != nil {
			return err
		}
		if !server.enqueueTCPIfCurrent(primary.connection, primary.connectionID, primary.localAddress, primary.remoteAddress, packet, "qqt_inventory_committed_absolute", current) {
			return fmt.Errorf("primary inventory refresh was not queued")
		}
		latest = latest[count:]
	}
	if authoreditems.IsBlastWave(commodityID) && primary.blastWaveReady.Load() {
		// The native bag may omit this extension category. Publish its complete
		// ownership/wearer view after ITEMADD, under the same account lock, so
		// even a delayed renewal refresh uses the latest committed inventory.
		packet, err := game.BuildLocalRawSectionChatNotification(template, blastWaveInventoryRecord(uin, profile.Inventory))
		if err != nil {
			return err
		}
		if !server.enqueueTCPIfCurrent(primary.connection, primary.connectionID, primary.localAddress, primary.remoteAddress,
			packet, "qqt_blast_wave_purchase_snapshot", current) {
			return fmt.Errorf("primary blast wave snapshot was not queued")
		}
	}
	return nil
}

func buildInventoryItemsRefreshPacket(template []byte, uin, commodityID uint32, items []game.ItemInfo) ([]byte, error) {
	return game.BuildLocalPlayerItemAddNotification(template, game.PlayerItemAddNotification{
		UIN: uin, Time: uint32(time.Now().Unix()), SourceUIN: uin,
		CommodityID: commodityID, Items: items,
	})
}

// settleShopPurchaseLocked requires the caller to hold session.mu. The TCP
// dispatcher already does so for the complete decode/settle/respond cycle.
func (server *Server) settleShopPurchaseLocked(session *connectionSession, request game.ShopBuyRequest) (game.ShopBuyResponse, string, error) {
	response := game.ShopBuyResponse{
		ResultID: game.ShopBuyResultFailed, DealType: request.DealType,
		PayType: request.PayType, CommodityID: request.CommodityID,
	}
	if session == nil {
		return response, "rejected", fmt.Errorf("shop purchase session is nil")
	}
	if session.UIN == 0 {
		if err := server.bindAuxiliaryShopConnection(session, request.UIN); err != nil {
			return response, "rejected", err
		}
	}
	if session.UIN != request.UIN {
		return response, "rejected", fmt.Errorf("shop purchase UIN %d does not match session UIN %d", request.UIN, session.UIN)
	}
	if server.shopCatalog == nil || server.playerStore == nil {
		return response, "rejected", fmt.Errorf("shop catalog or player store is unavailable")
	}
	if request.DealType != game.ShopDealTypePurchase {
		response.ResultString = "当前购买方式暂不支持"
		return response, fmt.Sprintf("unsupported_deal_type_%d", request.DealType), nil
	}
	players, err := server.players()
	if err != nil {
		return response, "persistence_failed", err
	}
	quantity := shopPurchaseQuantity(request)
	purchase, err := players.PurchaseCommodityQuantityGuarded(context.Background(), request.UIN, server.shopCatalog, request.CommodityID,
		applicationPaymentMethod(request.PayType), request.AgreeMixedPayment != 0, quantity, func() (func(), error) { return server.lockSignedShopPurchase(session, request.UIN) })
	if err != nil {
		return response, "persistence_failed", err
	}
	response.ResultString = purchase.Message
	if purchase.Product.CommodityID != 0 && request.PayType == game.ShopPayTypeGameMoney {
		response.PayMoney = purchase.Product.SugarPrice
	}
	switch purchase.Status {
	case application.PurchaseUnknownCommodity:
		return response, "unknown_commodity", nil
	case application.PurchaseUnsupportedMethod:
		return response, fmt.Sprintf("unsupported_pay_type_%d", request.PayType), nil
	case application.PurchaseExternalFunds:
		return response, fmt.Sprintf("external_funds_unavailable_pay_type_%d", request.PayType), nil
	case application.PurchaseInsufficientFunds:
		session.replaceProfile(purchase.Profile)
		response.ResultString = fmt.Sprintf("糖币不足：需要%d，当前%d", purchase.Product.SugarPrice, purchase.BalanceLeft)
		response.TicketLeft = purchase.BalanceLeft
		return response, "insufficient_game_money", nil
	case application.PurchaseAlreadyOwned:
		return response, "already_owned", nil
	case application.PurchaseInventoryFull:
		return response, "inventory_full", nil
	case application.PurchaseSuccess:
	default:
		return response, "persistence_failed", fmt.Errorf("unknown application purchase status %q", purchase.Status)
	}
	// handleTCP serializes every message for this connection under session.mu.
	// Do not lock it again here: sync.Mutex is not re-entrant, and only the
	// successful purchase path reaches this profile replacement.
	session.replaceProfile(purchase.Profile)
	server.syncPrimarySessionProfile(session, request.UIN, session.Profile)

	response.ResultID = game.ShopBuyResultSuccess
	response.ItemIDs = []uint32{uint32(purchase.Product.ItemID)}
	response.TicketLeft = purchase.BalanceLeft
	return response, fmt.Sprintf("success_item_%d_money_%d", purchase.Product.ItemID, purchase.BalanceLeft), nil
}

func shopPurchaseQuantity(request game.ShopBuyRequest) uint32 {
	if request.PayType != game.ShopPayTypeGameMoney || request.AgreeMixedPayment == 0 {
		return 1
	}
	return uint32(request.AgreeMixedPayment)
}

func applicationPaymentMethod(payType game.ShopPaymentMethod) application.PaymentMethod {
	switch payType {
	case game.ShopPayTypeQCoin:
		return application.PaymentQCoin
	case game.ShopPayTypeQPoint:
		return application.PaymentQPoint
	case game.ShopPayTypeGameMoney:
		return application.PaymentGameMoney
	case game.ShopPayTypeKubiGem:
		return application.PaymentKubiGem
	case game.ShopPayTypeVNet:
		return application.PaymentVNet
	default:
		return application.PaymentMethod(0xFF)
	}
}
