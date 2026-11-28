package probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestWelcomeNoticeFollowsLobbyResponseAndOnlyTargetsClaimant(t *testing.T) {
	const claimantUIN uint32 = 1_000_001
	const peerUIN uint32 = 1_000_002
	const campaign = "opening-popup-test"
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), claimantUIN, profile); err != nil {
		t.Fatal(err)
	}
	peerProfile := profile
	peerProfile.PlayerID = 2
	if err := store.Save(t.Context(), peerUIN, peerProfile); err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimWelcomeGift(t.Context(), claimantUIN,
		persistence.WelcomeGiftCampaign{ID: campaign, PetTypeID: 25029, PetName: "神龙",
			PurpleDiamondDuration: 30 * 24 * time.Hour}, time.Now())
	if err != nil || !claim.Claimed {
		t.Fatalf("claim = %+v, %v", claim, err)
	}

	listPayload := make([]byte, 12)
	binary.BigEndian.PutUint32(listPayload[:4], claimantUIN)
	binary.BigEndian.PutUint16(listPayload[10:12], 30)
	listPacket := testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 3, 0xffff, 1, claimantUIN, listPayload)
	peerPacket := testLocalRoutedPacket(t, game.PlayerListCommand, 3, 0xffff, 1, peerUIN)
	claimantServer, claimantClient := net.Pipe()
	peerServer, peerClient := net.Pipe()
	defer claimantServer.Close()
	defer claimantClient.Close()
	defer peerServer.Close()
	defer peerClient.Close()
	claimant := newChatSession(claimantUIN, 1, 1, 0, claimantServer, listPacket)
	peer := newChatSession(peerUIN, 2, 1, 0, peerServer, peerPacket)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{claimantServer: claimant, peerServer: peer})
	server.playerStore = store
	server.config.WelcomeGift = WelcomeGiftConfig{Enabled: true, CampaignID: campaign,
		PetTypeID: 25029, PetName: "神龙", PurpleDiamondDays: 30}
	server.logWriter = io.Discard

	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTPlayerList: true}}, claimant, "claimant", listPacket)
	if !result.handled || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("lobby result = handled:%t response:%d post:%t", result.handled, len(result.response), result.postResponse != nil)
	}
	_ = claimantClient.SetReadDeadline(time.Now().Add(time.Second))
	_ = peerClient.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	claimantRead, peerRead := readChatPacket(claimantClient), readChatPacket(peerClient)
	result.postResponse()
	got := <-claimantRead
	if got.err != nil {
		t.Fatal(got.err)
	}
	inspection, err := game.InspectLocalPacket(got.packet)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != game.AcrossSectionChatNotifyCommand || inspection.EnvelopeUIN != claimantUIN {
		t.Fatalf("notification command = 0x%04X, recipient = %d", inspection.Command, inspection.EnvelopeUIN)
	}
	payload := inspection.Payload
	if len(payload) < 6 || binary.BigEndian.Uint32(payload[:4]) != 0 {
		t.Fatalf("notification source UIN is not reserved zero: %x", payload)
	}
	contentLength := int(binary.BigEndian.Uint16(payload[4:6]))
	if len(payload) != 6+contentLength+game.ChatNicknameSlotSize {
		t.Fatalf("notification payload length = %d, content length = %d", len(payload), contentLength)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(payload[6 : 6+contentLength])
	if err != nil {
		t.Fatal(err)
	}
	content := string(decoded)
	parts := strings.SplitN(content, "|", 3)
	if len(parts) != 3 || parts[0] != strings.TrimSuffix(welcomeNoticePrefix, "|") || len(parts[1]) != 32 ||
		!strings.Contains(parts[2], "新人礼包已发放") || !strings.Contains(parts[2], "神龙") ||
		strings.Contains(parts[2], "10000") {
		t.Fatalf("notification content = %q", content)
	}
	if received := <-peerRead; received.err == nil {
		t.Fatalf("peer received private welcome notice: %x", received.packet)
	} else if networkErr, ok := received.err.(net.Error); !ok || !networkErr.Timeout() {
		t.Fatalf("peer read error = %v, want timeout", received.err)
	}
	if server.acknowledgeWelcomeNotice(peerUIN, parts[1]) {
		t.Fatal("another account acknowledged claimant's nonce")
	}
	ackCommand := "/qqt welcome-ack " + parts[1]
	ackPayload := make([]byte, game.SectionChatHeaderSize+len(ackCommand))
	binary.BigEndian.PutUint32(ackPayload[:4], claimantUIN)
	binary.BigEndian.PutUint16(ackPayload[14:16], uint16(len(ackCommand)))
	copy(ackPayload[16:], ackCommand)
	ackPacket := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, claimantUIN, ackPayload)
	ack, recognized := server.handlePlayerFeatureCommand(claimant, ackPacket, ackCommand, false)
	if !recognized || !ack.handled || len(ack.response) == 0 || ack.postResponse != nil || ack.result != "qqt_welcome_notice_ack_true" {
		t.Fatalf("confirmation command = recognized:%t handled:%t response:%d post:%t result:%q",
			recognized, ack.handled, len(ack.response), ack.postResponse != nil, ack.result)
	}
	if _, ready, err := store.ReserveWelcomeNotice(context.Background(), claimantUIN, campaign, time.Now().Add(time.Minute)); err != nil || ready {
		t.Fatalf("notification after acknowledgement: ready=%t, err=%v", ready, err)
	}
}
