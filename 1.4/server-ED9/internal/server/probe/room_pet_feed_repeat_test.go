package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func roomPetFeedCommandFixture(t *testing.T) (*Server, *connectionSession, net.Conn, game.PetInfo) {
	t.Helper()
	server, sessions, clients := newStaffKickRoom(t, 0, 1)
	cleanupTestTCPSenders(t, server)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "room-feed.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	actor := sessions[4]
	actor.Profile.GameInfo.Money = 10000
	actor.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(26002, 6), game.NewPermanentItemInfo(25002, 2), game.NewPermanentItemInfo(27001, 2)}
	if err = store.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		t.Fatal(err)
	}
	pet, err := store.GrantPet(t.Context(), actor.UIN, 25001, "feed")
	if err != nil {
		t.Fatal(err)
	}
	server.petFoodsByItem = map[uint16]petcatalog.FoodLink{26002: {ItemID: 26002, Complete: true, Effect: petcatalog.FoodEffect{Experience: 10}}}
	server.petCardsByItem = map[uint16]petcatalog.CardLink{25002: {ItemID: 25002, PetTypeID: 25002, Name: "adopt"}}
	server.petSkillBooksByItem = map[uint16]petcatalog.SkillBookLink{27001: {ItemID: 27001, Skill: petcatalog.SkillDefinition{SkillID: 51, Level: 1, Learned: true}}}
	server.petExperienceTable = []uint32{0, 180, 580, 1380, 2920, 5230, 8570, 16490, 29810, 51410}
	return server, actor, clients[4], pet
}

func TestRoomPetFeedTokenQueuedProfilesRetainLaterPurchaseRewardAndRouting(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 9013, Category: "platform", ResourceID: 9013, Name: "金锤"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 9013, Category: "platform", ResourceID: 9013, Name: "金锤"}}, shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	server.shopCatalog = catalog
	auxConn, auxClient := net.Pipe()
	t.Cleanup(func() { auxConn.Close(); auxClient.Close() })
	aux := &connectionSession{UIN: actor.UIN, Profile: actor.Profile, auxiliary: true, connection: auxConn}
	aux.liveUIN.Store(actor.UIN)
	server.liveSessions[auxConn] = aux
	template := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, actor.RoomID, actor.UIN, nil)
	command := roomPetTokenCommand(fmt.Sprintf("%032x", 71), actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	result, _ := server.handlePlayerFeatureCommand(actor, template, command, true)
	if result.postResponse == nil {
		t.Fatal("missing delayed result")
	}
	room, playerID, role := actor.RoomID, actor.Profile.PlayerID, actor.selectedRoleID()
	actor.mu.Lock()
	purchase, _, err := settleShopPurchaseUnderConnectionLock(t, server, aux, game.ShopBuyRequest{UIN: actor.UIN,
		CommodityID: 9013, DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1})
	if err != nil || purchase.ResultID != game.ShopBuyResultSuccess {
		actor.mu.Unlock()
		t.Fatalf("actual concurrent shop=%+v %v", purchase, err)
	}
	players, err := server.players()
	if err == nil {
		_, _, err = players.ApplyCompetitiveSettlement(t.Context(), actor.UIN, actor.Profile,
			application.CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: 1000})
	}
	if err != nil {
		actor.mu.Unlock()
		t.Fatal(err)
	}
	// Both target session mutexes remain occupied. An account-locked publisher
	// must queue CAS invalidations and cannot block acquiring either one.
	aux.mu.Lock()
	reads := readChatPackets(client, 3)
	published := make(chan struct{})
	go func() { result.postResponse(); close(published) }()
	select {
	case <-published:
	case <-time.After(3 * time.Second):
		aux.mu.Unlock()
		actor.mu.Unlock()
		t.Fatal("account snapshot publisher waited for a session lock")
	}
	aux.mu.Unlock()
	for index := 0; index < 3; index++ {
		if read := <-reads; read.err != nil {
			actor.mu.Unlock()
			t.Fatal(read.err)
		}
	}
	for _, target := range []*connectionSession{actor, aux} {
		pending := target.pendingProfile.Load()
		if pending == nil {
			actor.mu.Unlock()
			t.Fatal("missing queued profile after committed feeding")
		}
		food, foodFound := inventoryItemByID(pending.Inventory, 26002)
		hammer, hammerFound := inventoryItemByID(pending.Inventory, 9013)
		if !foodFound || !hammerFound || food.NumOfItem != 5 || hammer.NumOfItem != 1 || pending.GameInfo.Money != 9500 {
			actor.mu.Unlock()
			t.Fatalf("pending cache lost committed food/purchase/reward=%+v", pending)
		}
	}
	server.applyPendingSessionProfile(actor)
	if actor.RoomID != room || actor.Profile.PlayerID != playerID || actor.selectedRoleID() != role {
		actor.mu.Unlock()
		t.Fatal("pet refresh changed actor room/role routing")
	}
	if err := players.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
		actor.mu.Unlock()
		t.Fatal(err)
	}
	actor.mu.Unlock()
	durable, err := server.playerStore.Load(t.Context(), actor.UIN)
	food, _ := inventoryItemByID(durable.Inventory, 26002)
	hammer, _ := inventoryItemByID(durable.Inventory, 9013)
	if err != nil || food.NumOfItem != 5 || hammer.NumOfItem != 1 || durable.GameInfo.Money != 9500 {
		t.Fatalf("later save restored consumed food or rolled back purchase/reward: %+v %v", durable, err)
	}
}

