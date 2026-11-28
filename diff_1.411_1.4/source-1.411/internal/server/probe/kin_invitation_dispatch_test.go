package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestKinInvitationLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ownerInvites  bool
		echoInviter   bool
		demoteInviter bool
	}{
		{name: "owner_legacy_reply", ownerInvites: true},
		{name: "elder_legacy_reply"},
		{name: "elder_explicit_inviter", echoInviter: true},
		{name: "elder_demoted_before_answer", demoteInviter: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testKinInvitationLifecycle(t, tc.ownerInvites, tc.echoInviter, tc.demoteInviter)
		})
	}
}

func testKinInvitationLifecycle(t *testing.T, ownerInvites, echoInviter, demoteInviter bool) {
	t.Helper()
	const inviterUIN uint32 = 1_000_001
	const responderUIN uint32 = 1_000_002
	const ownerUIN uint32 = 1_000_003
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	inviterProfile := game.DefaultPlayerProfile()
	inviterProfile.Nickname = "糖一"
	responderProfile := game.DefaultPlayerProfile()
	responderProfile.Nickname = "糖二"
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.Nickname = "糖三"
	ownerProfile.Inventory = append(ownerProfile.Inventory, game.NewPermanentItemInfo(persistence.KinSuperAllianceBookItemID, 1))
	if err := store.Save(ctx, inviterUIN, inviterProfile); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, responderUIN, responderProfile); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, ownerUIN, ownerProfile); err != nil {
		t.Fatal(err)
	}
	kin, err := store.CreateKin(ctx, ownerUIN, "糖家族", "欢迎", 0x10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyToKin(ctx, inviterUIN, kin.Index); err != nil {
		t.Fatal(err)
	}
	if err := store.AcceptKinApplication(ctx, ownerUIN, inviterUIN, kin.Index); err != nil {
		t.Fatal(err)
	}
	for _, grade := range []uint32{persistence.KinAuthorityGuardian, persistence.KinAuthorityHallMaster} {
		if err := store.SetKinMemberAuthority(ctx, ownerUIN, inviterUIN, kin.Index, grade); err != nil {
			t.Fatal(err)
		}
	}

	promotionPayload := binary.BigEndian.AppendUint32(nil, kin.Index)
	promotionPayload = binary.BigEndian.AppendUint32(promotionPayload, ownerUIN)
	promotionPayload = binary.BigEndian.AppendUint32(promotionPayload, 122)
	promotionPayload = binary.BigEndian.AppendUint32(promotionPayload, inviterUIN)
	promotionPayload = binary.BigEndian.AppendUint32(promotionPayload, persistence.KinAuthorityElder)
	promotionPacket := testLocalRoutedPacketWithPayload(t, game.AssignKinAuthorityCommand, 4, 0xffff, 1, ownerUIN, promotionPayload)

	senderUIN := inviterUIN
	if ownerInvites {
		senderUIN = ownerUIN
	}
	invitePayload := binary.BigEndian.AppendUint32(nil, senderUIN)
	invitePayload = binary.BigEndian.AppendUint32(invitePayload, 123)
	invitePayload = binary.BigEndian.AppendUint32(invitePayload, kin.Index)
	invitePayload = binary.BigEndian.AppendUint32(invitePayload, responderUIN)
	invitePayload = binary.BigEndian.AppendUint32(invitePayload, game.KinOperationAccepted)
	invitePayload = binary.BigEndian.AppendUint32(invitePayload, 0)
	invitePacket := testLocalRoutedPacketWithPayload(t, game.OperateKinCommand, 4, 0xffff, 1, senderUIN, invitePayload)
	loginPacket := welcomeLoginRequestPacket(t, responderUIN)

	inviterServer, inviterClient := net.Pipe()
	responderServer, responderClient := net.Pipe()
	ownerServer, ownerClient := net.Pipe()
	defer inviterServer.Close()
	defer inviterClient.Close()
	defer responderServer.Close()
	defer responderClient.Close()
	defer ownerServer.Close()
	defer ownerClient.Close()
	roomTemplate := testLocalRoutedPacket(t, game.ChangeTeamCommand, 3, 0xffff, 7, inviterUIN)
	inviter := newChatSession(inviterUIN, 1, 1, 7, inviterServer, roomTemplate)
	responder := newChatSession(responderUIN, 2, 1, 0, responderServer, loginPacket)
	responder.remoteAddress = "127.0.0.1:31001"
	owner := newChatSession(ownerUIN, 3, 1, 0, ownerServer, promotionPacket)
	inviter.Profile = inviterProfile
	inviter.Profile.KinIndex = kin.Index
	inviter.liveKinIndex.Store(kin.Index)
	owner.Profile.KinIndex = kin.Index
	owner.liveKinIndex.Store(kin.Index)
	responder.Profile = responderProfile
	server := newChatTestServer(t, map[net.Conn]*connectionSession{
		inviterServer: inviter, responderServer: responder, ownerServer: owner,
	})
	server.playerStore = store
	server.navigationAuth = make(map[accountAuthGrant]time.Time)

	promotion := server.handleKinMessage(owner, "kin-promote", promotionPacket)
	if !promotion.handled || promotion.postResponse == nil {
		t.Fatalf("promotion result = %q, missing the online member update", promotion.result)
	}
	actorReply, err := game.InspectLocalPacket(promotion.response)
	if err != nil {
		t.Fatal(err)
	}
	if len(actorReply.Payload) != 20 || binary.BigEndian.Uint16(actorReply.Payload) != 0 {
		t.Fatalf("owner did not receive a successful promotion: %x", actorReply.Payload)
	}
	inviterClient.SetReadDeadline(time.Now().Add(2 * time.Second))
	promotionRead := readChatPacket(inviterClient)
	promotion.postResponse()
	pushed := <-promotionRead
	if pushed.err != nil {
		t.Fatal(pushed.err)
	}
	update, err := game.InspectLocalPacket(pushed.packet)
	if err != nil {
		t.Fatal(err)
	}
	if update.Command != game.AssignKinAuthorityCommand || update.EnvelopeUIN != inviterUIN ||
		update.Route != 2 || update.SectionID != 1 || update.RouteSequence != 0 || update.InnerSequence != 0 ||
		!bytes.Equal(update.Payload, actorReply.Payload) ||
		binary.BigEndian.Uint32(update.Payload[10:14]) != inviterUIN ||
		binary.BigEndian.Uint32(update.Payload[14:18]) != persistence.KinAuthorityElder {
		t.Fatalf("unexpected online authority update: %+v", update)
	}
	t.Logf("online authority update payload %x", update.Payload)

	sender := inviter
	if ownerInvites {
		sender = owner
	}
	inviteResult := server.handleKinMessage(sender, "kin-invite", invitePacket)
	if !inviteResult.handled || len(inviteResult.response) == 0 || inviteResult.postResponse == nil {
		t.Fatalf("invite result = handled:%t response:%d post:%t", inviteResult.handled, len(inviteResult.response), inviteResult.postResponse != nil)
	}
	responseInspection, err := game.InspectLocalPacket(inviteResult.response)
	if err != nil {
		t.Fatal(err)
	}
	if responseInspection.Command != game.OperateKinCommand || binary.BigEndian.Uint32(responseInspection.Payload[16:20]) != game.KinOperationAccepted {
		t.Fatalf("invite response = command:%04x payload:%x", responseInspection.Command, responseInspection.Payload)
	}
	if len(responseInspection.Payload) != 26 || binary.BigEndian.Uint16(responseInspection.Payload[24:26]) != 0 {
		t.Fatalf("successful invite response must keep ReasonDesStr empty: %x", responseInspection.Payload)
	}
	if err := responderClient.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	targetRead := readChatPacket(responderClient)
	inviteResult.postResponse()
	targetPacket := <-targetRead
	if targetPacket.err != nil {
		t.Fatal(targetPacket.err)
	}
	targetInspection, err := game.InspectLocalPacket(targetPacket.packet)
	if err != nil {
		t.Fatal(err)
	}
	if targetInspection.Command != game.ServerOperateKinCommand || len(targetInspection.Payload) < 32 ||
		binary.BigEndian.Uint32(targetInspection.Payload[0:4]) != senderUIN ||
		binary.BigEndian.Uint32(targetInspection.Payload[8:12]) != kin.Index ||
		binary.BigEndian.Uint32(targetInspection.Payload[12:16]) != responderUIN ||
		binary.BigEndian.Uint32(targetInspection.Payload[28:32]) != ownerUIN {
		t.Fatalf("target invitation = command:%04x payload:%x", targetInspection.Command, targetInspection.Payload)
	}

	sendAnswer := func(reportedUIN uint32) protocolMessageResult {
		// The original QQTSection handler copies the owner from KinBase into
		// the first reply field. DstUIN still identifies the authenticated invitee.
		payload := binary.BigEndian.AppendUint32(nil, reportedUIN)
		payload = binary.BigEndian.AppendUint32(payload, 124)
		payload = append(payload, targetInspection.Payload[8:24]...)
		packet := testLocalRoutedPacketWithPayload(t, game.ServerOperateKinCommand, 4, 0xffff, 1, responderUIN, payload)
		return server.handleKinMessage(responder, "kin-answer", packet)
	}
	if bogus := sendAnswer(1_000_099); bogus.result != "qqt_kin_invitation_answer_rejected" || bogus.postResponse != nil {
		t.Fatalf("unrelated reply account was accepted: %q", bogus.result)
	}
	reportedUIN := binary.BigEndian.Uint32(targetInspection.Payload[28:32])
	if echoInviter {
		reportedUIN = senderUIN
	}
	if demoteInviter {
		if err := store.SetKinMemberAuthority(ctx, ownerUIN, inviterUIN, kin.Index, persistence.KinAuthorityHallMaster); err != nil {
			t.Fatal(err)
		}
		if revoked := sendAnswer(reportedUIN); revoked.result != "qqt_kin_invitation_answer_rejected" || revoked.postResponse != nil {
			t.Fatalf("demoted elder's invitation was accepted: %q", revoked.result)
		}
		profile, err := store.Load(ctx, responderUIN)
		if err != nil || profile.KinIndex != 0 {
			t.Fatalf("demoted elder's invitee has kin %d, err=%v", profile.KinIndex, err)
		}
		return
	}
	answerResult := sendAnswer(reportedUIN)
	if !answerResult.handled || len(answerResult.response) != 0 || len(answerResult.followUp) == 0 || answerResult.postResponse == nil {
		t.Fatalf("answer result = handled:%t response:%d follow:%d", answerResult.handled, len(answerResult.response), len(answerResult.followUp))
	}
	answerInspection, err := game.InspectLocalPacket(answerResult.followUp)
	if err != nil {
		t.Fatal(err)
	}
	if answerInspection.Command != game.ServerOperateKinNotifyCommand || len(answerInspection.Payload) < 32 ||
		binary.BigEndian.Uint32(answerInspection.Payload[0:4]) != reportedUIN ||
		binary.BigEndian.Uint32(answerInspection.Payload[24:28]) != kin.Index ||
		binary.BigEndian.Uint32(answerInspection.Payload[16:20]) != game.KinOperationAccepted {
		t.Fatalf("answer notification = command:%04x payload:%x", answerInspection.Command, answerInspection.Payload)
	}
	profile, err := store.Load(ctx, responderUIN)
	if err != nil || profile.KinIndex != kin.Index {
		t.Fatalf("accepted responder profile = %+v, err=%v", profile, err)
	}
	if responder.liveKinIndex.Load() != kin.Index {
		t.Fatal("new membership did not update the online session")
	}
	if replay := sendAnswer(reportedUIN); replay.result != "qqt_kin_invitation_answer_rejected" || replay.postResponse != nil {
		t.Fatalf("consumed invitation could be replayed: %q", replay.result)
	}
	for _, conn := range []net.Conn{ownerClient, inviterClient} {
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	ownerEvent, elderEvent := readChatPacket(ownerClient), readChatPacket(inviterClient)
	answerResult.postResponse()
	for _, event := range []<-chan chatPacketRead{ownerEvent, elderEvent} {
		packet := <-event
		if packet.err != nil {
			t.Fatal(packet.err)
		}
		if decoded, err := game.InspectLocalPacket(packet.packet); err != nil || decoded.Command != game.KinEventNotifyCommand {
			t.Fatalf("existing member missed the join event: command=%04x, err=%v", decoded.Command, err)
		}
	}
	assertKinInvitationChat(t, server, responder, "just joined", responderClient, ownerClient, inviterClient)

	if err := server.logoutSession(responder, "kin-leave-district"); err != nil {
		t.Fatal(err)
	}
	server.unregisterLiveSession(responderServer)
	newServer, newClient := net.Pipe()
	defer newServer.Close()
	defer newClient.Close()
	rejoined := &connectionSession{Profile: game.DefaultPlayerProfile()}
	if !server.registerLiveSession(rejoined, newServer, "kin-reenter", "local", "127.0.0.1:31002") {
		t.Fatal("could not register the fresh hall connection")
	}
	rejoined.notePacket(loginPacket)
	login := server.handleLoginRequest(rejoined, "kin-reenter", rejoined.remoteAddress, loginPacket)
	if !login.keepConnection || login.result != "qqt_login_success" || rejoined.Profile.KinIndex != kin.Index || rejoined.liveKinIndex.Load() != kin.Index {
		t.Fatalf("reentry did not restore family: login=%q, profile kin=%d, live kin=%d", login.result, rejoined.Profile.KinIndex, rejoined.liveKinIndex.Load())
	}
	var restored bool
	for _, followUp := range login.followUps {
		packet, err := game.InspectLocalPacket(followUp.data)
		if err == nil && packet.Command == game.CreateKinCommand && len(packet.Payload) == 14 &&
			binary.BigEndian.Uint32(packet.Payload[0:4]) == responderUIN && binary.BigEndian.Uint32(packet.Payload[4:8]) == kin.Index &&
			binary.BigEndian.Uint32(packet.Payload[8:12]) == 0 {
			restored = true
		}
	}
	if !restored {
		t.Fatal("reentry omitted the legacy family cache restore packet")
	}
	assertKinInvitationChat(t, server, rejoined, "new member", newClient, ownerClient, inviterClient)
	assertKinInvitationChat(t, server, owner, "family welcome", ownerClient, newClient, inviterClient)
}

func assertKinInvitationChat(t *testing.T, server *Server, actor *connectionSession, message string, recipients ...net.Conn) {
	t.Helper()
	kinIndex := actor.Profile.KinIndex
	payload := binary.BigEndian.AppendUint32(nil, actor.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 125)
	payload = binary.BigEndian.AppendUint32(payload, kinIndex)
	payload = binary.BigEndian.AppendUint32(payload, uint32(len(message)))
	payload = append(payload, message...)
	request := testLocalRoutedPacketWithPayload(t, game.KinChatCommand, 4, 0xffff, 1, actor.UIN, payload)
	result := server.handleKinMessage(actor, "kin-chat", request)
	if result.result != "qqt_kin_chat" || result.postResponse == nil {
		t.Fatalf("family chat failed: %q", result.result)
	}
	reads := make([]<-chan chatPacketRead, 0, len(recipients))
	for _, conn := range recipients {
		if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reads = append(reads, readChatPacket(conn))
	}
	result.postResponse()
	for _, read := range reads {
		got := <-read
		if got.err != nil {
			t.Fatal(got.err)
		}
		packet, err := game.InspectLocalPacket(got.packet)
		if err != nil || packet.Command != game.KinChatNotifyCommand || len(packet.Payload) != 12+len(message) ||
			binary.BigEndian.Uint32(packet.Payload[0:4]) != actor.UIN || binary.BigEndian.Uint32(packet.Payload[4:8]) != kinIndex ||
			binary.BigEndian.Uint32(packet.Payload[8:12]) != uint32(len(message)) || string(packet.Payload[12:]) != message {
			t.Fatalf("family chat delivery: command=%04x payload=%x err=%v", packet.Command, packet.Payload, err)
		}
	}
}
