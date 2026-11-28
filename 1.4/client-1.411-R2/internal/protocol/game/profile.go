package game

import (
	"fmt"

	"qqtang/internal/protocol/directory"
)

// PlayerProfile contains the local character fields that are currently proven
// to be consumed from the schema-0x07D5 game-login response. It deliberately
// excludes the transport key and the UIN: the key remains fixed to the local
// protocol identity, while the UIN is validated against the client's request.
type PlayerProfile struct {
	Nickname string `json:"nickname"`
	Gender   byte   `json:"gender"`
	IconID   byte   `json:"icon_id"`
	PlayerID uint16 `json:"player_id"`
	Identity uint32 `json:"identity"`
	// Server-only cumulative salary stamp, absent from native packet encoding.
	StaffSalaryTotal  uint64 `json:"staff_salary_total,omitempty"`
	StaffRoleRevision uint64 `json:"staff_role_revision,omitempty"`
	// NewbieRole and its companions are server-only weekly policy projections.
	// Client saves can never assign them: persistence rewrites them from
	// player_newbie_roles on every write. Identity colour bits are display-only.
	NewbieRole           uint8          `json:"newbie_role,omitempty"`
	NewbiePoints         uint32         `json:"newbie_points,omitempty"`
	NewbieWeekStart      string         `json:"newbie_week_start,omitempty"`
	NewbieRevision       uint64         `json:"newbie_revision,omitempty"`
	SectionID            uint16         `json:"section_id"`
	RoomCount            uint16         `json:"room_count"`
	MinimumRoomID        uint16         `json:"minimum_room_id"`
	TutorialCompleted    bool           `json:"tutorial_completed"`
	GameInfo             GameInfo       `json:"game_info"`
	Inventory            []ItemInfo     `json:"inventory"`
	SectionMode          byte           `json:"section_mode"`
	ExtraSectionModeInfo uint32         `json:"extra_section_mode_info"`
	SectionIdentity      uint32         `json:"section_identity"`
	Reason               string         `json:"reason"`
	Honor                uint32         `json:"honor"`
	TaskCount            uint16         `json:"task_count"`
	TaskGrade            uint16         `json:"task_grade"`
	TaskGameCount        uint16         `json:"task_game_count"`
	TaskGameFinished     uint16         `json:"task_game_finished"`
	KinIndex             uint32         `json:"kin_index,omitempty"`
	KinName              string         `json:"kin_name,omitempty"`
	KinFlagID            KinFlagID      `json:"kin_flag_id,omitempty"`
	SpouseUIN            uint32         `json:"spouse_uin,omitempty"`
	PatternPoints        []PatternPoint `json:"pattern_points,omitempty"`
	// PatternModeVersion stamps the GameMode numbering epoch of the persisted
	// mode-rank records. Absent (0) means the retired 0/1/2 numbering; the
	// loader shifts such records once via MigrateLegacyPatternModes.
	PatternModeVersion int `json:"pattern_mode_version,omitempty"`
	// ExperienceLocked is the GM "卡级" switch: while set, competitive and
	// adventure settlement grants experience but the award is zeroed, so an
	// operator can park an account at its current level.
	ExperienceLocked bool `json:"experience_locked"`
	// AdventureTierOverride selects combat attributes only. Nil uses the real
	// courage level; an override can never exceed the real HP tier.
	AdventureTierOverride *byte `json:"adventure_tier_override,omitempty"`
	// MutedUntil is the unix second at which the running staff "禁言" (chat
	// mute) expires; zero means the account may chat. MutedUntilForever marks
	// the sentinel that never expires.
	MutedUntil int64 `json:"muted_until"`
	// MutedReason is the operator's note for the running mute. The native
	// client has no surface for it, so it stays server-side evidence for the
	// GM backend.
	MutedReason string `json:"muted_reason,omitempty"`
	// BannedUntil is the unix second until which the account is blocked from
	// completing a game login; zero means the account may log in.
	BannedUntil int64 `json:"banned_until"`
	// BanReason is the operator's note for the running login block.
	BanReason string `json:"ban_reason,omitempty"`
}

