package probe

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Optional export feeds the original TDR/QQTSection/Python23 route harness;
// the client test must consume the server's complete payload, not recreate it.
func TestPetCodexRouteNativeFixtures(t *testing.T) {
	entries := make([]persistence.PetCodexEntry, 0, 65)
	for _, pet := range petplan.AllCodex() {
		entries = append(entries, persistence.PetCodexEntry{CodexPet: pet, Acquired: true, Activated: true})
	}
	const uin uint32 = 1000001
	template := testLocalRoutedPacketWithPayload(t, game.ChatAcrossSectionCommand, 3, 0xffff, 1, uin, make([]byte, game.AcrossSectionChatHeaderSize))
	var fixtures []map[string]any
	snapshot := persistence.PetCodexDailySnapshot{
		ActivatedCount: 65, PointBPS: 4800, CourageBPS: 5050,
		MoneyBPS: 4300, IntimacyBPS: 4550, MaterialBPS: 4600,
	}
	for page := 0; page < 6; page++ {
		message, err := formatPetCodexPage(entries, page, 3, snapshot)
		if err != nil {
			t.Fatal(err)
		}
		packet, err := game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{SourceUIN: uin, Nickname: "系统", Content: message})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := game.InspectLocalPacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		rawPacket, err := game.BuildLocalRawSectionChatNotification(template, "QQT_PET_CODEX|1000001|"+message)
		if err != nil {
			t.Fatal(err)
		}
		rawDecoded, err := game.InspectLocalPacket(rawPacket)
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, map[string]any{"page": page, "uin": uin, "name": "系统", "message": message, "payload_hex": hex.EncodeToString(decoded.Payload), "command": decoded.Command, "raw_payload_hex": hex.EncodeToString(rawDecoded.Payload)})
	}
	if path := os.Getenv("QQT_PET_CODEX_ROUTE_FIXTURE"); path != "" {
		data, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
