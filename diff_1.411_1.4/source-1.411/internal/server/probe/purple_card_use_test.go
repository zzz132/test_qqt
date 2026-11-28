package probe

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Purple Diamond deliberately uses the verified experience-card warehouse
// command path, not 0x007D. The 12-byte UseItemInRoom request has only
// UIN/ClientTime/ItemID and therefore no unique client operation ID.
func TestPurpleDiamondCardUsesExperienceWarehouseCommandWithStableToken(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "purple-probe.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_301
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{
		game.NewPermanentItemInfo(persistence.PurpleSevenDayStockItemID, 1),
		game.NewPermanentItemInfo(persistence.PurpleThirtyDayStockItemID, 1),
	}
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	session := &connectionSession{UIN: uin, Profile: profile}
	now := time.Now()
	sevenToken := strings.Repeat("a", 32)
	message, after := server.executePlayerFeatureCommand(session, "purple use 30124 "+sevenToken)
	if !strings.Contains(message, "紫钻已续期") || !strings.Contains(message, "剩余0张") || after == nil {
		t.Fatalf("seven-day purple use = %q callback=%t", message, after != nil)
	}
	if _, found, err := store.InventoryItem(t.Context(), uin, persistence.PurpleSevenDayStockItemID); err != nil || found {
		t.Fatalf("seven-day card remained after use: found=%t err=%v", found, err)
	}
	// The same operation token is a retry, not a second purchase.
	replay, after := server.executePlayerFeatureCommand(session, "purple use 30124 "+sevenToken)
	if !strings.Contains(replay, "原请求已确认") || after == nil {
		t.Fatalf("seven-day replay = %q callback=%t", replay, after != nil)
	}
	identityAfterReplay, err := store.EffectiveIdentity(t.Context(), uin, 0, now.Add(8*24*time.Hour))
	if err != nil || identityAfterReplay&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatalf("replay extended identity: 0x%X err=%v", identityAfterReplay, err)
	}

	thirtyToken := strings.Repeat("b", 32)
	message, after = server.executePlayerFeatureCommand(session, "purple use 30125 "+thirtyToken)
	if !strings.Contains(message, "紫钻已续期") || !strings.Contains(message, "剩余0张") || after == nil {
		t.Fatalf("thirty-day purple use = %q callback=%t", message, after != nil)
	}
	if _, found, err := store.InventoryItem(t.Context(), uin, persistence.PurpleThirtyDayStockItemID); err != nil || found {
		t.Fatalf("thirty-day card remained after use: found=%t err=%v", found, err)
	}
	identity, err := store.EffectiveIdentity(t.Context(), uin, 0, time.Now().Add(29*24*time.Hour))
	if err != nil || identity&uint32(game.IdentityPurpleDiamond) == 0 {
		t.Fatalf("purple identity not active after card use: 0x%X err=%v", identity, err)
	}
	invalid, after := server.executePlayerFeatureCommand(session, "purple use 30124 "+strings.Repeat("z", 32))
	if !strings.Contains(invalid, "请求编号无效") || after != nil {
		t.Fatalf("invalid purple token = %q callback=%t", invalid, after != nil)
	}
}