func DefaultPlayerProfile() PlayerProfile {
	return PlayerProfile{
		Nickname:          "LocalPlayer",
		PlayerID:          1,
		SectionID:         1,
		RoomCount:         RoomListMaximumCount,
		MinimumRoomID:     1,
		TutorialCompleted: true,
		GameInfo: GameInfo{
			Money:  99_999_999,
			Degree: 1,
			RoleID: 1,
		},
	}
}

func (profile PlayerProfile) Validate() error {
	if profile.AdventureTierOverride != nil && *profile.AdventureTierOverride > MaxAdventureLevel {
		return fmt.Errorf("adventure tier override must be in 0..%d", MaxAdventureLevel)
	}
	if NewbieRole(profile.NewbieRole) > NewbieRoleGuardian {
		return fmt.Errorf("newbie role must be in 0..%d", NewbieRoleGuardian)
	}
	if profile.NewbieWeekStart != "" {
		if _, err := ParseNewbieWeekKey(profile.NewbieWeekStart); err != nil {
			return err
		}
	}
	if profile.Nickname != "" {
		if _, err := encodeLegacyGBKText(profile.Nickname, PlayerNicknameSlotSize); err != nil {
			return fmt.Errorf("nickname: %w", err)
		}
	}
	if profile.PlayerID == 0 {
		return fmt.Errorf("player_id must be non-zero")
	}
	if profile.SectionID == 0 {
		return fmt.Errorf("section_id must be non-zero")
	}
	if profile.MinimumRoomID == 0 {
		return fmt.Errorf("minimum_room_id must be non-zero")
	}
	if _, _, err := profile.RoomIDRange(); err != nil {
		return err
	}
	if _, err := encodeLegacyGBKText(profile.KinName, playerKinNameMaximum); err != nil {
		return fmt.Errorf("kin_name: %w", err)
	}
	if len(profile.PatternPoints) > patternPointMaxCount {
		return fmt.Errorf("pattern point count %d exceeds %d", len(profile.PatternPoints), patternPointMaxCount)
	}
	for index, record := range profile.PatternPoints {
		if record.GameMode < PatternGameModeBun || record.GameMode > PatternGameModeSculpture {
			return fmt.Errorf("pattern point record %d has invalid game mode %d", index, record.GameMode)
		}
	}
	if err := profile.GameInfo.ValidateLocalClientBounds(); err != nil {
		return fmt.Errorf("game_info: %w", err)
	}
	seenItems := make(map[uint16]struct{}, len(profile.Inventory))
	if len(profile.Inventory) > MaxInventoryKindCount {
		return fmt.Errorf("inventory kind count %d exceeds %d", len(profile.Inventory), MaxInventoryKindCount)
	}
	for index, item := range profile.Inventory {
		if item.ItemID == 0 {
			return fmt.Errorf("inventory[%d].id must be non-zero", index)
		}
		if _, duplicate := seenItems[item.ItemID]; duplicate {
			return fmt.Errorf("inventory has duplicate item ID %d", item.ItemID)
		}
		seenItems[item.ItemID] = struct{}{}
		if item.NumOfItem == 0 {
			return fmt.Errorf("inventory[%d] quantity must be non-zero", index)
		}
	}
	if _, err := BuildLocalLoginPayload(1, profile.ToClientLoginConfig()); err != nil {
		return fmt.Errorf("local player profile: %w", err)
	}
	return nil
}

// RoomIDRange is the pool advertised in RESPONSE_LOGIN. QQTSection's native
// room cache has 400 slots; its initializer and paging use NumOfRoom/MinRoomID
// from that response. An omitted count in an old profile uses the full pool.
func (profile PlayerProfile) RoomIDRange() (first, last uint16, err error) {
	count := profile.RoomCount
	if count == 0 {
		count = RoomListMaximumCount
	}
	if count > RoomListMaximumCount {
		return 0, 0, fmt.Errorf("room_count %d exceeds client room capacity %d", count, RoomListMaximumCount)
	}
	end := uint32(profile.MinimumRoomID) + uint32(count) - 1
	if profile.MinimumRoomID == 0 || end > 0xFFFF {
		return 0, 0, fmt.Errorf("room pool %d + %d is outside non-zero uint16 room IDs", profile.MinimumRoomID, count)
	}
	return profile.MinimumRoomID, uint16(end), nil
}

