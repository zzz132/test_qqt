package game

import (
	"encoding/binary"
	"fmt"
	"time"
)

// ITEM_INFO is the fixed-size inventory entry named by the shipped
// QQTMsgData.bin schema. Network payloads use big endian; the x86 client's
// in-process objects use little endian.
const (
	ItemInfoOffsetItemID      = 0
	ItemInfoOffsetNumOfItem   = ItemInfoOffsetItemID + 2
	ItemInfoOffsetItemStatus  = ItemInfoOffsetNumOfItem + 4
	ItemInfoOffsetItemRoleID  = ItemInfoOffsetItemStatus + 1
	ItemInfoOffsetItemEffect  = ItemInfoOffsetItemRoleID + 1
	ItemInfoOffsetItemColor   = ItemInfoOffsetItemEffect + 1
	ItemInfoOffsetBuyTime     = ItemInfoOffsetItemColor + 1
	ItemInfoOffsetAvailPeriod = ItemInfoOffsetBuyTime + 4
	ItemInfoBinarySize        = ItemInfoOffsetAvailPeriod + 4
	MaxItemInfoCount          = 500
	// Durable ownership is paged through the unchanged 500-entry retail arrays.
	MaxInventoryKindCount   = 1000
	ItemPeriodSecondsPerDay = uint32(24 * 60 * 60)

	// ItemStatusAvailable is an owned item shown in the normal inventory or
	// storage list without being active for gameplay or role appearance.
	ItemStatusAvailable byte = 0
	// ItemStatusActive is shared by equipped cosmetics and prepared match
	// items in the legacy ITEM_INFO projection.
	ItemStatusActive byte = 1
	// ItemStatusCollected is the shop's 收藏柜 state. The client sends status
	// 2 when collecting an item and status 0 when restoring it.
	ItemStatusCollected byte = 2
	// ItemStatusLearnedRecipe is the state tested by QQTSection's original
	// recipe lookup before it allows a combine request.
	ItemStatusLearnedRecipe byte = 4
)

// ItemInfo mirrors QQTMsgData.bin's ITEM_INFO names while exposing concise
// JSON names for editable local player profiles.
type ItemInfo struct {
	ItemID     uint16 `json:"id"`
	NumOfItem  uint32 `json:"quantity"`
	ItemStatus byte   `json:"status,omitempty"`
	ItemRoleID byte   `json:"role_id,omitempty"`
	ItemEffect byte   `json:"effect,omitempty"`
	ItemColor  byte   `json:"color,omitempty"`
	BuyTime    uint32 `json:"buy_time,omitempty"`
	// Durable profiles store seconds. Native ITEM_INFO stores days; response
	// writers must use AppendClientNetworkBinary at that boundary.
	AvailPeriod uint32 `json:"available_period,omitempty"`
}

func NewPermanentItemInfo(itemID uint16, quantity uint32) ItemInfo {
	return ItemInfo{
		ItemID:      itemID,
		NumOfItem:   quantity,
		AvailPeriod: LocalPermanentAvailablePeriod,
	}
}

// Active matches QQTSection's generic inventory reconciliation rule: either a
// zero quantity or a zero AvailPeriod invalidates the entry. It deliberately
// does not read the wall clock; use ActiveAt for time-limited entitlements.
func (item ItemInfo) Active() bool {
	return item.NumOfItem > 0 && item.AvailPeriod > 0
}

// ExpiredAt treats BuyTime as the Unix purchase timestamp and AvailPeriod as
// seconds. The original permanent sentinel (and legacy untimed BuyTime=0
// grants) never expire. The exact end second is no longer usable.
func (item ItemInfo) ExpiredAt(now time.Time) bool {
	if item.BuyTime == 0 || item.AvailPeriod == 0 || item.AvailPeriod == LocalPermanentAvailablePeriod {
		return false
	}
	return int64(item.BuyTime)+int64(item.AvailPeriod) <= now.Unix()
}

func (item ItemInfo) ActiveAt(now time.Time) bool {
	return item.Active() && !item.ExpiredAt(now)
}

