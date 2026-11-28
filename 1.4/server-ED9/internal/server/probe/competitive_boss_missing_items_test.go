package probe

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestBossMissingParticipantMaterialsRejectsBeforeDebit(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServer(t)
	server.itemNamesByID = map[uint16]string{402: "格里芬召唤道具", 403: "圣诞老人召唤道具", 433: "年兽服饰", 431: "年兽饰品", 437: "年兽祭品"}
	owner.Profile.Nickname, peer.Profile.Nickname = "房主", "队友"
	owner.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(403, 2)}
	participants := []match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID, TeamID: 1}, {PlayerID: peer.Profile.PlayerID, TeamID: 1}}
	selected := mapdata.CompetitiveMap{ID: 906, BossCandidates: mapdata.LookupCompetitiveBossCandidates(906)}
	activation, err := server.resolveCompetitiveMatchActivation(owner, selected, participants)
	var missing *competitiveBossMissingItemsError
	if !errors.As(err, &missing) || activation.Active || len(activation.SummonItems) != 0 {
		t.Fatalf("activation=%+v err=%v", activation, err)
	}
	if !strings.Contains(missing.Message, "队友") || !strings.Contains(missing.Message, "圣诞老人召唤道具") || strings.Contains(missing.Message, "格里芬召唤道具") {
		t.Fatal(missing.Message)
	}
	if inventoryQuantity(owner.Profile.Inventory, 403) != 2 || owner.CurrentGameID != 0 {
		t.Fatal("failed admission consumed material or allocated a match")
	}
	rejection := classifyStartGameRejection(err)
	if rejection.ResultID != game.StartGameResultItemRequired || rejection.Message != missing.Message {
		t.Fatalf("rejection=%+v", rejection)
	}
	peer.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(403, 1)}
	activation, err = server.resolveCompetitiveMatchActivation(owner, selected, participants)
	if err != nil || !activation.Active || activation.Candidate.ID != "christmas_griffin" {
		t.Fatalf("qualified start=%+v %v", activation, err)
	}
	if inventoryQuantity(owner.Profile.Inventory, 403) != 2 || inventoryQuantity(peer.Profile.Inventory, 403) != 1 {
		t.Fatal("read-only qualification consumed items")
	}
}

func TestBossMissingItemsNamesBothFirstMateAlternativesAndOwnedNianOutfit(t *testing.T) {
	server := &Server{itemNamesByID: map[uint16]string{460: "完整海盗地图", 450: "海盗地图碎片", 433: "年兽服饰", 431: "年兽饰品", 437: "年兽祭品"}}
	players := []match.CompetitiveParticipant{{PlayerID: 1}, {PlayerID: 2}}
	profiles := map[uint16]game.PlayerProfile{1: {Nickname: "甲"}, 2: {Nickname: "乙"}}
	inventories := map[uint16][]game.ItemInfo{1: {game.NewPermanentItemInfo(460, 1)}, 2: {game.NewPermanentItemInfo(450, 29)}}
	err := server.missingCompetitiveBossItems(mapdata.LookupCompetitiveBossCandidates(411), players, inventories, profiles, 1)
	if err == nil || !strings.Contains(err.Error(), "完整海盗地图") || !strings.Contains(err.Error(), "海盗地图碎片") || !strings.Contains(err.Error(), "需要30个，当前29个") || !strings.Contains(err.Error(), "或") {
		t.Fatalf("alternate requirements=%v", err)
	}
	candidate, _ := mapdata.LookupCompetitiveBossCandidate("great_nian")
	inventories[1] = []game.ItemInfo{game.NewPermanentItemInfo(437, 1), game.NewPermanentItemInfo(433, 1), game.NewPermanentItemInfo(431, 1)}
	inventories[2] = []game.ItemInfo{game.NewPermanentItemInfo(437, 1), game.NewPermanentItemInfo(431, 1)}
	err = server.missingCompetitiveBossItems([]mapdata.CompetitiveBossCandidate{candidate}, players, inventories, profiles, 1)
	if err == nil || !strings.Contains(err.Error(), "年兽服饰（需持有，不消耗）") || strings.Contains(err.Error(), "年兽祭品") {
		t.Fatalf("ownership-only requirement=%v", err)
	}
}
func TestBossMissingItemsSystemNoticeReachesHostAndRoomPeer(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServer(t)
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	oldConnection := peer.connection
	peer.connection = serverSide
	server.liveMu.Lock()
	delete(server.liveSessions, oldConnection)
	server.liveSessions[serverSide] = peer
	server.liveMu.Unlock()
	template := taskPacketForTest(t, game.TaskActionCommand, peer.UIN, peer.Profile.PlayerID, 2)
	peer.notePacket(template)
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, owner.UIN)
	binary.BigEndian.PutUint32(payload[4:], 1)
	request := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 1, owner.UIN, payload)
	message := "玩家“乙”缺少年兽祭品，无法开局。"
	result, err := server.buildRoomMatchStartRejection(request, owner, &competitiveBossMissingItemsError{Message: message})
	if err != nil || result.afterFollowUp == nil {
		t.Fatalf("rejection=%+v %v", result, err)
	}
	hostPacket, err := game.InspectLocalPacket(result.followUp)
	if err != nil {
		t.Fatal(err)
	}
	wantHost, err := game.BuildLocalRoomChatNotification(request, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: owner.Profile.PlayerID, Content: message})
	if err != nil {
		t.Fatal(err)
	}
	hostExpected, _ := game.InspectLocalPacket(wantHost)
	if !bytes.Equal(hostPacket.Payload, hostExpected.Payload) {
		t.Fatal("host did not receive specific system rejection")
	}
	clientSide.SetReadDeadline(time.Now().Add(3 * time.Second))
	received := readChatPacket(clientSide)
	result.afterFollowUp()
	got := <-received
	if got.err != nil {
		t.Fatal(got.err)
	}
	packet, err := game.InspectLocalPacket(got.packet)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: peer.Profile.PlayerID, Content: message})
	if err != nil {
		t.Fatal(err)
	}
	decoded, _ := game.InspectLocalPacket(expected)
	if !bytes.Equal(packet.Payload, decoded.Payload) {
		t.Fatal("room peer did not receive same system notice")
	}
}
