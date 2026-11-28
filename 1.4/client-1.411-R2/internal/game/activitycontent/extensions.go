package activitycontent

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petplan"
	"regexp"
	"strconv"
	"strings"
)

const DefinitionsPath = "config/activity-content/definitions.json"
const PetRegistryPath = "config/activity-content/pets.tsv"

// IDs are disjoint from original model files; card/type identity stays stable.
type PetSpec struct {
	Skills    []uint16 `json:"skills"`
	SellPrice uint32   `json:"sell_price"`
	IdleMS    uint32   `json:"idle_ms"`
	WalkMS    uint32   `json:"walk_ms"`
}
type Talent struct {
	ID      byte               `json:"id"`
	Name    string             `json:"name"`
	Target  string             `json:"target"`
	Kind    petplan.TalentKind `json:"kind"`
	Percent uint16             `json:"percent"`
}

//go:embed talents.json
var talentJSON []byte

func Talents() []Talent { var out []Talent; _ = json.Unmarshal(talentJSON, &out); return out }
func TalentByID(id uint16) (Talent, bool) {
	for _, t := range Talents() {
		if uint16(t.ID) == id {
			return t, true
		}
	}
	return Talent{}, false
}

var Categories = strings.Fields("platform bg bomb cap fhadorn bhadorn thadorn hair mask eye mouth ear cloth cladorn fpack npack leg foot huanying footprint frame enter namecard namecardbound petcard")

func SupportedCategory(c string) bool {
	for _, v := range Categories {
		if c == v {
			return true
		}
	}
	return false
}
func movingCategory(c string) bool {
	return c != "platform" && c != "bg" && c != "bomb" && c != "namecard" && c != "namecardbound" && c != "frame" && c != "enter" && c != "petcard"
}

var actions = strings.Fields("stand walk slow wait cry die faint lose sit trigger win birth snow stand_m walk_m cry_m die_m faint_m lose_m trigger_m wait_m win_m slow_m sit_m birth_m snow_m")

func validAction(a string) bool {
	for _, v := range actions {
		if a == v {
			return true
		}
	}
	return false
}
func validateItem(x Item) error {
	if !SupportedCategory(x.Category) {
		return fmt.Errorf("不支持的物品类型：%s", x.Category)
	}
	seen := map[string]bool{"stand": true}
	for _, a := range x.Actions {
		if !validAction(a) || seen[a] {
			return fmt.Errorf("物品%d动作重复或无效：%s", x.ID, a)
		}
		seen[a] = true
	}
	if movingCategory(x.Category) && !seen["walk"] {
		return fmt.Errorf("物品%d必须提供站立和行走动作", x.ID)
	}
	if x.Category == "cloth" {
		for _, a := range []string{"slow", "wait", "cry", "die", "faint", "lose", "sit", "trigger", "win"} {
			if !seen[a] {
				return fmt.Errorf("服装%d缺少%s动作", x.ID, a)
			}
		}
	}
	if x.Category != "petcard" {
		if x.Pet != nil {
			return fmt.Errorf("非宠物卡不能配置宠物")
		}
		return nil
	}
	if x.Pet == nil || len(x.Actions) > 0 {
		return fmt.Errorf("宠物卡必须配置宠物三阶段资源")
	}
	if strings.Contains(x.Description, "天赋：") || strings.Contains(x.Description, "天赋:") {
		return fmt.Errorf("宠物天赋说明由所选天赋自动生成，请勿在说明中重复填写")
	}
	if len(x.Pet.Skills) > 3 || x.Pet.SellPrice > 10000000 || x.Pet.IdleMS < 30 || x.Pet.IdleMS > 1000 || x.Pet.WalkMS < 30 || x.Pet.WalkMS > 1000 {
		return fmt.Errorf("宠物天赋数量、售价或动画间隔无效")
	}
	skillIDs := map[uint16]bool{}
	for _, id := range x.Pet.Skills {
		if _, ok := TalentByID(id); !ok || skillIDs[id] {
			return fmt.Errorf("不支持或重复的宠物天赋%d", id)
		}
		skillIDs[id] = true
	}
	return nil
}
func (x Item) Models() [3]uint32 {
	base := uint32(40000) + (x.ID-MinItemID)*3
	return [3]uint32{base, base + 1, base + 2}
}
func (x Item) DisplayDescription() string {
	if x.Pet == nil {
		return x.Description
	}
	names := []string{}
	for _, id := range x.Pet.Skills {
		t, _ := TalentByID(id)
		names = append(names, t.Name)
	}
	if len(names) == 0 {
		return x.Description
	}
	return x.Description + " 天赋：" + strings.Join(names, "、") + "。"
}
func resourcePaths(x Item) []string {
	out := []string{fmt.Sprintf("object/%s/%s%d_stand.img", x.Category, x.Category, x.ID), fmt.Sprintf("res/uiRes/icon/%s/%s%d.img", x.Category, x.Category, x.ID)}
	for _, a := range x.Actions {
		out = append(out, fmt.Sprintf("object/%s/%s%d_%s.img", x.Category, x.Category, x.ID, a))
	}
	// The retail renderer requests _m variants for some avatar directions/states.
	// Reuse the supplied base action when no explicit variant was uploaded.
	if movingCategory(x.Category) {
		present := map[string]bool{}
		for _, a := range x.Actions {
			present[a] = true
		}
		for _, a := range append([]string{"stand"}, x.Actions...) {
			if !strings.HasSuffix(a, "_m") && !present[a+"_m"] {
				out = append(out, fmt.Sprintf("object/%s/%s%d_%s_m.img", x.Category, x.Category, x.ID, a))
			}
		}
	}
	if x.Pet != nil {
		for _, m := range x.Models() {
			out = append(out, fmt.Sprintf("object/pet/pet%d_stand.img", m), fmt.Sprintf("object/pet/pet%d_walk.img", m), fmt.Sprintf("res/uiRes/icon/pet/pet%d.img", m))
		}
	}
	return out
}

