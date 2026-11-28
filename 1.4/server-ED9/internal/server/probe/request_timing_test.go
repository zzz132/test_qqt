package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestRequestTimingFirstAndSlowRecordsOnly(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	session := &connectionSession{}
	first := server.beginRequestTiming(session, "local-test", "player_list", 8)
	first.finish()
	var event logEvent
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
		t.Fatal(err)
	}
	if event.RequestTiming == nil || event.RequestTiming.Operation != "player_list" || event.ConnectionID != "local-test" {
		t.Fatal("initial list timing was not recorded")
	}
	output.Reset()
	server.beginRequestTiming(session, "local-test", "player_list", 8).finish()
	if output.Len() != 0 {
		t.Fatal("a repeated fast list request produced an info record")
	}
	slow := server.beginRequestTiming(session, "local-test", "player_list", 8)
	slow.started = slow.started.Add(-300 * time.Millisecond)
	slow.finish()
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil || event.RequestTiming.ElapsedMS < 300 {
		t.Fatal("slow repeated request was not recorded")
	}
}

func TestListTimingPreservesNilSessionErrors(t *testing.T) {
	server := &Server{}
	if _, err := server.playerListEntries(nil, game.PlayerListRequest{}); err == nil {
		t.Fatal("nil player-list session unexpectedly succeeded")
	}
	if _, err := server.roomListPage(nil, game.RoomListRequest{}); err == nil {
		t.Fatal("nil room-list session unexpectedly succeeded")
	}
}

func TestInitialLobbyReplyBitsAreBounded(t *testing.T) {
	if initialLobbyReplyBit("qqt_login_success") != 16 || initialLobbyReplyBit("qqt_room_list_3_filter_0_type_0") != 32 || initialLobbyReplyBit("qqt_player_list_10") != 64 {
		t.Fatal("initial lobby response bits changed")
	}
	if initialLobbyReplyBit("account_auth_result") != 0 || initialLobbyReplyBit("qqt_room_preview_2") != 0 {
		t.Fatal("unrelated responses acquired a lobby diagnostic bit")
	}
}

func TestRequestTimingSeparatesMainAndLobbyPools(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "timing.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.EnableLobbyReadPool(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	server := &Server{playerStore: store, logWriter: &output}
	sample := server.beginRequestTiming(&connectionSession{}, "synthetic", "player_list", 8)
	sample.finish()
	var event logEvent
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &event); err != nil {
		t.Fatal(err)
	}
	if event.RequestTiming == nil || event.RequestTiming.GlobalDBWaitScope != "main_player_store_pool" || event.RequestTiming.LobbyReadPoolSize != 2 {
		t.Fatalf("database pool scope was lost: %+v", event.RequestTiming)
	}
	if event.RequestTiming.GlobalDBWaitCount < 0 || event.RequestTiming.LobbyReadWaitCount < 0 {
		t.Fatal("database wait counters became negative")
	}
}