func roomPetTokenCommand(token string, roomID uint16, event game.PetEventID, petID uint32, itemID uint16) string {
	return fmt.Sprintf("/qqt room-pet-sync use %s %d %d %d %d", token, roomID, event, petID, itemID)
}

func runRoomPetTokenCommand(t *testing.T, server *Server, actor *connectionSession, client net.Conn, command, state string, wantReason ...string) string {
	t.Helper()
	chatCommand := uint16(game.RoomChatCommand)
	if actor.RoomID == 0 {
		chatCommand = game.SectionChatCommand
	}
	template := testLocalRoutedPacketWithPayload(t, chatCommand, 3, 0xffff, actor.RoomID, actor.UIN, nil)
	actor.mu.Lock()
	server.applyPendingSessionProfile(actor)
	result, handled := server.handlePlayerFeatureCommand(actor, template, command, actor.RoomID != 0)
	actor.mu.Unlock()
	if !handled || !result.handled || result.postResponse == nil {
		t.Fatalf("control did not return a completion: %+v command=%q", result, command)
	}
	packetCount := 3
	if state == "unknown" || state == "2" || strings.Contains(result.result, "conflict") {
		packetCount = 1
	} else if state == "1" {
		receipt, found, err := server.playerStore.RoomPetOperation(t.Context(), actor.UIN, strings.Fields(command)[3])
		if err != nil {
			t.Fatal(err)
		}
		if found && !strings.HasPrefix(receipt.Reason, "cancelled") {
			packetCount = 4
		}
	}
	if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reads := readChatPackets(client, packetCount)
	result.postResponse()
	var marker string
	for index := 0; index < packetCount; index++ {
		read := <-reads
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		if packetCount >= 3 && index == 0 {
			pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
			if err != nil {
				t.Fatal(err)
			}
			wantPacket, err := game.BuildLocalPlayerPetsRefresh(template, server.projectPetsForClient(pets))
			want, inspectErr := game.InspectLocalPacket(wantPacket)
			if err != nil || inspectErr != nil || packet.Command != game.PlayerPetsCommand || !reflect.DeepEqual(packet.Payload, want.Payload) {
				t.Fatalf("pet cache differs from SQLite: command=%d err=%v %v", packet.Command, err, inspectErr)
			}
		} else if packetCount == 4 && index == 2 {
			receipt, _, err := server.playerStore.RoomPetOperation(t.Context(), actor.UIN, strings.Fields(command)[3])
			if err != nil {
				t.Fatal(err)
			}
			text := roomPetOperationUserMessage(receipt.Reason)
			if len(wantReason) != 0 {
				text = wantReason[0]
			}
			wantPacket, err := game.BuildLocalSystemMessageNotification(template, text)
			want, inspectErr := game.InspectLocalPacket(wantPacket)
			if err != nil || inspectErr != nil || packet.Command != game.SystemMessageNotifyCommand || !reflect.DeepEqual(packet.Payload, want.Payload) {
				t.Fatalf("missing private refusal before completion: got=%x want=%x err=%v %v", packet.Payload, want.Payload, err, inspectErr)
			}
		} else if index == packetCount-1 {
			marker = roomPetRecordFromPacket(t, read.packet)
			if !strings.HasSuffix(marker, "|"+state) || !strings.HasPrefix(marker, fmt.Sprintf("QQT_ROOM_PET|2|%d|", actor.UIN)) {
				t.Fatalf("completion=%q want state=%s", marker, state)
			}
		} else {
			// The absolute item refresh must contain the same current quantity
			// as SQLite, including a zero-quantity depletion record.
			parts := strings.Fields(command)
			token := parts[3]
			receipt, found, err := server.playerStore.RoomPetOperation(t.Context(), actor.UIN, token)
			if err != nil || !found {
				t.Fatalf("cache refresh without journal=%v %v", found, err)
			}
			profile, err := server.playerStore.Load(t.Context(), actor.UIN)
			if err != nil {
				t.Fatal(err)
			}
			item := game.NewPermanentItemInfo(receipt.ItemID, 0)
			if current, owned := inventoryItemByID(profile.Inventory, receipt.ItemID); owned {
				item = current
			}
			wantPacket, err := game.BuildLocalPlayerItemAddNotification(template, game.PlayerItemAddNotification{UIN: actor.UIN,
				Time: binary.BigEndian.Uint32(packet.Payload[4:8]), SourceUIN: actor.UIN, Items: []game.ItemInfo{item}})
			want, inspectErr := game.InspectLocalPacket(wantPacket)
			if err != nil || inspectErr != nil || !reflect.DeepEqual(packet.Payload, want.Payload) {
				t.Fatalf("inventory cache differs from SQLite: got=%x want=%x err=%v %v", packet.Payload, want.Payload, err, inspectErr)
			}
		}
	}
	return marker
}

