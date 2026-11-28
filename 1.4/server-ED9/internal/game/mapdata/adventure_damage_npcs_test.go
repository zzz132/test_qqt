package mapdata

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func encodeDamageDAT(t *testing.T, source string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write([]byte(source))
	w.Close()
	encoded := b.Bytes()
	for i := 0; i < len(encoded)-1; i++ {
		encoded[i] ^= encoded[i+1]
	}
	encoded[len(encoded)-1] ^= encoded[0]
	return encoded
}
func TestAdventureDamageNPCOrderedHPAndMultiset(t *testing.T) {
	rule := AdventureStageRule{MapID: 1602, ExpectedNPCDeaths: 2, NPCDropGroups: []AdventureNPCDropGroup{{BossID: 30001, BossCount: 2, CombatProfiles: []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 7, Damage: 10, Speed: 1}}, {Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 90, Damage: 10, Speed: 1}}}}}}
	base := `<BattleMap><map><NPCs NPCNum="2"><NPC1><NPCInfo NPCID="30001" HP="90" Harm="10" Defense="0" Speed="1" IsBoss="0"/></NPC1><NPC2><NPCInfo NPCID="30001" HP="7" Harm="10" Defense="0" Speed="1" IsBoss="0"/></NPC2></NPCs></map></BattleMap>`
	got, e := decodeAdventureDamageNPCs(encodeDamageDAT(t, base), rule)
	if e != nil || len(got) != 2 || got[0].MaxHP != 90 || got[1].MaxHP != 7 || got[1].RuntimeID != 30301 {
		t.Fatal("lost original NPC order", got, e)
	}
	for _, mutate := range []func(string) string{func(s string) string { return s + "<root/>" }, func(s string) string { return s[:len(s)-7] }, func(s string) string { return `<BattleMap><map/><map/></BattleMap>` }} {
		if _, e := decodeAdventureDamageNPCs(encodeDamageDAT(t, mutate(base)), rule); e == nil {
			t.Fatal("accepted ambiguous DAT")
		}
	}
	rule.NPCDropGroups[0].CombatProfiles[0].Health = 8
	if _, e := decodeAdventureDamageNPCs(encodeDamageDAT(t, base), rule); e == nil {
		t.Fatal("accepted unapproved HP")
	}
}
func TestAdventureDamageNPCActualSelectedDAT(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit selected client root required")
	}
	rules := loadLostForestRules(t)
	for _, id := range []uint32{1602, 1804} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			rule, ok := rules.Stage(id)
			if !ok {
				t.Fatal(id)
			}
			npcs, hash, e := LoadAdventureDamageNPCs(root, rule)
			if e != nil || len(npcs) != int(rule.ExpectedNPCDeaths) || len(hash) != 64 {
				t.Fatal(npcs, hash, e)
			}
		})
	}
}
func TestAdventureDamageNPCRejectsOversizeAndEscapingDAT(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "config"), 0700)
	f, e := os.Create(filepath.Join(root, "config", "battlefield_map1602.dat"))
	if e != nil {
		t.Fatal(e)
	}
	f.Truncate((1 << 20) + 1)
	f.Close()
	if _, _, e = LoadAdventureDamageNPCs(root, AdventureStageRule{MapID: 1602, ExpectedNPCDeaths: 1}); e == nil {
		t.Fatal("oversize accepted")
	}
	if _, _, e = LoadAdventureDamageNPCs(root, AdventureStageRule{MapID: 1602, ExpectedNPCDeaths: 257}); e == nil {
		t.Fatal("NPC count unbounded")
	}
}
