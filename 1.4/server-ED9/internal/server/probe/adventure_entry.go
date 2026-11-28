package probe

import (
	"context"
	"errors"
	"fmt"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

const lostForestFeatherItemID = uint16(473)

var errLostForestFeatherRequired = errors.New("lost forest requires the owner's elf feather")

// Called only after all start payloads and room validation have succeeded.
// The room actor serializes starts; the account transaction rechecks ownership
// and debits only the owner in one atomic transaction. The complete roster is
// still authenticated; peers, spectators and auxiliary connections never pay.
// Stage changes and the client-only practice mode do not call this path.
func (server *Server) consumeAdventureEntry(session *connectionSession, mapID uint32, participants []match.AdventureParticipant) ([]inventoryAbsoluteRefresh, error) {
	if mapID < 1800 || mapID > 1804 {
		return nil, nil
	}
	players, err := server.players()
	if err != nil {
		return nil, err
	}
	ownerUIN := sessionWorldUIN(session)
	if len(participants) == 0 || ownerUIN == 0 {
		return nil, fmt.Errorf("lost forest entry has no authenticated participants")
	}
	// Use published routing identities without locking another dispatcher.
	// Recheck world membership so a stale/auxiliary room projection cannot pay
	// for another actor, and do not infer account IDs from wire PlayerIDs.
	uins := map[uint16]uint32{session.Profile.PlayerID: ownerUIN}
	server.liveMu.RLock()
	for _, live := range server.liveSessions {
		if live == nil || live == session || live.auxiliary || live.transportClosed.Load() || live.moderationKicked.Load() || live.liveRoomID.Load() != uint32(session.RoomID) {
			continue
		}
		playerID, uin := uint16(live.livePlayerID.Load()), live.liveUIN.Load()
		if playerID != 0 && uin != 0 {
			uins[playerID] = uin
		}
	}
	server.liveMu.RUnlock()
	requests := make([]persistence.InventoryConsumption, 0, 1)
	seen := make(map[uint32]bool, len(participants))
	for _, participant := range participants {
		uin := uins[participant.PlayerID]
		binding, _, present := server.worldState().PlayerRoom(uin)
		if uin == 0 || seen[uin] || !present || binding.RoomID != session.RoomID || binding.PlayerID != participant.PlayerID {
			return nil, fmt.Errorf("lost forest participant %d has no unique room account", participant.PlayerID)
		}
		seen[uin] = true
		if uin == ownerUIN {
			requests = append(requests, persistence.InventoryConsumption{UIN: uin, ItemID: lostForestFeatherItemID, Quantity: 1})
		}
	}
	if !seen[ownerUIN] {
		return nil, fmt.Errorf("lost forest entry roster omits the owner")
	}
	profiles, err := players.ConsumeInventoryItems(context.Background(), requests)
	if errors.Is(err, persistence.ErrInventoryItemMissing) {
		return nil, errLostForestFeatherRequired
	}
	if err != nil {
		return nil, fmt.Errorf("consume lost forest entry: %w", err)
	}
	refreshes := make([]inventoryAbsoluteRefresh, 0, len(requests))
	for _, request := range requests {
		profile := profiles[request.UIN]
		if request.UIN == ownerUIN {
			session.replaceProfile(profile)
		}
		server.syncPrimarySessionProfile(session, request.UIN, profile)
		item, exists := inventoryItemByID(profile.Inventory, lostForestFeatherItemID)
		if !exists {
			item = game.NewPermanentItemInfo(lostForestFeatherItemID, 0)
		}
		refreshes = append(refreshes, inventoryAbsoluteRefresh{UIN: request.UIN, CommodityID: uint32(lostForestFeatherItemID), Item: item})
	}
	return refreshes, nil
}
