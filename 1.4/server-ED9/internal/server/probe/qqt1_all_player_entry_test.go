package probe

import (
	"fmt"
	"net"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestQQT1LostForestPeerWithoutFeatherCanEnter(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 3)); err != nil {
		t.Fatal(err)
	}
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
	prepared, err := server.prepareAdventureRoomMatchStart(owner, request)
	if err != nil || len(prepared.bossSummonRefreshes) != 1 || prepared.bossSummonRefreshes[0].UIN != owner.UIN {
		t.Fatalf("owner-only admission: %+v %v", prepared, err)
	}
	item, found, err := server.playerStore.InventoryItem(t.Context(), owner.UIN, lostForestFeatherItemID)
	if err != nil || !found || item.NumOfItem != 2 {
		t.Fatalf("owner debit %+v %v", item, err)
	}
	if item, found, err := server.playerStore.InventoryItem(t.Context(), peer.UIN, lostForestFeatherItemID); err != nil || (found && item.NumOfItem != 0) {
		t.Fatalf("peer changed %+v %v", item, err)
	}
	if owner.CurrentGameID == 0 || server.roomSignupSnapshot(owner.RoomID).Phase != roomstate.PhaseInMatch {
		t.Fatal("no match allocated")
	}
}

func TestQQT1LostForestChargesRosterOnlyAndRejectsDuplicateStart(t *testing.T) {
	for _, count := range []int{1, 3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			server, sessions := lostForestEntryPartyWithCount(t, count)
			owner := sessions[0]
			if count == 1 {
				// Preserve the existing solo-adventure ownership gate.
				card := game.NewPermanentItemInfo(game.SinglePlayerAdventureCardItemID, 1)
				owner.Profile.Inventory = append(owner.Profile.Inventory, card)
				if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, card); err != nil {
					t.Fatal(err)
				}
			}
			for _, member := range sessions {
				if err := server.playerStore.SetInventoryItem(t.Context(), member.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 2)); err != nil {
					t.Fatal(err)
				}
			}
			// Extra connections are not participants and need not own a ticket.
			for _, auxiliary := range []bool{false, true} {
				profile := game.DefaultPlayerProfile()
				profile.PlayerID = 99
				extra := &connectionSession{Profile: profile, auxiliary: auxiliary}
				extra.setUIN(2_000_000)
				extra.setRoomID(owner.RoomID)
				extra.spectatingRoomID.Store(uint32(owner.RoomID))
				left, right := net.Pipe()
				t.Cleanup(func() { left.Close(); right.Close() })
				server.liveSessions[left] = extra
			}
			request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, owner.RoomID, owner.UIN, nil)
			prepared, err := server.prepareAdventureRoomMatchStart(owner, request)
			if err != nil || len(prepared.bossSummonRefreshes) != 1 {
				t.Fatalf("start %d players: refresh=%+v err=%v", count, prepared.bossSummonRefreshes, err)
			}
			if _, err = server.prepareAdventureRoomMatchStart(owner, request); err == nil {
				t.Fatal("duplicate start consumed tickets again")
			}
			for _, member := range sessions {
				item, _, err := server.playerStore.InventoryItem(t.Context(), member.UIN, lostForestFeatherItemID)
				want := uint32(2)
				if member == owner {
					want = 1
				}
				if err != nil || item.NumOfItem != want {
					t.Fatalf("participant %d quantity want %d: %+v, %v", member.UIN, want, item, err)
				}
			}
		})
	}
}

func TestQQT1LostForestMissingAuthenticatedPeerDoesNotDebit(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	for _, member := range sessions {
		if err := server.playerStore.SetInventoryItem(t.Context(), member.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 2)); err != nil {
			t.Fatal(err)
		}
	}
	participants, err := server.localAdventureParticipants(owner)
	if err != nil {
		t.Fatal(err)
	}
	peer.transportClosed.Store(true)
	if _, err = server.consumeAdventureEntry(owner, 1800, participants); err == nil {
		t.Fatal("disconnected participant charged through a stale identity")
	}
	for _, member := range sessions {
		item, _, err := server.playerStore.InventoryItem(t.Context(), member.UIN, lostForestFeatherItemID)
		if err != nil || item.NumOfItem != 2 {
			t.Fatal("unresolvable roster partially consumed tickets")
		}
	}
}

func TestQQT1LostForestReadyAdmissionRequiresOnlyStoredOwnerFeather(t *testing.T) {
	server, sessions := lostForestEntryParty(t)
	owner, peer := sessions[0], sessions[1]
	if err := server.playerStore.SetInventoryItem(t.Context(), owner.UIN, game.NewPermanentItemInfo(lostForestFeatherItemID, 3)); err != nil {
		t.Fatal(err)
	}
	peer.Profile.Inventory = append(peer.Profile.Inventory, game.NewPermanentItemInfo(lostForestFeatherItemID, 1))
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	if !server.roomReadyStartable(state, state.Snapshot()) {
		t.Fatal("peer without a feather blocks owner admission")
	}
	item, _, err := server.playerStore.InventoryItem(t.Context(), owner.UIN, lostForestFeatherItemID)
	if err != nil || item.NumOfItem != 3 {
		t.Fatal("read-only admission debited a ticket")
	}
}