func TestRoomPetFeedTokenMissingFoodExplainsRefusalAndAllowsNewUse(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	if err := server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(26002, 0)); err != nil {
		t.Fatal(err)
	}
	runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", 81), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "1", "道具数量不足，请补充后再试。")
	if err := server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(26002, 2)); err != nil {
		t.Fatal(err)
	}
	runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", 82), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "0")
	item, _, err := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
	if err != nil || item.NumOfItem != 1 {
		t.Fatalf("refusal retry remained locked or double spent=%+v %v", item, err)
	}
}

type roomPetProjectionFailureRepository struct {
	*persistence.PlayerStore
	fail atomic.Bool
}

func (repository *roomPetProjectionFailureRepository) ListPets(ctx context.Context, uin uint32) ([]game.PetInfo, error) {
	if repository.fail.Swap(false) {
		return nil, fmt.Errorf("injected post-commit pet refresh failure")
	}
	return repository.PlayerStore.ListPets(ctx, uin)
}

func TestRoomPetFeedTokenPostCommitRefreshFailureReconcilesWithoutSecondDebit(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	repository := &roomPetProjectionFailureRepository{PlayerStore: server.playerStore}
	players, err := application.NewPlayerService(repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = players
	repository.fail.Store(true)
	token := fmt.Sprintf("%032x", 90)
	command := roomPetTokenCommand(token, actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	runRoomPetTokenCommand(t, server, actor, client, command, "2")
	runRoomPetTokenCommand(t, server, actor, client, "/qqt room-pet-sync status "+token, "0")
	runRoomPetTokenCommand(t, server, actor, client, command, "0")
	runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", 91), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "0")
	pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	item, _, itemErr := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
	if err != nil || itemErr != nil || pets[0].PetExperience != 20 || item.NumOfItem != 4 {
		t.Fatalf("post-commit retry double consumed: pets=%+v item=%+v err=%v %v", pets, item, err, itemErr)
	}
}

func TestRoomPetFeedTokenForeignAccountCannotReadReceipt(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	token := fmt.Sprintf("%032x", 95)
	runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(token, actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "0")
	profile := game.DefaultPlayerProfile()
	const foreignUIN = uint32(1000099)
	if err := server.playerStore.Save(t.Context(), foreignUIN, profile); err != nil {
		t.Fatal(err)
	}
	connection, foreignClient := net.Pipe()
	t.Cleanup(func() { connection.Close(); foreignClient.Close() })
	foreign := &connectionSession{UIN: foreignUIN, Profile: profile, connection: connection}
	foreign.liveUIN.Store(foreignUIN)
	marker := runRoomPetTokenCommand(t, server, foreign, foreignClient, "/qqt room-pet-sync status "+token, "unknown")
	if want := fmt.Sprintf("QQT_ROOM_PET|2|%d|0|%s|0|0|0|unknown", foreignUIN, token); marker != want {
		t.Fatalf("foreign account learned original operation: %q", marker)
	}
}

func TestRoomPetFeedTokenExhaustionDoesNotLockSkillOrAdoption(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	for index := 1; index <= 7; index++ {
		state := "0"
		if index == 7 {
			state = "1"
		}
		runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", index), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), state)
	}
	book := roomPetTokenCommand(fmt.Sprintf("%032x", 8), actor.RoomID, game.PetEventLearnSkill, pet.PetID, 27001)
	runRoomPetTokenCommand(t, server, actor, client, book, "0")
	runRoomPetTokenCommand(t, server, actor, client, book, "0")
	adopt := roomPetTokenCommand(fmt.Sprintf("%032x", 9), actor.RoomID, game.PetEventAdopt, 0, 25002)
	runRoomPetTokenCommand(t, server, actor, client, adopt, "0")
	runRoomPetTokenCommand(t, server, actor, client, adopt, "0")
	profile, err := server.playerStore.Load(t.Context(), actor.UIN)
	food, foodOwned := inventoryItemByID(profile.Inventory, 26002)
	bookItem, bookOwned := inventoryItemByID(profile.Inventory, 27001)
	card, cardOwned := inventoryItemByID(profile.Inventory, 25002)
	pets, petErr := server.playerStore.ListPets(t.Context(), actor.UIN)
	if err != nil || petErr != nil || foodOwned && food.NumOfItem != 0 || !bookOwned || bookItem.NumOfItem != 1 || !cardOwned || card.NumOfItem != 1 ||
		len(pets) != 2 || pets[0].PetExperience != 60 || len(pets[0].Skills) != 1 || pets[0].Skills[0] != 51 {
		t.Fatalf("exhaustion/repeated skill/adoption=%+v pets=%+v err=%v %v", profile.Inventory, pets, err, petErr)
	}
}

func TestRoomPetFeedTokenThreeUsesLostCompletionAndNewConnection(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	first := fmt.Sprintf("%032x", 1)
	command := roomPetTokenCommand(first, actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	// Commit through the real feature dispatcher, then discard its completion.
	// The retry must recover the same durable operation, not feed again.
	template := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, actor.RoomID, actor.UIN, nil)
	result, _ := server.handlePlayerFeatureCommand(actor, template, command, true)
	if result.postResponse == nil {
		t.Fatal("missing lost completion fixture")
	}
	runRoomPetTokenCommand(t, server, actor, client, "/qqt room-pet-sync status "+first, "0")
	runRoomPetTokenCommand(t, server, actor, client, command, "0")
	for index := 2; index <= 3; index++ {
		runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", index), actor.RoomID, game.PetEventFeed, pet.PetID, 26002), "0")
	}
	pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	item, found, itemErr := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
	if err != nil || itemErr != nil || !found || item.NumOfItem != 3 || pets[0].PetExperience != 30 {
		t.Fatalf("three uses/retry=%+v item=%+v err=%v %v", pets, item, err, itemErr)
	}
	// A new primary socket in the lobby can reconcile an old room token.
	connection, replacementClient := net.Pipe()
	t.Cleanup(func() { connection.Close(); replacementClient.Close() })
	replacement := &connectionSession{UIN: actor.UIN, Profile: actor.Profile, connection: connection}
	replacement.liveUIN.Store(actor.UIN)
	runRoomPetTokenCommand(t, server, replacement, replacementClient, "/qqt room-pet-sync status "+first, "0")
	if item, _, _ := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002); item.NumOfItem != 3 {
		t.Fatal("reconnection status fed again")
	}
}

func TestRoomPetFeedTokenRefusalRecoveryUnknownCancelAndCrossPet(t *testing.T) {
	server, actor, client, pet := roomPetFeedCommandFixture(t)
	token := fmt.Sprintf("%032x", 10)
	runRoomPetTokenCommand(t, server, actor, client, "/qqt room-pet-sync status "+token, "unknown")
	command := roomPetTokenCommand(token, actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	cancel := strings.Replace(command, "room-pet-sync use ", "room-pet-sync cancel ", 1)
	runRoomPetTokenCommand(t, server, actor, client, cancel, "1")
	runRoomPetTokenCommand(t, server, actor, client, command, "1")
	// A cached game number alone is reconciled as stale in a preparing room.
	// Enter a real World match so refusal exercises the production authority.
	room, err := server.sessionRoom(actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range room.Snapshot().Members {
		member.TeamID = 1
		if member.PlayerID <= 2 {
			member.TeamID = 2
		}
		if _, err = room.UpdateMember(member); err != nil {
			t.Fatal(err)
		}
		if member.PlayerID != actor.Profile.PlayerID {
			if _, err = room.SetReady(member.PlayerID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = server.worldState().StartMatchWithID(actor.UIN, 123); err != nil {
		t.Fatal(err)
	}
	actor.CurrentGameID = 123
	blocked := roomPetTokenCommand(fmt.Sprintf("%032x", 11), actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	runRoomPetTokenCommand(t, server, actor, client, blocked, "1")
	if _, err = server.worldState().BeginSettlement(actor.UIN, 123); err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().FinishSettlement(actor.UIN, 123); err != nil {
		t.Fatal(err)
	}
	actor.CurrentGameID = 0
	runRoomPetTokenCommand(t, server, actor, client, blocked, "1")
	valid := roomPetTokenCommand(fmt.Sprintf("%032x", 12), actor.RoomID, game.PetEventFeed, pet.PetID, 26002)
	runRoomPetTokenCommand(t, server, actor, client, valid, "0")
	otherPet, err := server.playerStore.GrantPet(t.Context(), actor.UIN, 25003, "other")
	if err != nil {
		t.Fatal(err)
	}
	conflict := roomPetTokenCommand(fmt.Sprintf("%032x", 12), actor.RoomID, game.PetEventFeed, otherPet.PetID, 26002)
	runRoomPetTokenCommand(t, server, actor, client, conflict, "1")
	pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
	item, _, itemErr := server.playerStore.InventoryItem(t.Context(), actor.UIN, 26002)
	if err != nil || itemErr != nil || pets[0].PetExperience != 10 || pets[1].PetExperience != 0 || item.NumOfItem != 5 {
		t.Fatalf("cancel/refused/conflicting operation consumed=%+v %+v %v %v", pets, item, err, itemErr)
	}
}

func TestRoomPetFeedTokenRetainsNativeContextAndCanonicalPolicy(t *testing.T) {
	for _, name := range []string{"ready", "auxiliary", "future_room", "unowned_pet", "wrong_kind", "absent_food", "other_account_status"} {
		t.Run(name, func(t *testing.T) {
			server, actor, client, pet := roomPetFeedCommandFixture(t)
			room, petID, itemID := actor.RoomID, pet.PetID, uint16(26002)
			switch name {
			case "ready":
				// The fixture actor starts as room owner. An owner cannot be
				// Ready (including a delayed auto-Ready after transfer); test the
				// unchanged pet refusal using an actually ready ordinary peer.
				before := server.roomSignupSnapshot(actor.RoomID)
				if _, err := server.worldState().TransferNextRoomOwner(actor.UIN, before.Signup.Instance, before.Revision); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().SetReady(actor.UIN, true); err != nil {
					t.Fatal(err)
				}
			case "auxiliary":
				actor.auxiliary = true
			case "future_room":
				room++
			case "unowned_pet":
				petID += 1000
			case "wrong_kind":
				itemID = 27001
			case "absent_food":
				if err := server.playerStore.SetInventoryItem(t.Context(), actor.UIN, game.NewPermanentItemInfo(26002, 0)); err != nil {
					t.Fatal(err)
				}
			case "other_account_status":
				runRoomPetTokenCommand(t, server, actor, client, "/qqt room-pet-sync status "+fmt.Sprintf("%032x", 999), "unknown")
				return
			}
			runRoomPetTokenCommand(t, server, actor, client, roomPetTokenCommand(fmt.Sprintf("%032x", 1), room, game.PetEventFeed, petID, itemID), "1")
			pets, err := server.playerStore.ListPets(t.Context(), actor.UIN)
			if err != nil || pets[0].PetExperience != 0 {
				t.Fatalf("refused context fed pet=%+v %v", pets, err)
			}
		})
	}
}
