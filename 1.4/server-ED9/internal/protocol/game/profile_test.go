package game

import "testing"

func TestPlayerProfileRoomPoolMatchesLoginAndNativeCapacity(t *testing.T) {
	for _, test := range []struct {
		name               string
		first, count, last uint16
		valid              bool
	}{
		{"full", 1, 400, 400, true},
		{"legacy omitted count", 1, 0, 400, true},
		{"smaller pool", 1, 100, 100, true},
		{"offset pool", 101, 400, 500, true},
		{"uint16 boundary", 65136, 400, 65535, true},
		{"native overflow", 1, 401, 0, false},
		{"room ID overflow", 65137, 400, 0, false},
		{"zero ID", 0, 400, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			profile := DefaultPlayerProfile()
			profile.MinimumRoomID, profile.RoomCount = test.first, test.count
			first, last, err := profile.RoomIDRange()
			if !test.valid {
				if err == nil || profile.Validate() == nil {
					t.Fatal("invalid native room pool was accepted")
				}
				return
			}
			if err != nil || first != test.first || last != test.last {
				t.Fatalf("room range = %d..%d, %v", first, last, err)
			}
			payload, err := BuildLocalLoginPayload(1, profile.ToClientLoginConfig())
			if err != nil {
				t.Fatal(err)
			}
			response, err := ParseLoginResponseNetwork(payload)
			if err != nil {
				t.Fatal(err)
			}
			if response.NumOfRoom != last-first+1 || response.MinRoomID != first {
				t.Fatalf("login room pool = %d/%d, want %d/%d", response.MinRoomID, response.NumOfRoom, first, last-first+1)
			}
		})
	}
}

func TestPlayerProfileTutorialCompletionUsesNeutralDraw(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.GameInfo.WinNum = 0
	profile.GameInfo.LossNum = 0
	profile.GameInfo.EqualNum = 0
	login := profile.ToLocalLoginConfig()
	if login.GameInfo.EqualNum != 1 {
		t.Fatalf("tutorial completion draw = %d, want 1", login.GameInfo.EqualNum)
	}
}

func TestPlayerProfilePreservesConfiguredRecord(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.GameInfo.WinNum = 5200
	profile.GameInfo.LossNum = 520
	profile.GameInfo.EqualNum = 52
	login := profile.ToLocalLoginConfig()
	if login.GameInfo.WinNum != 5200 || login.GameInfo.LossNum != 520 || login.GameInfo.EqualNum != 52 {
		t.Fatalf("configured record was not preserved: %+v", login.GameInfo)
	}
}

func TestPlayerProfileRejectsAboveClientMaximum(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.GameInfo.Degree = MaxPlayerLevel + 1
	if err := profile.Validate(); err == nil {
		t.Fatal("expected above-maximum degree to be rejected")
	}
	profile = DefaultPlayerProfile()
	profile.GameInfo.Point = MaxPlayerExperience + 1
	if err := profile.Validate(); err == nil {
		t.Fatal("expected above-maximum points to be rejected")
	}
}

func TestSetPermanentInventoryItemPreservesEquippedMetadata(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.Inventory = []ItemInfo{{
		ItemID: LargeStaminaPotionItemID, NumOfItem: 10, ItemStatus: 1,
		ItemRoleID: 2, ItemEffect: 3, ItemColor: 4, AvailPeriod: LocalPermanentAvailablePeriod,
	}}
	if err := profile.SetPermanentInventoryItem(LargeStaminaPotionItemID, 11); err != nil {
		t.Fatal(err)
	}
	got := profile.Inventory[0]
	if got.NumOfItem != 11 || got.ItemStatus != 1 || got.ItemRoleID != 2 || got.ItemEffect != 3 || got.ItemColor != 4 {
		t.Fatalf("updated inventory item lost metadata: %+v", got)
	}
}

func TestClientLoginProjectionKeepsLocalRoomControlCards(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.Inventory = []ItemInfo{
		NewPermanentItemInfo(SinglePlayerAdventureCardItemID, 1),
		NewPermanentItemInfo(SinglePlayerBossCardItemID, 1),
		NewPermanentItemInfo(CompetitiveAICardItemID, 1),
		NewPermanentItemInfo(LargeStaminaPotionItemID, 3),
	}

	client := profile.ToClientLoginConfig()
	if len(client.Items) != 4 || len(profile.Inventory) != 4 {
		t.Fatalf("client inventory lost local control cards: config=%+v profile=%+v", client.Items, profile.Inventory)
	}
	for index, want := range []uint16{SinglePlayerAdventureCardItemID, SinglePlayerBossCardItemID, CompetitiveAICardItemID, LargeStaminaPotionItemID} {
		if client.Items[index].ItemID != want {
			t.Fatalf("client inventory[%d] = %d, want %d", index, client.Items[index].ItemID, want)
		}
	}
}

func TestLoginProjectionPreservesFiniteInventoryPeriod(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.Inventory = []ItemInfo{
		{ItemID: 121, NumOfItem: 1, BuyTime: 1_800_000_000, AvailPeriod: 7 * 24 * 60 * 60},
		{ItemID: 400, NumOfItem: 1, BuyTime: 1_800_000_000, AvailPeriod: 180 * 24 * 60 * 60},
		{ItemID: 20044, NumOfItem: 5},
	}
	login := profile.ToClientLoginConfig()
	for index := range 2 {
		if login.Items[index] != profile.Inventory[index] {
			t.Fatalf("finite item %d changed in login projection: %+v", index, login.Items[index])
		}
	}
	if login.Items[2].AvailPeriod != LocalPermanentAvailablePeriod {
		t.Fatalf("legacy untimed seed item was not made permanent: %+v", login.Items[2])
	}
}

func TestProfileProjectsSharedSocialFields(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.KinIndex = 7
	profile.KinName = "糖家族"
	profile.KinFlagID[0] = 3
	profile.SpouseUIN = 1_000_002
	profile.PatternPoints = []PatternPoint{{GameMode: 1, PatternPoint: 20, PatternLevel: 2, LevelValue: 40}}
	if err := profile.Validate(); err != nil {
		t.Fatal(err)
	}
	list := PlayerListEntryFromProfile(1_000_001, profile)
	if list.Player.KinIndex != 7 || list.Player.KinName != "糖家族" || len(list.Patterns) != 1 {
		t.Fatalf("lobby projection lost social fields: %+v", list)
	}
	room := PlayerInfoInRoomOldFromProfile(1_000_001, profile, 1, 1, 0)
	if room.KinIndex != 7 || room.KinName != "糖家族" || room.KinFlagID[0] != 3 {
		t.Fatalf("room projection lost kin fields: %+v", room)
	}
}
