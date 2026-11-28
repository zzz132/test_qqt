package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/protocol/game"
)

func workbookRejectionRecord(t *testing.T, session *connectionSession, event game.GameEvent) (map[string]any, gameEventMessageResult) {
	t.Helper()
	var logs bytes.Buffer
	server := &Server{logWriter: &logs}
	result := server.handleWorkbookDelivery(session, nil, event)
	if result.result != "qqt_workbook_delivery_rejected" || !result.handledWithoutResponse || len(result.response) != 0 {
		t.Fatalf("rejected receipt changed its transport decision: %+v", result)
	}
	if len(server.workbookDeliveries) != 0 || server.playerStore != nil || server.playerService != nil {
		t.Fatal("rejection created a journal or account service")
	}
	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	return record, result
}

func TestWorkbookRejectionDiagnosticsDistinguishInactiveMatchAndForeignAccount(t *testing.T) {
	const uin, requestedGame uint32 = 1000001, 65659
	body, err := (itemdelivery.Receipt{Kind: itemdelivery.ReceiptResume, GameID: requestedGame}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, reason string
		sessionGame  uint32
		requestUIN   uint32
	}{
		{"same_account_after_settlement", "no_active_game", 0, uin},
		{"foreign_account_in_active_game", "identity_mismatch", requestedGame, uin + 1},
		{"foreign_account_after_settlement", "identity_mismatch", 0, uin + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			session := &connectionSession{UIN: uin, RoomID: 45, CurrentGameID: test.sessionGame, connectionID: "tcp-audit"}
			session.Profile.PlayerID = 282
			record, _ := workbookRejectionRecord(t, session, game.GameEvent{UIN: test.requestUIN, Schema: itemdelivery.ReceiptSchema, Body: body})
			if record["account_id"] != "1000001" || record["connection_id"] != "tcp-audit" || record["reject_reason"] != test.reason {
				t.Fatalf("missing authenticated correlation/reason: %v", record)
			}
			context, ok := record["workbook_delivery"].(map[string]any)
			if !ok {
				t.Fatalf("missing receipt/session distinction: %v", record)
			}
			for key, want := range map[string]uint32{"requested_game_id": requestedGame, "authenticated_game_id": test.sessionGame,
				"requested_uin": test.requestUIN, "authenticated_uin": uin, "authenticated_player_id": 282} {
				if context[key] != float64(want) {
					t.Errorf("%s = %v, want %d", key, context[key], want)
				}
			}
			if test.reason == "no_active_game" && strings.Contains(record["error_context"].(string), "identity differs") {
				t.Fatal("an ended match was still reported as a foreign identity")
			}
			if _, exists := record["session_id"]; exists {
				t.Fatal("public connection correlation must not expose a login/session credential")
			}
		})
	}
}

func TestWorkbookRejectionDiagnosticsDoNotInventGameFromMalformedReceipt(t *testing.T) {
	session := &connectionSession{UIN: 1000001, RoomID: 45, connectionID: "tcp-audit"}
	session.Profile.PlayerID = 282
	record, _ := workbookRejectionRecord(t, session, game.GameEvent{UIN: session.UIN, Schema: itemdelivery.ReceiptSchema, Body: []byte("short")})
	context, ok := record["workbook_delivery"].(map[string]any)
	if !ok {
		t.Fatalf("missing receipt metadata: %v", record)
	}
	if _, exists := context["requested_game_id"]; exists {
		t.Fatal("malformed receipt was assigned a fabricated requested game")
	}
	if context["authenticated_game_id"] != float64(0) {
		t.Fatal("zero authenticated game must remain explicit")
	}
}

func TestWorkbookRejectionDiagnosticsPreserveExplicitInvalidRequestedZero(t *testing.T) {
	body, err := (itemdelivery.Receipt{Kind: itemdelivery.ReceiptResume, GameID: 65659}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint32(body[8:12], 0)
	session := &connectionSession{UIN: 1000001, RoomID: 45, connectionID: "tcp-audit"}
	record, _ := workbookRejectionRecord(t, session, game.GameEvent{UIN: session.UIN, Schema: itemdelivery.ReceiptSchema, Body: body})
	context, ok := record["workbook_delivery"].(map[string]any)
	if !ok || context["requested_game_id"] != float64(0) {
		t.Fatalf("explicit invalid zero was hidden or confused with missing bytes: %v", record)
	}
}
