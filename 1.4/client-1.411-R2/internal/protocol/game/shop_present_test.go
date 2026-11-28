package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"
)

// Produced by the original QQTEncoder.dll's TDR encoder with the shipped
// QQTMsgData.bin (schema 0x040E), including its counted AttachInfo vector.
const nativeShopPresentEmpty = "000f42411122334400015f9100020003000f424200005200010005"
const nativeShopPresentNote = "000f42411122334400015f9100020003000f424208c9fac8d5bfecc0d6005200010005"

func TestShopPresentRequestMatchesNativeVectors(t *testing.T) {
	if ShopPresentCommand != 0x025A || ShopPresentRequestSchema != 0x040E || ShopPresentResponseSchema != 0x07F6 {
		t.Fatal("shop-present identifiers differ from the original client table")
	}
	for _, vector := range []string{nativeShopPresentEmpty, nativeShopPresentNote} {
		payload, err := hex.DecodeString(vector)
		if err != nil {
			t.Fatal(err)
		}
		packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(ShopPresentCommand), payload...))
		request, err := DecodeLocalShopPresentRequest(packet)
		if err != nil {
			t.Fatal(err)
		}
		if request.UIN != 1_000_001 || request.ClientTime != 0x11223344 || request.CommodityID != 90_001 ||
			request.DealType != 2 || request.PayType != ShopPayTypeGameMoney || request.RecipientUIN != 1_000_002 ||
			len(request.AttachInfo) != int(payload[20]) || request.ClientVersion != 0x00520001 || request.AgreeMixedPayment != 5 {
			t.Fatalf("native request decoded incorrectly: %+v", request)
		}
		if _, err := DecodeLocalShopBuyRequest(packet); err == nil {
			t.Fatal("a gift with DealType=2 decoded as a self-purchase")
		}
	}

	payload, _ := hex.DecodeString(nativeShopPresentEmpty)
	payload[20] = 255
	payload = append(append(append([]byte(nil), payload[:21]...), bytes.Repeat([]byte{'x'}, 255)...), payload[21:]...)
	packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(ShopPresentCommand), payload...))
	request, err := DecodeLocalShopPresentRequest(packet)
	if err != nil || len(request.AttachInfo) != 255 || request.ClientVersion != 0x00520001 || request.AgreeMixedPayment != 5 {
		t.Fatalf("maximum counted note = %+v, %v", request, err)
	}
}

func TestShopPresentDisabledResponseMatchesNativeVector(t *testing.T) {
	payload, _ := hex.DecodeString(nativeShopPresentEmpty)
	packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(ShopPresentCommand), payload...))
	response, err := BuildLocalShopPresentDisabledResponse(packet)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := InspectLocalPacket(response)
	if err != nil {
		t.Fatal(err)
	}
	// Original schema-0x07F6 encoding: failed, a fixed GBK message, DealType=2,
	// PayType=3 and PayMoney=0. Unlike RESPONSE_BUY, there is no item array.
	want, err := hex.DecodeString("0001c9ccb3c7d4f9cbcdb9a6c4dcd2d1b9d8b1d500000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000002000300000000")
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != ShopPresentCommand || inspection.EnvelopeUIN != 1_000_001 || !bytes.Equal(inspection.Payload, want) {
		t.Fatalf("gift rejection differs from native RESPONSE_PRESENT: command=0x%04X, payload=%x", inspection.Command, inspection.Payload)
	}
}

func TestShopPresentMalformedBodiesStillReceiveFailure(t *testing.T) {
	valid, _ := hex.DecodeString(nativeShopPresentEmpty)
	mismatch := append([]byte(nil), valid...)
	binary.BigEndian.PutUint32(mismatch[0:4], 1_000_002)
	wrongCount := append([]byte(nil), valid...)
	wrongCount[20] = 255
	for _, payload := range [][]byte{nil, valid[:20], valid[:26], append(append([]byte(nil), valid...), 0), mismatch, wrongCount} {
		packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(ShopPresentCommand), payload...))
		if _, err := DecodeLocalShopPresentRequest(packet); err == nil {
			t.Fatalf("malformed gift decoded: %x", payload)
		}
		response, err := BuildLocalShopPresentDisabledResponse(packet)
		if err != nil {
			t.Fatal(err)
		}
		inspection, err := InspectLocalPacket(response)
		if err != nil || len(inspection.Payload) != 138 || binary.BigEndian.Uint16(inspection.Payload[:2]) != 1 || binary.BigEndian.Uint32(inspection.Payload[134:138]) != 0 {
			t.Fatalf("malformed gift did not get a zero-cost failure: %+v, %v", inspection, err)
		}
	}
	wrongCommand := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(ShopBuyCommand), valid...))
	if _, err := BuildLocalShopPresentDisabledResponse(wrongCommand); err == nil {
		t.Fatal("gift rejection accepted a different transport command")
	}
	if _, err := BuildLocalShopPresentDisabledResponse([]byte{0, 1, 2}); err == nil {
		t.Fatal("gift rejection accepted an invalid encrypted envelope")
	}
}
