package game

import (
	"bytes"
	"qqtang/internal/game/itemdelivery"
	"testing"
)

func TestEveningDeliveryExactSchemaAndBothEnvelopes(t *testing.T) {
	receipt := itemdelivery.Receipt{Kind: itemdelivery.ReceiptEpoch, GameID: 91, Epoch: 1, AuthorID: 1, Cursor: 1}
	body, err := receipt.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, schema := range []uint16{itemdelivery.ReceiptSchema - 1, itemdelivery.ReceiptSchema, itemdelivery.ReceiptSchema + 1} {
		request, err := MarshalGameEventPayload(1000001, 19, schema, body)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := ParseGameEventPayload(request)
		if schema != itemdelivery.ReceiptSchema {
			if err == nil {
				t.Fatalf("neighbor schema%x accepted", schema)
			}
			continue
		}
		if err != nil || decoded.UIN != 1000001 || decoded.ClientTag != 19 || !bytes.Equal(decoded.Body, body) {
			t.Fatalf("request roundtrip: %+v %v", decoded, err)
		}
		notification := NotifyGameEvent{RoomID: 7, GameDataSequence: 9, Schema: schema, Body: body}
		wire, err := notification.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		notify, err := ParseNotifyGameEventPayload(wire)
		if err != nil || notify.RoomID != 7 || notify.GameDataSequence != 9 || !bytes.Equal(notify.Body, body) {
			t.Fatalf("notification roundtrip: %+v %v", notify, err)
		}
		if _, err = ParseGameEventPayload(request[:len(request)-1]); err == nil {
			t.Fatal("truncated request accepted")
		}
		if _, err = ParseNotifyGameEventPayload(append(wire, 0)); err == nil {
			t.Fatal("notification tail accepted")
		}
	}
}
