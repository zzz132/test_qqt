package probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestMarriageAgeUsesElapsedRealDays(t *testing.T) {
	const day = uint32(24 * 60 * 60)
	if got := marriageAgeDays(1_000, 1_000+day-1); got != 0 {
		t.Fatalf("marriage age before first day = %d, want 0", got)
	}
	if got := marriageAgeDays(1_000, 1_000+7*day); got != 7 {
		t.Fatalf("marriage age after seven days = %d, want 7", got)
	}
	if got := marriageAgeDays(2_000, 1_000); got != 0 {
		t.Fatalf("future marriage timestamp age = %d, want 0", got)
	}
}

func TestMarriageProposalAndAnswerUseNativeResponderOrder(t *testing.T) {
	const proposerUIN uint32 = 1_000_001
	const responderUIN uint32 = 1_000_002
	proposalPayload := binary.BigEndian.AppendUint32(nil, proposerUIN)
	proposalPayload = binary.BigEndian.AppendUint32(proposalPayload, responderUIN)
	proposalPayload = append(proposalPayload, 0)
	proposalPacket := testLocalRoutedPacketWithPayload(t, game.RequestSparkCommand, 2, 0xffff, 1, proposerUIN, proposalPayload)
	answerPayload := binary.BigEndian.AppendUint32(nil, responderUIN)
	answerPayload = binary.BigEndian.AppendUint32(answerPayload, proposerUIN)
	answerPayload = binary.BigEndian.AppendUint16(answerPayload, game.MarriageResultSuccess)
	answerPacket := testLocalRoutedPacketWithPayload(t, game.AnswerSparkCommand, 2, 0xffff, 1, responderUIN, answerPayload)

	proposerServer, proposerClient := net.Pipe()
	responderServer, responderClient := net.Pipe()
	defer proposerServer.Close()
	defer proposerClient.Close()
	defer responderServer.Close()
	defer responderClient.Close()
	proposer := newChatSession(proposerUIN, 1, 1, 0, proposerServer, proposalPacket)
	responder := newChatSession(responderUIN, 2, 1, 0, responderServer, answerPacket)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{proposerServer: proposer, responderServer: responder})
	server.logWriter = io.Discard
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	proposer.Profile.Nickname = "糖一"
	// The official rules require two players of different gender.
	proposer.Profile.Gender = 1
	proposer.Profile.Inventory = append(proposer.Profile.Inventory, game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1))
	responder.Profile.Nickname = "糖二"
	if err := store.Save(context.Background(), proposerUIN, proposer.Profile); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(context.Background(), responderUIN, responder.Profile); err != nil {
		t.Fatal(err)
	}

	proposalResult := server.handleMarriageMessage(proposer, "marriage-proposal", proposalPacket)
	if !proposalResult.handled || len(proposalResult.response) == 0 || proposalResult.postResponse == nil {
		t.Fatalf("proposal result = handled:%t response:%d post:%t", proposalResult.handled, len(proposalResult.response), proposalResult.postResponse != nil)
	}
	proposalInspection, err := game.InspectLocalPacket(proposalResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if proposalInspection.Command != game.RequestSparkCommand || len(proposalInspection.Payload) < 11 || proposalInspection.Payload[10] == 0 {
		t.Fatalf("proposal success word is empty: command=%04X payload=%x", proposalInspection.Command, proposalInspection.Payload)
	}

	answerResult := server.handleMarriageMessage(responder, "marriage-answer", answerPacket)
	if !answerResult.handled || len(answerResult.response) == 0 || answerResult.postResponse == nil {
		t.Fatalf("answer result = handled:%t response:%d post:%t", answerResult.handled, len(answerResult.response), answerResult.postResponse != nil)
	}
	answerInspection, err := game.InspectLocalPacket(answerResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if answerInspection.Command != game.AnswerSparkCommand ||
		binary.BigEndian.Uint32(answerInspection.Payload[2:6]) != proposerUIN ||
		binary.BigEndian.Uint32(answerInspection.Payload[6:10]) != responderUIN {
		t.Fatalf("answer response = command:%04X payload=%x", answerInspection.Command, answerInspection.Payload)
	}
	marriage, err := store.LoadMarriage(context.Background(), responderUIN)
	if err != nil || marriage.SpouseUIN != proposerUIN {
		t.Fatalf("accepted marriage = %+v, err=%v", marriage, err)
	}
	if item, found, itemErr := store.InventoryItem(context.Background(), proposerUIN, persistence.MarriageProposalItemID); itemErr != nil || found {
		t.Fatalf("accepted proposal item = %+v, found=%t, err=%v", item, found, itemErr)
	}
	pending := proposer.pendingProfile.Load()
	if pending == nil || currentQuantityOrZero(pending.Inventory, persistence.MarriageProposalItemID) != 0 {
		t.Fatalf("live proposer pending profile did not remove consumed proposal item: %+v", pending)
	}
	// Native room UI sends target=0 when its proposal dialog variable is unset.
	// Resolve the stored spouse, but still reject a wedding outside a room.
	weddingPayload := binary.BigEndian.AppendUint32(nil, proposerUIN)
	weddingPayload = binary.BigEndian.AppendUint32(weddingPayload, 0)
	weddingPayload = binary.BigEndian.AppendUint16(weddingPayload, 0)
	weddingPacket := testLocalRoutedPacketWithPayload(t, game.StartWeddingCommand, 4, 0xffff, 1, proposerUIN, weddingPayload)
	weddingResult := server.handleMarriageMessage(proposer, "wedding-zero-target", weddingPacket)
	if !weddingResult.handled || len(weddingResult.response) == 0 {
		t.Fatal("zero-target wedding was silently discarded")
	}
	weddingReply, err := game.InspectLocalPacket(weddingResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(weddingReply.Payload[4:8]) != responderUIN {
		t.Fatalf("resolved spouse = %x", weddingReply.Payload)
	}
	if binary.BigEndian.Uint16(weddingReply.Payload[48:50]) != game.MarriageResultFailed {
		t.Fatal("zero-target fallback bypassed same-room validation")
	}
	const roomID uint16 = 12
	_, err = server.worldState().CreateRoomWithID(proposerUIN, proposer.Profile, roomID, roomstate.MatchSettings{
		Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeChat,
	}, roomstate.Properties{})
	if err != nil {
		t.Fatal(err)
	}
	proposer.setRoomID(roomID)
	if _, err = server.worldState().JoinRoom(responderUIN, responder.Profile, roomID, responder.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	responder.setRoomID(roomID)
	weddingPacket = testLocalRoutedPacketWithPayload(t, game.StartWeddingCommand, 4, 0xffff, roomID, proposerUIN, weddingPayload)
	weddingResult = server.handleMarriageMessage(proposer, "wedding-start", weddingPacket)
	if weddingResult.result != "qqt_marriage_wedding_started" {
		t.Fatalf("start: %s", weddingResult.result)
	}
	confirmPayload := binary.BigEndian.AppendUint32(nil, responderUIN)
	confirmPayload = binary.BigEndian.AppendUint32(confirmPayload, 0)
	confirmPayload = binary.BigEndian.AppendUint16(confirmPayload, 0)
	confirmPacket := testLocalRoutedPacketWithPayload(t, game.AnswerWeddingCommand, 4, 0xffff, roomID, responderUIN, confirmPayload)
	confirmed := server.handleMarriageMessage(responder, "wedding-confirm-zero", confirmPacket)
	if confirmed.result != "qqt_marriage_wedding_answered" || confirmed.postResponse == nil {
		t.Fatalf("confirm: %s", confirmed.result)
	}
	reply, err := game.InspectLocalPacket(confirmed.response)
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint32(reply.Payload[4:8]) != proposerUIN || binary.BigEndian.Uint16(reply.Payload[48:50]) != game.MarriageResultSuccess {
		t.Fatalf("confirm reply: %x", reply.Payload)
	}
	repeated := server.handleMarriageMessage(responder, "wedding-confirm-repeated", confirmPacket)
	if repeated.result != "qqt_marriage_answer_wedding_rejected" {
		t.Fatalf("repeated confirm: %s", repeated.result)
	}
}

// A bought ring is a paid decoration: the native marriage panel has to draw it
// without asking the player for a separate equip action, and it must never
// leak from one spouse's backpack to the other spouse's panel.
func TestMarriageInfoProjectsOwnedRingWithoutExplicitEquip(t *testing.T) {
	const proposerUIN uint32 = 1_000_001
	const responderUIN uint32 = 1_000_002
	const ringID = uint16(persistence.MarriageRingItemFirst + 3) // 9024
	ctx := context.Background()
	server := &Server{logWriter: io.Discard}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store

	proposer := game.DefaultPlayerProfile()
	proposer.Nickname = "糖一"
	// The official rules require two players of different gender.
	proposer.Gender = 1
	proposer.Inventory = append(proposer.Inventory, game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1))
	responder := game.DefaultPlayerProfile()
	responder.Nickname = "糖二"
	if err := store.Save(ctx, proposerUIN, proposer); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, responderUIN, responder); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateMarriageProposal(ctx, proposerUIN, responderUIN, "我爱你"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(ctx, responderUIN, proposerUIN, true); err != nil {
		t.Fatal(err)
	}
	// The ring is bought and simply sits in the backpack; no equip handler ran.
	proposer.Inventory = append(proposer.Inventory, game.NewPermanentItemInfo(ringID, 1))
	if err := store.Save(ctx, proposerUIN, proposer); err != nil {
		t.Fatal(err)
	}

	session := &connectionSession{UIN: proposerUIN, Profile: proposer}
	ownPacket := testLocalRoutedPacketWithPayload(t, game.MarriageInfoCommand, 2, 0xffff, 1, proposerUIN,
		func() []byte {
			payload := binary.BigEndian.AppendUint32(nil, proposerUIN)
			return binary.BigEndian.AppendUint32(payload, proposerUIN)
		}())
	ownResult := server.handleMarriageMessage(session, "marriage-info-own", ownPacket)
	if !ownResult.handled || len(ownResult.response) == 0 {
		t.Fatalf("own marriage info = handled:%t response:%d", ownResult.handled, len(ownResult.response))
	}
	ownInspection, err := game.InspectLocalPacket(ownResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if len(ownInspection.Payload) < 4 {
		t.Fatalf("marriage info payload = %x", ownInspection.Payload)
	}
	gotRing := binary.BigEndian.Uint32(ownInspection.Payload[len(ownInspection.Payload)-4:])
	if gotRing != uint32(ringID) {
		t.Fatalf("marriage info ring = %d, want %d", gotRing, ringID)
	}

	spousePacket := testLocalRoutedPacketWithPayload(t, game.MarriageInfoCommand, 2, 0xffff, 1, proposerUIN,
		func() []byte {
			payload := binary.BigEndian.AppendUint32(nil, proposerUIN)
			return binary.BigEndian.AppendUint32(payload, responderUIN)
		}())
	spouseResult := server.handleMarriageMessage(session, "marriage-info-spouse", spousePacket)
	if !spouseResult.handled || len(spouseResult.response) == 0 {
		t.Fatalf("spouse marriage info = handled:%t response:%d", spouseResult.handled, len(spouseResult.response))
	}
	spouseInspection, err := game.InspectLocalPacket(spouseResult.response)
	if err != nil {
		t.Fatal(err)
	}
	// The ring is bought for the couple, so the spouse's panel draws the same
	// one even though the spouse owns no ring at all.
	spouseRing := binary.BigEndian.Uint32(spouseInspection.Payload[len(spouseInspection.Payload)-4:])
	if spouseRing != uint32(ringID) {
		t.Fatalf("spouse marriage info ring = %d, want %d", spouseRing, ringID)
	}
	if bonusRing, err := store.SharedMarriageRing(ctx, responderUIN, proposerUIN); err != nil || bonusRing != ringID {
		t.Fatalf("shared intimacy ring = %d err=%v, want %d", bonusRing, err, ringID)
	}
}

func TestMarriageDispatchRejectsEnvelopeFromAnotherAuthenticatedSession(t *testing.T) {
	const sessionUIN uint32 = 1_000_001
	const forgedUIN uint32 = 1_000_002
	payload := binary.BigEndian.AppendUint32(nil, forgedUIN)
	payload = binary.BigEndian.AppendUint32(payload, forgedUIN)
	packet := testLocalRoutedPacketWithPayload(t, game.MarriageInfoCommand, 2, 0xffff, 1, forgedUIN, payload)
	server := &Server{logWriter: io.Discard}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	session := &connectionSession{UIN: sessionUIN, Profile: game.DefaultPlayerProfile()}
	result := server.handleMarriageMessage(session, "forged-marriage", packet)
	if !result.handled || len(result.response) != 0 {
		t.Fatalf("forged marriage result = handled:%t response:%d", result.handled, len(result.response))
	}
}
