package probe

import (
	"encoding/binary"
	"io"
	"net"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestShopDealCommitByUINBindsFreshSocketAndReturnsSuccess(t *testing.T) {
	serverSidePrimary, clientSidePrimary := net.Pipe()
	serverSideShop, clientSideShop := net.Pipe()
	defer serverSidePrimary.Close()
	defer clientSidePrimary.Close()
	defer serverSideShop.Close()
	defer clientSideShop.Close()

	const uin uint32 = 1_000_001
	server := &Server{
		liveSessions: make(map[net.Conn]*connectionSession),
		logWriter:    io.Discard,
	}
	primary := &connectionSession{UIN: uin, Profile: game.DefaultPlayerProfile()}
	primary.liveUIN.Store(uin)
	shop := &connectionSession{}
	server.registerLiveSession(primary, serverSidePrimary, "hall", "127.0.0.1:18000", "192.0.2.10:40000")
	server.registerLiveSession(shop, serverSideShop, "shop-type2", "127.0.0.1:18001", "192.0.2.10:40001")

	payload := make([]byte, 16)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint32(payload[4:8], 0x3EE236F1)
	binary.BigEndian.PutUint32(payload[8:12], uin)
	binary.BigEndian.PutUint32(payload[12:16], 7)
	packet := testLocalRoutedPacketWithPayload(t, game.DealCommitByUINCommand, 4, 0xFFFF, 1, uin, payload)

	outcome := server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{
		QQTLoginSuccess: true, QQTShopType2Session: true,
	}}, shop, "shop-type2", "127.0.0.1:18001", "192.0.2.10:40001", packet)
	if !outcome.keepConnection || outcome.result != "qqt_deal_commit_empty_snapshot" || len(outcome.response) == 0 || outcome.closeAfterResponse {
		t.Fatalf("deal commit outcome = %+v", outcome)
	}
	if !shop.auxiliary || shop.UIN != uin || shop.liveUIN.Load() != 0 {
		t.Fatalf("shop session = auxiliary:%t UIN:%d live:%d", shop.auxiliary, shop.UIN, shop.liveUIN.Load())
	}
	inspection, err := game.InspectLocalPacket(outcome.response)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != game.DealCommitByUINCommand || len(inspection.Payload) != 18 || binary.BigEndian.Uint16(inspection.Payload[4:6]) != 0 || binary.BigEndian.Uint16(inspection.Payload[16:18]) != 0 {
		t.Fatalf("deal commit response = %+v", inspection)
	}
}
