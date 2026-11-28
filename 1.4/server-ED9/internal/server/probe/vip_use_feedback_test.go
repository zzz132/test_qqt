package probe

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestVIPUseFailureFeedbackIsSpecificAndDoesNotConsume(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "vip.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	for _, tc := range []struct{ command, want string }{
		{"vip use 121", "请选择VIP 1日卡、3日卡或7日卡"},
		{"vip use 30121", "背包中没有这张卡"},
	} {
		if message, callback := server.executePlayerFeatureCommand(session, tc.command); !strings.Contains(message, tc.want) || callback != nil {
			t.Fatalf("%s returned %q callback=%t", tc.command, message, callback != nil)
		}
	}
	if err := store.SetInventoryItem(t.Context(), uin, game.NewPermanentItemInfo(persistence.VIPOneDayStockID, 2)); err != nil {
		t.Fatal(err)
	}
	if message, callback := server.executePlayerFeatureCommand(session, "vip use 30121"); !strings.Contains(message, "已激活") || callback == nil {
		t.Fatalf("activation did not return refresh callback: %q callback=%t", message, callback != nil)
	}
	if message, callback := server.executePlayerFeatureCommand(session, "vip use 30121"); !strings.Contains(message, "VIP仍在生效") || !strings.Contains(message, "卡片未消耗") || callback != nil {
		t.Fatalf("overlap reply: %q callback=%t", message, callback != nil)
	}
	item, _, err := store.InventoryItem(t.Context(), uin, persistence.VIPOneDayStockID)
	if err != nil || item.NumOfItem != 1 {
		t.Fatalf("duplicate activation: %+v %v", item, err)
	}
}