var spritePattern = regexp.MustCompile(`^(?:object/([a-z]+)/([a-z]+)([0-9]+)_([a-z_]+)|res/uiRes/icon/([a-z]+)/([a-z]+)([0-9]+))\.img$`)

func allowedSpritePath(name string) bool {
	m := spritePattern.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	c, stem, digits := m[1], m[2], m[3]
	if c == "" {
		c, stem, digits = m[5], m[6], m[7]
	} else if !validAction(m[4]) {
		return false
	}
	if c != stem {
		return false
	}
	id, e := strconv.ParseUint(digits, 10, 32)
	if e != nil || strconv.FormatUint(id, 10) != digits {
		return false
	}
	if c == "pet" {
		return id >= 40000 && id < 43000 && (m[4] == "" || m[4] == "stand" || m[4] == "walk")
	}
	return (SupportedCategory(c) || c == "item") && id >= uint64(MinItemID) && id <= uint64(MaxItemID)
}
func (s *Store) PetCard(id uint16) (petcatalog.CardLink, bool) {
	x, ok := s.Pet(uint32(id))
	if !ok {
		return petcatalog.CardLink{}, false
	}
	return petcatalog.CardLink{ItemID: x.ID, ResourceID: x.ID, PetTypeID: x.ID, Name: x.Name, Description: x.DisplayDescription(), InnateSkills: x.SkillBytes()}, true
}
func (s *Store) Pet(id uint32) (Item, bool) {
	if s != nil {
		if r := s.current.Load(); r != nil {
			for _, x := range r.Catalog.Items {
				if x.ID == id && x.Pet != nil {
					spec := *x.Pet
					spec.Skills = append([]uint16(nil), spec.Skills...)
					x.Pet = &spec
					x.Actions = append([]string(nil), x.Actions...)
					return x, true
				}
			}
		}
	}
	return Item{}, false
}
func (s *Store) PetPlan(id uint32) (petplan.Pet, bool) {
	x, ok := s.Pet(id)
	if !ok {
		return petplan.Pet{}, false
	}
	p := petplan.Pet{CardItemID: uint16(x.ID), PetTypeID: x.ID, Name: x.Name}
	for _, id := range x.Pet.Skills {
		t, _ := TalentByID(id)
		p.Talents = append(p.Talents, petplan.Talent{Target: t.Target, Kind: t.Kind, Percent: t.Percent})
	}
	return p, true
}
func (s *Store) SalePrice(id uint16) (uint32, bool) {
	x, ok := s.Pet(uint32(id))
	if !ok || x.Pet.SellPrice == 0 {
		return 0, false
	}
	return x.Pet.SellPrice, true
}

// Pet actions must contain all four native directions. A valid image alone
// is insufficient: direction count drives in-world orientation and frame access.
func validatePetSprites(x Item, files map[string][]byte) error {
	if x.Pet == nil {
		if movingCategory(x.Category) {
			for _, a := range append([]string{"stand"}, x.Actions...) {
				p := fmt.Sprintf("object/%s/%s%d_%s.img", x.Category, x.Category, x.ID, a)
				if err := itemcatalog.ValidateDIMGDirections(files[p], 4); err != nil {
					return fmt.Errorf("装备%s：%w", p, err)
				}
			}
		}
		return nil
	}
	for _, m := range x.Models() {
		for _, a := range []string{"stand", "walk"} {
			p := fmt.Sprintf("object/pet/pet%d_%s.img", m, a)
			b := files[p]
			if len(b) < 40 {
				return fmt.Errorf("宠物动作缺失：%s", p)
			}
			if err := itemcatalog.ValidateDIMGDirections(b, 4); err != nil {
				return fmt.Errorf("宠物%s：%w", p, err)
			}
			frames, dirs := binary.LittleEndian.Uint32(b[16:]), binary.LittleEndian.Uint32(b[20:])
			if dirs != 4 || frames%4 != 0 || frames < 4 || frames > 128 {
				return fmt.Errorf("宠物动作必须包含四方向、每方向1至32帧：%s", p)
			}
		}
	}
	return nil
}

func (x Item) SkillBytes() []byte {
	var out []byte
	if x.Pet != nil {
		for _, v := range x.Pet.Skills {
			out = append(out, byte(v))
		}
	}
	return out
}

func PetRegistry(c Catalog) []byte {
	var out strings.Builder
	for _, x := range c.Items {
		if x.Pet != nil {
			fmt.Fprintf(&out, "%d\t%d\n", x.ID, x.Pet.SellPrice)
		}
	}
	return []byte(out.String())
}
func ValidatePetRegistry(b []byte) error {
	seen := map[uint64]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		v := strings.Split(line, "\t")
		if len(v) != 2 {
			return fmt.Errorf("宠物表字段无效")
		}
		id, e := strconv.ParseUint(v[0], 10, 16)
		price, p := strconv.ParseUint(v[1], 10, 32)
		if e != nil || p != nil || id < 33000 || id > 33999 || price > 10000000 || seen[id] {
			return fmt.Errorf("宠物表数据无效")
		}
		seen[id] = true
	}
	return nil
}

func (r Release) RequiresLoader2() bool { return extended(r.Catalog) }
