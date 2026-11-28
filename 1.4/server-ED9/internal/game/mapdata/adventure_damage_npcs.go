package mapdata

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// AdventureDamageNPC preserves the original NPCInfo sequence. Combat-profile
// groups alone cannot identify which of two equal-type NPCs has a particular HP.
type AdventureDamageNPC struct {
	RuntimeID uint16
	BaseID    uint16
	MaxHP     uint16
}

// LoadAdventureDamageNPCs reads only the selected client's fixed map DAT. This
// optional audit failing must never reject ordinary gameplay or alter NPC HP.
// Call before taking the battle mutex; it performs bounded filesystem IO.
func LoadAdventureDamageNPCs(root string, rule AdventureStageRule) ([]AdventureDamageNPC, string, error) {
	if root == "" || rule.MapID == 0 || rule.ExpectedNPCDeaths == 0 || rule.ExpectedNPCDeaths > 256 {
		return nil, "", fmt.Errorf("unsupported damage NPC roster")
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, "", err
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return nil, "", err
	}
	path, err := filepath.EvalSymlinks(filepath.Join(base, "config", fmt.Sprintf("battlefield_map%d.dat", rule.MapID)))
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("damage DAT escapes client root")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() < 2 || before.Size() > 1<<20 {
		return nil, "", fmt.Errorf("damage DAT is not a bounded regular file")
	}
	encoded, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	after, statErr := f.Stat()
	if err != nil || statErr != nil || len(encoded) != int(before.Size()) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return nil, "", fmt.Errorf("damage DAT changed while reading")
	}
	npcs, err := decodeAdventureDamageNPCs(encoded, rule)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(encoded)
	return npcs, hex.EncodeToString(sum[:]), nil
}

func decodeAdventureDamageNPCs(encoded []byte, rule AdventureStageRule) ([]AdventureDamageNPC, error) {
	if len(encoded) < 2 || len(encoded) > 1<<20 {
		return nil, fmt.Errorf("damage DAT length")
	}
	encoded = bytes.Clone(encoded)
	encoded[len(encoded)-1] ^= encoded[0]
	for i := len(encoded) - 2; i >= 0; i-- {
		encoded[i] ^= encoded[i+1]
	}
	compressed := bytes.NewReader(encoded)
	z, err := zlib.NewReader(compressed)
	if err != nil {
		return nil, fmt.Errorf("damage DAT zlib: %w", err)
	}
	decoded, readErr := io.ReadAll(io.LimitReader(z, (8<<20)+1))
	closeErr := z.Close()
	if readErr != nil || closeErr != nil || len(decoded) > 8<<20 || compressed.Len() != 0 {
		return nil, fmt.Errorf("damage DAT inflate/trailing/size")
	}
	var doc struct {
		XMLName xml.Name `xml:"BattleMap"`
		Maps    []struct {
			NPCs []struct {
				Count uint32 `xml:"NPCNum,attr"`
				Nodes []struct {
					XMLName xml.Name
					Info    []struct {
						BaseID  uint16 `xml:"NPCID,attr"`
						HP      uint32 `xml:"HP,attr"`
						Damage  uint32 `xml:"Harm,attr"`
						Defense uint32 `xml:"Defense,attr"`
						Speed   uint32 `xml:"Speed,attr"`
						Boss    bool   `xml:"IsBoss,attr"`
					} `xml:"NPCInfo"`
				} `xml:",any"`
			} `xml:"NPCs"`
		} `xml:"map"`
	}
	d := xml.NewDecoder(bytes.NewReader(decoded))
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if strings.EqualFold(label, "gb2312") || strings.EqualFold(label, "gbk") {
			return simplifiedchinese.GBK.NewDecoder().Reader(in), nil
		}
		return nil, fmt.Errorf("unsupported DAT encoding %q", label)
	}
	if err = d.Decode(&doc); err != nil {
		return nil, err
	}
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		if chars, ok := tok.(xml.CharData); !ok || len(bytes.TrimSpace(chars)) != 0 {
			return nil, fmt.Errorf("trailing DAT XML")
		}
	}
	if len(doc.Maps) != 1 || len(doc.Maps[0].NPCs) != 1 {
		return nil, fmt.Errorf("ambiguous DAT map/NPCs")
	}
	nodes := doc.Maps[0].NPCs[0]
	if nodes.Count != rule.ExpectedNPCDeaths || len(nodes.Nodes) != int(nodes.Count) || nodes.Count == 0 || nodes.Count > 256 {
		return nil, fmt.Errorf("DAT NPC count mismatch")
	}
	type key struct {
		base   uint16
		combat AdventureNPCCombat
	}
	expected := make(map[key]uint32)
	for _, group := range rule.NPCDropGroups {
		var count uint32
		for _, profile := range group.CombatProfiles {
			expected[key{group.BossID, profile.AdventureNPCCombat}] += uint32(profile.Count)
			count += uint32(profile.Count)
		}
		if count != uint32(group.BossCount) {
			return nil, fmt.Errorf("incomplete combat profile")
		}
	}
	result := make([]AdventureDamageNPC, 0, nodes.Count)
	for i, node := range nodes.Nodes {
		if node.XMLName.Local != "NPC"+strconv.Itoa(i+1) || len(node.Info) != 1 {
			return nil, fmt.Errorf("ambiguous DAT NPC sequence")
		}
		info := node.Info[0]
		k := key{info.BaseID, AdventureNPCCombat{Health: info.HP, Damage: info.Damage, Defense: info.Defense, Speed: info.Speed, IsBoss: info.Boss}}
		if info.HP == 0 || info.HP > 65535 || expected[k] == 0 {
			return nil, fmt.Errorf("DAT combat multiset mismatch")
		}
		expected[k]--
		result = append(result, AdventureDamageNPC{RuntimeID: uint16(30300 + i), BaseID: info.BaseID, MaxHP: uint16(info.HP)})
	}
	for _, left := range expected {
		if left != 0 {
			return nil, fmt.Errorf("missing DAT combat profile")
		}
	}
	return result, nil
}
