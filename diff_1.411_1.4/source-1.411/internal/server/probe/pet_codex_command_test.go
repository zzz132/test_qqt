package probe

import (
	"strings"
	"testing"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestFormatSPetCodexResponseCarriesCardNameAndAcquisition(t *testing.T) {
	message := formatSPetCodex([]persistence.SPetCodexEntry{
		{CardItemID: 28047, Name: "圣诞老人", Acquired: true},
		{CardItemID: 28057, Name: "独角兽", Acquired: false},
	})
	if want := "宠物图鉴|28047,圣诞老人,1;28057,独角兽,0"; message != want {
		t.Fatalf("codex response = %q, want %q", message, want)
	}
	if len([]byte(message)) >= 1024 || strings.Contains(message, "寒光马") {
		t.Fatalf("codex response is oversized or stale: %q", message)
	}
}

func TestElevenSPetCodexCardsFitNativeAcrossSectionNotification(t *testing.T) {
	plan := petplan.BossPoolByRank(petplan.RankS)
	if len(plan) != 11 {
		t.Fatalf("S-rank pet count = %d, want 11", len(plan))
	}
	entries := make([]persistence.SPetCodexEntry, 0, len(plan))
	for _, pet := range plan {
		entries = append(entries, persistence.SPetCodexEntry{
			CardItemID: pet.CardItemID, PetTypeID: pet.PetTypeID,
			Name: pet.Name, Acquired: true,
		})
	}
	const uin uint32 = 1_000_001
	template := testLocalRoutedPacketWithPayload(t, game.ChatAcrossSectionCommand, 3, 0xffff, 1, uin, make([]byte, game.AcrossSectionChatHeaderSize))
	if _, err := game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{
		SourceUIN: uin, Nickname: "系统", Content: formatSPetCodex(entries),
	}); err != nil {
		t.Fatalf("eleven-card codex cannot use the existing 500-byte native chat slot: %v", err)
	}
}
