package game

// RoomFastEventID identifies a compact real-time event transported by the
// waiting-room fast path. These are native object-message IDs, not top-level
// game-service commands.
type RoomFastEventID uint16

const (
	RoomPlayerMoveInfoEvent RoomFastEventID = 0x0BB8
	RoomPlayerPutBombEvent  RoomFastEventID = 0x0BB9
)

// LegacyUDPMessageType is the QQTPPP datagram type stored in the common
// 18-byte header. It is independent from the TCP game-service command space.
type LegacyUDPMessageType uint16

const (
	LegacyUDPPresenceType  LegacyUDPMessageType = 1
	LegacyUDPMulticastType LegacyUDPMessageType = 2
	LegacyUDPRoomPeerType  LegacyUDPMessageType = 3
)

// This file is the authoritative home for protocol enum families and bit
// sets. Numeric payload sizes and message-local schema IDs stay beside their
// codecs; values shared by handlers and application services live here.

type PlayerIdentity uint32

const (
	IdentityOrdinary      PlayerIdentity = 0
	IdentityQQMember      PlayerIdentity = 1 << 5
	IdentityPurpleDiamond PlayerIdentity = 1 << 13
)

// Official staff bits. QQTSection gates its staff presentation on these bits
// of the player Identity dword: with any of them set the bugle renderer takes
// its staff branch (test 0x00070006) and prefixes the line with the title plus
// the sender's UIN, e.g. "[网管][1000001]小猫味说:大家好" — the "头衔+工号"
// format the native format strings ([巡查 %u]/[网管 %u]/[%u]) describe.
//
// The bit values below are pinned to what the shipped client actually renders:
//   - IdentityNetAdmin = 0x40000  -> "[网管]" (confirmed in game)
//   - IdentityPatrol   = 0x20000  -> "[巡查]" (confirmed in game)
//   - IdentityReferee  = 0x10000  -> referee title
const (
	IdentityPatrol   PlayerIdentity = 1 << 17 // 巡查 / 巡察员
	IdentityReferee  PlayerIdentity = 1 << 16 // 裁判
	IdentityNetAdmin PlayerIdentity = 1 << 18 // 网管 / 游戏管理员
	IdentityStreamer PlayerIdentity = 1 << 19 // 主播（客户端经 QQTSection.dll 热补丁渲染为橙色 [主播] 头衔）
	// Server-managed singleton; also carry the native patrol bit for old clients.
	IdentityAntiCheatCaptain PlayerIdentity = 1 << 20
)

// IdentityStaffMask is every bit the client treats as an official staff role.
const IdentityStaffMask = IdentityPatrol | IdentityReferee | IdentityNetAdmin

// IdentityWithStaffPerks returns the identity a locally managed titled account
// should carry: on this desk 网管 / 巡查 / 裁判 / 主播 are all also 紫钻贵族, so
// the diamond bit is added while every role bit is preserved — the client keeps
// painting the genuine role title from the role bits, and the account
// additionally gets the purple-diamond presentation and room privileges. Only
// the role bits gate this; an ordinary or plain 紫钻 identity is returned
// untouched.
func IdentityWithStaffPerks(identity uint32) uint32 {
	if identity&uint32(IdentityAntiCheatCaptain) != 0 {
		identity |= uint32(IdentityPatrol)
	}
	if identity&uint32(IdentityNetAdmin|IdentityPatrol|IdentityReferee|IdentityStreamer) == 0 {
		return identity
	}
	return identity | uint32(IdentityPurpleDiamond)
}

type FindFriendStatus byte

const (
	// uiSelRoom.pyc's ui_getPlayerDetail maps these exact wire values to
	// offline, online, in-room, and in-game profile text respectively.
	FindFriendStatusOffline FindFriendStatus = 0
	FindFriendStatusOnline  FindFriendStatus = 1
	FindFriendStatusInRoom  FindFriendStatus = 2
	FindFriendStatusInGame  FindFriendStatus = 3
)

type RoomListOperation byte

const (
	// Native selection: operation 1 includes all room states; operation 2
	// requests waiting rooms. GameMode is zero or the direct native rule ID.
	RoomListOperationAllRooms RoomListOperation = 1
	// RoomListOperationRefresh is emitted by the original client every five
	// seconds after a login response advertises a non-zero room pool.
	RoomListOperationRefresh RoomListOperation = 2
)

type RoomListGameModeFilter byte

const (
	RoomListFilterAllRooms RoomListGameModeFilter = 0
	// AllMaps uses the same zero mode; operation 2 selects waiting rooms.
	RoomListFilterAllMaps RoomListGameModeFilter = 0
	RoomListFilterNormal  RoomListGameModeFilter = 1
)

func (filter RoomListGameModeFilter) CompetitiveMode() (byte, bool) {
	switch filter {
	case 1, 2, 3, 4, 5, 6, 7, 8, 13:
		return byte(filter), true
	default:
		return 0, false
	}
}

type RoomListFlag byte

const (
	// QQTSection consumes four independent ROOM_INFO bits. Bit 0 says that
	// the room is preparing; the client derives joinable/full from the packed
	// current/capacity nibbles and renders a cleared bit as an in-match card.
	// Bits 1..3 are password, free rule and VIP.
	RoomListFlagInMatch   RoomListFlag = 0
	RoomListFlagPreparing RoomListFlag = 1 << 0
	RoomListFlagPassword  RoomListFlag = 1 << 1
	RoomListFlagFreeRule  RoomListFlag = 1 << 2
	RoomListFlagVIP       RoomListFlag = 1 << 3
	roomListKnownFlags                 = RoomListFlagPreparing | RoomListFlagPassword | RoomListFlagFreeRule | RoomListFlagVIP
)

