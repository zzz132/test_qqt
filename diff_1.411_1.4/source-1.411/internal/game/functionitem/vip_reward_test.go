package functionitem

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBreakEggVIPRewardsUseUnstartedStock(t *testing.T) {
	path := filepath.Join("..", "..", "..", "configs", "break-egg-rewards.json")
	catalog, err := LoadBreakEggCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	reward, tier, err := catalog.Select(GoldEggItemID, IronHammerItemID, bytes.NewReader(make([]byte, 32)))
	if err != nil || tier != 3 || reward.ItemID != VIPOneDayStockID || reward.Quantity != 1 {
		t.Fatalf("default gold egg VIP reward = %+v, tier=%d, err=%v", reward, tier, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad-vip.json")
	if err := os.WriteFile(bad, []byte(strings.Replace(string(data), `"item_id": 30121`, `"item_id": 121`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBreakEggCatalog(bad); err == nil || !strings.Contains(err.Error(), "30121") {
		t.Fatalf("live VIP entitlement accepted in permanent egg rewards: %v", err)
	}
}