// ToLocalLoginConfig performs the explicit domain-to-protocol conversion from
// editable JSON profile data to the confirmed RESPONSE_LOGIN fields.
func (profile PlayerProfile) ToLocalLoginConfig() LocalLoginConfig {
	roomCount := profile.RoomCount
	if roomCount == 0 {
		roomCount = RoomListMaximumCount
	}
	gameInfo := profile.GameInfo
	// QQTSection calls the first-begin tutorial only when all three outcome
	// counters are zero. Preserve user-authored statistics; otherwise use one
	// draw as the neutral, proven completion marker.
	if profile.TutorialCompleted {
		gameInfo = gameInfo.WithTutorialCompletionMarker()
	}
	items := append([]ItemInfo(nil), profile.Inventory...)
	for index := range items {
		// An omitted period in old JSON seed profiles means permanent. Keep
		// finite purchased/granted periods intact: this projection is also used
		// by persistence, so overwriting them would turn rentals permanent on
		// the next save or match settlement.
		if items[index].NumOfItem > 0 && items[index].AvailPeriod == 0 {
			items[index].AvailPeriod = LocalPermanentAvailablePeriod
		}
	}
	return LocalLoginConfig{
		PlayerID:             profile.PlayerID,
		Identity:             profile.Identity,
		SectionID:            profile.SectionID,
		KeyGameData:          append([]byte(nil), directory.LocalKey...),
		NumOfRoom:            roomCount,
		MinRoomID:            profile.MinimumRoomID,
		GameInfo:             gameInfo,
		Items:                items,
		SectionMode:          profile.SectionMode,
		ExtraSectionModeInfo: profile.ExtraSectionModeInfo,
		SectionIdentity:      profile.SectionIdentity,
		Reason:               []byte(profile.Reason),
		Honor:                profile.Honor,
		TaskCount:            profile.TaskCount,
		TaskGrade:            profile.TaskGrade,
		TaskGameCount:        profile.TaskGameCount,
		TaskGameFinished:     profile.TaskGameFinished,
		Patterns:             append([]PatternPoint(nil), profile.PatternPoints...),
	}
}

// ToClientLoginConfig returns a bounded retail inventory window. Local room-control
// cards must remain in ITEM_INFO so the categorized shop tabs can display them
// and the client's native item cache can retain ownership. Their complete
// itemCFG/commodityCFG registrations also let the two ordinary backpack views
// render the shared artwork, name and description instead of a loading tile.
func (profile PlayerProfile) ToClientLoginConfig() LocalLoginConfig {
	config := profile.ToLocalLoginConfig()
	config.Items = profile.ClientInventoryPage(0).Items
	return config
}

// SetPermanentInventoryItem updates a typed local inventory entry without
// creating duplicate IDs. A zero quantity removes the item.
func (profile *PlayerProfile) SetPermanentInventoryItem(itemID uint16, quantity uint32) error {
	if profile == nil {
		return fmt.Errorf("player profile is nil")
	}
	if itemID == 0 {
		return fmt.Errorf("inventory item ID must be non-zero")
	}
	for index := range profile.Inventory {
		if profile.Inventory[index].ItemID != itemID {
			continue
		}
		if quantity == 0 {
			profile.Inventory = append(profile.Inventory[:index], profile.Inventory[index+1:]...)
			return nil
		}
		// Quantity changes (for example settlement rewards) must not silently
		// unequip an item or erase its role/effect metadata.
		profile.Inventory[index].NumOfItem = quantity
		profile.Inventory[index].AvailPeriod = LocalPermanentAvailablePeriod
		return nil
	}
	if quantity > 0 {
		if len(profile.Inventory) >= MaxInventoryKindCount {
			return fmt.Errorf("inventory kind limit %d reached", MaxInventoryKindCount)
		}
		profile.Inventory = append(profile.Inventory, NewPermanentItemInfo(itemID, quantity))
	}
	return nil
}
