package probe

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/protocol/game"
)

func inventoryPageFrames(template []byte, uin uint32, profile game.PlayerProfile, previous []game.ItemInfo, page int, delta bool) ([]byte, game.InventoryPage, error) {
	view := profile.ClientInventoryPage(page)
	wanted := make(map[uint16]bool, len(view.Items))
	for _, item := range view.Items {
		wanted[item.ItemID] = true
	}
	seen := make(map[uint16]bool)
	changes := make([]game.ItemInfo, 0, len(profile.Inventory)+len(previous)+len(view.Items))
	removals := [][]game.ItemInfo{previous}
	if !delta {
		removals = append(removals, profile.Inventory)
	}
	for _, rows := range removals {
		for _, item := range rows {
			if !wanted[item.ItemID] && !seen[item.ItemID] {
				seen[item.ItemID] = true
				changes = append(changes, game.NewPermanentItemInfo(item.ItemID, 0))
			}
		}
	}
	// All removals precede all additions, including across 20-row packets.
	// The native updater can recycle holes without ever exceeding 500 slots.
	old := make(map[uint16]game.ItemInfo, len(previous))
	if delta {
		for _, item := range previous {
			old[item.ItemID] = item
		}
	}
	for _, item := range view.Items {
		if !delta || old[item.ItemID] != item {
			changes = append(changes, item)
		}
	}
	var frames []byte
	for len(changes) != 0 {
		n := min(game.MaxPlayerItemAddItems, len(changes))
		packet, err := game.BuildLocalPlayerItemAddNotification(template, game.PlayerItemAddNotification{
			UIN: uin, SourceUIN: uin, Time: uint32(time.Now().Unix()), Items: changes[:n],
		})
		if err != nil {
			return nil, view, err
		}
		frames = append(frames, packet...)
		changes = changes[n:]
	}
	return frames, view, nil
}

func (server *Server) handleInventoryPageCommand(session *connectionSession, packet, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "inventory_page_invalid"}
	if session == nil || session.UIN == 0 || len(args) != 4 || (args[1] != "page" && args[1] != "flow" && args[1] != "count") || len(args[3]) != 16 {
		return result
	}
	inspection, inspectErr := game.InspectLocalPacket(packet)
	if inspectErr != nil || inspection.EnvelopeUIN != session.UIN {
		return result
	}
	if inspection.Command == game.SectionChatCommand {
		request, decodeErr := game.DecodeLocalSectionChatRequest(packet)
		if decodeErr != nil || request.UIN != session.UIN {
			return result
		}
	}
	if _, err := hex.DecodeString(args[3]); err != nil {
		return result
	}
	pageBits := 8
	if args[1] == "flow" {
		pageBits = 16
	}
	page, err := strconv.ParseUint(args[2], 10, pageBits)
	if err != nil {
		return result
	}
	countOnly := args[1] == "count"
	status := "ok"
	view := game.InventoryPage{Pages: 1, Total: len(session.Profile.Inventory)}
	if inRoom || session.RoomID != 0 || session.CurrentGameID != 0 {
		status = "lobby_only"
	} else if time.Now().Before(session.inventoryPageNext) {
		status = "busy"
	} else {
		session.inventoryPageNext = time.Now().Add(time.Second)
		players, loadErr := server.players()
		if loadErr == nil && countOnly {
			view.Total, loadErr = players.InventoryKindCount(context.Background(), session.UIN, time.Now())
		} else if loadErr == nil {
			loadErr = players.ReadProfileSnapshot(context.Background(), session.UIN, func(profile game.PlayerProfile) error {
				// ReadProfileSnapshot projects current equipment under the account
				// lock; preserve this connection's selected native character.
				profile.GameInfo.RoleID = session.selectedRoleID()
				version := session.inventoryOutboundVersion.Load()
				delta := session.inventoryPageItems != nil && session.inventoryPageVersion == version
				frames, current, frameErr := inventoryPageFrames(packet, session.UIN, profile, session.inventoryPageItems, int(page), delta)
				if frameErr != nil {
					return frameErr
				}
				// Queue under the account lock. A later purchase or GM refresh
				// cannot publish newer rows ahead of this older page snapshot.
				// This is a nonblocking enqueue; network I/O owns no account lock.
				if len(frames) != 0 && !server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, frames, "inventory_page_rows") {
					return fmt.Errorf("inventory page was not queued")
				}
				view = current
				session.inventoryPageItems = append([]game.ItemInfo(nil), view.Items...)
				session.inventoryPageVersion = version
				session.replaceProfile(profile)
				return nil
			})
		}
		if loadErr != nil {
			status = "unavailable"
			result.beforeResponse = nil
		}
	}
	message := fmt.Sprintf("QQT_INVENTORY|%d|%s|%s|%d|%d|%d|%d", session.UIN, args[3], status, view.Index, view.Pages, view.Total, game.MaxInventoryKindCount)
	result.followUp, _ = game.BuildLocalRawSectionChatNotification(packet, message)
	result.beforeResult, result.followUpResult, result.result = "inventory_page_rows", "inventory_page_receipt", "inventory_page_"+status
	return result
}
