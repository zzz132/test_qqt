package application

import (
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestRoomBatchReplayRequiresExactDurableMarker(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 0)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = 100000
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	claim := &persistence.RoomSettlementClaim{GameID: 7, Owner: "owner-7", CompletionKey: "key-7",
		Recipients: []persistence.RoomSettlementRecipient{{UIN: 1, Stage: 7}}}
	growth := map[uint32]persistence.PetGrowth{1: {RoomClaim: claim}}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1: profile}, growth, map[uint32]uint32{1: 7}, service.rewardRunNonce); err != nil {
		t.Fatal(err)
	}
	rounds := map[uint32]PetRoundSettlement{1: {GameID: 7, RewardEventID: 7, RoomClaim: claim}}
	if err := service.verifyRoomSettlementReplay(t.Context(), rounds); err != nil {
		t.Fatalf("exact marker rejected: %v", err)
	}
	wrongOwner := *claim
	wrongOwner.Owner = "other-owner"
	rounds[1] = PetRoundSettlement{GameID: 7, RewardEventID: 7, RoomClaim: &wrongOwner}
	if err := service.verifyRoomSettlementReplay(t.Context(), rounds); err == nil {
		t.Fatal("wrong owner was accepted as the same batch")
	}
	wrongKey := *claim
	wrongKey.CompletionKey = "other-key"
	rounds[1] = PetRoundSettlement{GameID: 7, RewardEventID: 7, RoomClaim: &wrongKey}
	if err := service.verifyRoomSettlementReplay(t.Context(), rounds); err == nil {
		t.Fatal("wrong completion key was accepted as the same batch")
	}
	wrongPlan := *claim
	wrongPlan.Recipients = []persistence.RoomSettlementRecipient{{UIN: 1, Stage: 8}}
	rounds[1] = PetRoundSettlement{GameID: 7, RewardEventID: 8, RoomClaim: &wrongPlan}
	if err := service.verifyRoomSettlementReplay(t.Context(), rounds); err == nil {
		t.Fatal("wrong recipient plan was accepted as the same batch")
	}
}
