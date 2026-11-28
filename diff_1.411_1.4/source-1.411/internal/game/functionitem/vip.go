package functionitem

import "fmt"

const (
	VIPActiveItemID    uint16 = 121
	VIPOneDayStockID   uint16 = 30121
	VIPSevenDayStockID uint16 = 30122
	VIPThreeDayStockID uint16 = 30123
)

// ValidateStockReward rejects the live VIP entitlement in reward formats that
// only grant permanent inventory. Explicitly timed VIP grants (for example the
// welcome pack) and the activation transition remain separate and supported.
func ValidateStockReward(itemID uint16) error {
	if itemID == VIPActiveItemID {
		return fmt.Errorf("121 是已生效 VIP 权益，不能作为永久道具奖励；请选择待使用的 VIP 1 日卡 30121、3 日卡 30123 或 7 日卡 30122")
	}
	return nil
}