// ToClientItemInfo converts the durable second-based term to the original
// client's day-based ITEM_INFO. QQTSection+0x2a129 subtracts elapsed / 86400
// from AvailPeriod, not elapsed seconds. Rounding the term up and moving its
// start backwards by the padding preserves the exact expiry second, including
// short VIP terms and partially used rentals renewed by another purchase.
// The returned record is a wire projection and must never be saved as a profile.
func (item ItemInfo) ToClientItemInfo() ItemInfo {
	if item.AvailPeriod == 0 || item.AvailPeriod == LocalPermanentAvailablePeriod {
		return item
	}
	if item.BuyTime == 0 {
		// Legacy untimed grants are permanent in persistence as well.
		item.AvailPeriod = LocalPermanentAvailablePeriod
		return item
	}
	seconds := uint64(item.AvailPeriod)
	days := (seconds + uint64(ItemPeriodSecondsPerDay) - 1) / uint64(ItemPeriodSecondsPerDay)
	padding := days*uint64(ItemPeriodSecondsPerDay) - seconds
	if uint64(item.BuyTime) <= padding {
		// A sub-day term at the Unix epoch cannot have a positive native start.
		// This historical record is expired; never underflow it into the future.
		item.NumOfItem, item.AvailPeriod = 0, 0
		return item
	}
	item.BuyTime -= uint32(padding)
	item.AvailPeriod = uint32(days)
	return item
}

func (item ItemInfo) AppendClientNetworkBinary(dst []byte) []byte {
	return item.ToClientItemInfo().AppendNetworkBinary(dst)
}

// AppendNetworkBinary is the raw schema codec. Its input may already be a
// client projection; it deliberately does not convert units a second time.
func (item ItemInfo) AppendNetworkBinary(dst []byte) []byte {
	start := len(dst)
	dst = append(dst, make([]byte, ItemInfoBinarySize)...)
	encodeItemInfo(dst[start:], item, binary.BigEndian)
	return dst
}

func (item ItemInfo) MemoryBinary() [ItemInfoBinarySize]byte {
	var encoded [ItemInfoBinarySize]byte
	encodeItemInfo(encoded[:], item, binary.LittleEndian)
	return encoded
}

func ParseItemInfoNetwork(data []byte) (ItemInfo, error) {
	return parseItemInfo(data, binary.BigEndian, "network")
}

func ParseItemInfoMemory(data []byte) (ItemInfo, error) {
	return parseItemInfo(data, binary.LittleEndian, "client memory")
}

func encodeItemInfo(dst []byte, item ItemInfo, order binary.ByteOrder) {
	order.PutUint16(dst[ItemInfoOffsetItemID:ItemInfoOffsetNumOfItem], item.ItemID)
	order.PutUint32(dst[ItemInfoOffsetNumOfItem:ItemInfoOffsetItemStatus], item.NumOfItem)
	dst[ItemInfoOffsetItemStatus] = item.ItemStatus
	dst[ItemInfoOffsetItemRoleID] = item.ItemRoleID
	dst[ItemInfoOffsetItemEffect] = item.ItemEffect
	dst[ItemInfoOffsetItemColor] = item.ItemColor
	order.PutUint32(dst[ItemInfoOffsetBuyTime:ItemInfoOffsetAvailPeriod], item.BuyTime)
	order.PutUint32(dst[ItemInfoOffsetAvailPeriod:ItemInfoBinarySize], item.AvailPeriod)
}

func parseItemInfo(data []byte, order binary.ByteOrder, source string) (ItemInfo, error) {
	if len(data) < ItemInfoBinarySize {
		return ItemInfo{}, fmt.Errorf("ITEM_INFO %s bytes %d, need %d", source, len(data), ItemInfoBinarySize)
	}
	return ItemInfo{
		ItemID:      order.Uint16(data[ItemInfoOffsetItemID:ItemInfoOffsetNumOfItem]),
		NumOfItem:   order.Uint32(data[ItemInfoOffsetNumOfItem:ItemInfoOffsetItemStatus]),
		ItemStatus:  data[ItemInfoOffsetItemStatus],
		ItemRoleID:  data[ItemInfoOffsetItemRoleID],
		ItemEffect:  data[ItemInfoOffsetItemEffect],
		ItemColor:   data[ItemInfoOffsetItemColor],
		BuyTime:     order.Uint32(data[ItemInfoOffsetBuyTime:ItemInfoOffsetAvailPeriod]),
		AvailPeriod: order.Uint32(data[ItemInfoOffsetAvailPeriod:ItemInfoBinarySize]),
	}, nil
}