func (flags RoomListFlag) Valid() bool { return flags&^roomListKnownFlags == 0 }

// RoomPropertyFlag is the two-bit rule value passed by CreateRoom and the
// room-property UI. It is deliberately distinct from RoomListFlag: lobby
// ROOM_INFO places the password/free properties at bits 1 and 2 after its
// preparing marker.
type RoomPropertyFlag byte

const (
	RoomPropertyStandard   RoomPropertyFlag = 0
	RoomPropertyPassword   RoomPropertyFlag = 1 << 0
	RoomPropertyFreeRule   RoomPropertyFlag = 1 << 1
	roomPropertyKnownFlags                  = RoomPropertyPassword | RoomPropertyFreeRule
)

func (flags RoomPropertyFlag) Valid() bool {
	return flags&^roomPropertyKnownFlags == 0
}

func (flags RoomPropertyFlag) HasPassword() bool {
	return flags&RoomPropertyPassword != 0
}

func (flags RoomPropertyFlag) UsesFreeRule() bool {
	return flags&RoomPropertyFreeRule != 0
}

// EnterRoomResultID is the native RESPONSE_ENTER_ROOM_OLD result family.
// Values below are backed by QQTSection's result switch and its GBK messages.
type EnterRoomResultID uint16

const (
	EnterRoomResultSuccess           EnterRoomResultID = 0
	EnterRoomResultRoomUnavailable   EnterRoomResultID = 9
	EnterRoomResultRoomFull          EnterRoomResultID = 13
	EnterRoomResultPasswordIncorrect EnterRoomResultID = 14
	EnterRoomResultGameInProgress    EnterRoomResultID = 19
)

// ModifyRoomFlags is QQTSection's native change mask. It describes which
// name/password inputs changed; it does not carry the standard/free rule.
// That explicit two-bit value belongs to REQUEST_MODIFY_ROOM.RoomFlag.
type ModifyRoomFlags uint32

const (
	ModifyRoomNameChanged     ModifyRoomFlags = 1 << 0
	ModifyRoomPasswordPresent ModifyRoomFlags = 1 << 1
	ModifyRoomPasswordChanged ModifyRoomFlags = 1 << 2
	ModifyRoomPasswordEnabled ModifyRoomFlags = 1 << 3
	modifyRoomKnownFlags                      = ModifyRoomNameChanged | ModifyRoomPasswordPresent | ModifyRoomPasswordChanged | ModifyRoomPasswordEnabled
)

type RoomSeatStatus byte

const (
	RoomSeatStatusOpen   RoomSeatStatus = 1
	RoomSeatStatusLocked RoomSeatStatus = 2
)

// ClientRuleMode is the internal mode stored on the client's active gameplay
// rule object. It is not a wire-level room or settlement enum.
type ClientRuleMode byte

const (
	ClientRuleModeStandard  ClientRuleMode = 0x00
	ClientRuleModeAdventure ClientRuleMode = 0x0C
)

// SettlementGameMode is the final byte of NOTIFY_GAME_OVER. It deliberately
// does not share ClientRuleMode values. A controlled legacy-client probe proves
// that value 2 is accepted for an adventure result, while the active client
// rule object uses 12. It does not prove that this byte suppresses the client's
// own competitive-record projection; the 5.2 client increments that transient
// UI copy for both tested values 2 and 12.
type SettlementGameMode byte

const (
	SettlementGameModeCompetitive SettlementGameMode = 0
	SettlementGameModeAdventure   SettlementGameMode = 2
)

// PatternGameMode is the independent discriminator nested in PATTERN_POINT.
// Its concrete values remain unnamed until client consumers are proven.
type PatternGameMode byte

type GameResultCode byte

const (
	GameResultLoss GameResultCode = 0
	GameResultDraw GameResultCode = 1
	GameResultWin  GameResultCode = 2
)

type ShopBuyResult uint16

const (
	ShopBuyResultSuccess ShopBuyResult = 0
	ShopBuyResultFailed  ShopBuyResult = 1
)

type ShopDealType uint16

const (
	// ShopDealTypePurchase is the normal self-purchase path used by uiShop.py.
	ShopDealTypePurchase ShopDealType = 2
)

type ShopPaymentMethod uint16

const (
	ShopPayTypeQCoin     ShopPaymentMethod = 1
	ShopPayTypeGameMoney ShopPaymentMethod = 3
	ShopPayTypeVNet      ShopPaymentMethod = 4
	ShopPayTypeKubiGem   ShopPaymentMethod = 6
	ShopPayTypeQPoint    ShopPaymentMethod = 7
)

// PetEventID is REQUEST_HANDLE_PET.EventID. These values are shared by the
// native QQTSection send wrappers and the response dispatcher, so they belong
// in the central protocol enum registry rather than in a packet handler.
type PetEventID uint32

const (
	PetEventFeed       PetEventID = 1
	PetEventActivate   PetEventID = 2
	PetEventDeactivate PetEventID = 3
	PetEventRelease    PetEventID = 4
	PetEventRename     PetEventID = 5
	PetEventLearnSkill PetEventID = 6
	PetEventAdopt      PetEventID = 7
)

func (event PetEventID) Valid() bool {
	return event >= PetEventFeed && event <= PetEventAdopt
}

type HandlePetResult uint16

const (
	HandlePetResultSuccess HandlePetResult = 0
	HandlePetResultFailed  HandlePetResult = 1
)
