package petcatalog

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"qqtang/internal/game/petplan"
)

func TestParsePetDefinitions(t *testing.T) {
	contents := `[PetExperience]
ExpTable=0,180,580

#测试宠物
[Pet25001]
Level1=100
Level4=1
Level7=2
`
	definitions, experience, err := parse(contents)
	if err != nil {
		t.Fatal(err)
	}
	if len(definitions) != 1 || definitions[0].Name != "测试宠物" || definitions[0].PetTypeID != 25001 {
		t.Fatalf("definitions = %+v", definitions)
	}
	if len(experience) != 3 || experience[2] != 580 {
		t.Fatalf("experience = %v", experience)
	}
}

func TestParseSkillsUsesSparseClientIDsAndLevels(t *testing.T) {
	contents := `[SkillName]
skill1=糖币之光10%
skill51=糖币加加1级
skill54=糖币加加2级
skill81=勇气加加1级
[SkillDescription]
skill51=宠物一级技能
`
	skills, err := parseSkills(contents)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 4 || skills[1].SkillID != 51 || skills[1].Level != 1 || !skills[1].Learned || skills[2].Level != 2 {
		t.Fatalf("skills = %+v", skills)
	}
	if level, ok := LearnedSkillLevel(81); !ok || level != 1 {
		t.Fatalf("LearnedSkillLevel(81) = %d, %t", level, ok)
	}
}

func TestParseFoodEffectRejectsUnknownOriginalNumbers(t *testing.T) {
	effect, complete := parseFoodEffect("增加宠物体力400点，增加宠物成长值20点。")
	if !complete || effect.Loyalty != 400 || effect.Experience != 20 {
		t.Fatalf("effect = %+v, complete=%t", effect, complete)
	}
	if _, complete = parseFoodEffect("增加宠物体力。"); complete {
		t.Fatal("food without an original numeric value was accepted")
	}
}

func TestDeriveInnateSkillsUsesPetDescriptionAndCapsAtThree(t *testing.T) {
	skills := []SkillDefinition{
		{SkillID: 1, Name: "糖币之光10%"},
		{SkillID: 4, Name: "声望之光5%"},
		{SkillID: 5, Name: "材料闪耀5%"},
		{SkillID: 47, Name: "亲密闪耀5%"},
		{SkillID: 51, Name: "糖币加加1级", Learned: true},
	}
	got, err := deriveInnateSkills("含着奶嘴。具有天赋：糖币之光10%，声望之光5%，亲密闪耀5%。", skills)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != 1 || got[1] != 4 || got[2] != 47 {
		t.Fatalf("innate skills = %v, want [1 4 47]", got)
	}
	if current, err := deriveInnateSkills("2026年万圣节活动宠物卡。天赋：糖币之光10%、声望之光5%、亲密闪耀5%。", skills); err != nil || !reflect.DeepEqual(current, got) {
		t.Fatalf("reviewed text changed innate talents: %v %v", current, err)
	}
	if got, err = deriveInnateSkills("没什么天赋。", skills); err != nil || len(got) != 0 {
		t.Fatalf("no-talent pet = %v, %v", got, err)
	}
	if _, err = deriveInnateSkills("具有天赋：糖币加加1级。", skills); err == nil {
		t.Fatal("learned skill-book skill was accepted as an innate talent")
	}
}

func TestDerivePlanInnateSkillsKeepsRepeatedReviewedTalent(t *testing.T) {
	skills := []SkillDefinition{
		{SkillID: 9, Name: "亲密闪耀7%"},
		{SkillID: 3, Name: "积分闪耀7%"},
		{SkillID: 7, Name: "亲密闪耀7%"},
	}
	pet := petplan.Pet{Talents: []petplan.Talent{
		{Target: "亲密", Kind: petplan.TalentShine, Percent: 7},
		{Target: "积分", Kind: petplan.TalentShine, Percent: 7},
		{Target: "亲密", Kind: petplan.TalentShine, Percent: 7},
	}}
	if got := derivePlanInnateSkills(pet, skills); !reflect.DeepEqual(got, []byte{7, 3, 9}) {
		t.Fatalf("repeated reviewed talents = %v, want [7 3 9]", got)
	}
}

func TestHellfireDragonProjectsThreeReviewedInnateTalents(t *testing.T) {
	catalog, err := Load(filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched"))
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range catalog.CardLinks {
		if link.ItemID != 28079 {
			continue
		}
		if link.PetTypeID != 25914 || !reflect.DeepEqual(link.InnateSkills, []byte{32, 10, 15}) {
			t.Fatalf("Hellfire Dragon innate skills = %+v", link)
		}
		return
	}
	t.Fatal("Hellfire Dragon card was not linked")
}

func TestBossPetPlanCardsLoadFromDeploymentClient(t *testing.T) {
	root := filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	catalog, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.CardLinks) != 86 {
		t.Fatalf("card links = %d, want 86", len(catalog.CardLinks))
	}
	links := make(map[uint32]CardLink, len(catalog.CardLinks))
	for _, link := range catalog.CardLinks {
		links[link.ItemID] = link
	}
	for _, pet := range petplan.All() {
		link, found := links[uint32(pet.CardItemID)]
		if !found || link.PetTypeID != pet.PetTypeID || link.Name != pet.Name {
			t.Fatalf("reviewed pet card %d link = %+v, found=%t, want type=%d name=%q", pet.CardItemID, link, found, pet.PetTypeID, pet.Name)
		}
		if len(link.InnateSkills) != len(pet.Talents) {
			t.Fatalf("reviewed pet card %d innate skills = %v, want %d talents", pet.CardItemID, link.InnateSkills, len(pet.Talents))
		}
		parts := make([]string, 0, len(pet.Talents))
		for _, talent := range pet.Talents {
			kind := "之光"
			if talent.Kind == petplan.TalentShine {
				kind = "闪耀"
			}
			parts = append(parts, fmt.Sprintf("%s%s%d%%", talent.Target, kind, talent.Percent))
		}
		wantDescription := "BOSS地图掉落宠物卡。没有天赋。"
		if len(parts) > 0 {
			wantDescription = "BOSS地图掉落宠物卡。具有天赋：" + strings.Join(parts, "，") + "。"
			if pet.CardItemID == 28079 {
				wantDescription = "S级地狱火龙宠物卡。具有天赋：" + strings.Join(parts, "，") + "。"
			}
			if pet.CardItemID == 28080 {
				wantDescription = "S级沙漠乔驼宠物卡（迷之沙漠第5关沙漠骑士1%，水面11水手0.1%掉落）。具有天赋：" + strings.Join(parts, "，") + "。"
			}
		}
		if petplan.IsPreviewCard(pet.CardItemID) {
			wantDescription = fmt.Sprintf("2026年万圣节活动兑换获得的%s级宠物卡，可领养%s。天赋：%s。", pet.Rank, pet.Name, strings.Join(parts, "、"))
			if pet.CardItemID == 28083 {
				wantDescription = "2026年万圣节活动期间，通过欢乐幸运星抽奖获得的S级宠物卡，可领养霜月猫爵。天赋：" + strings.Join(parts, "、") + "。"
			}
		}
		if pet.CardItemID == petplan.LittleLoliCardItemID {
			wantDescription = "击败金色杰王子时有机会获得的A级宠物卡，可领养小萝莉。天赋：" + strings.Join(parts, "、") + "。"
		}
		if pet.CardItemID == petplan.StarfleeceCardItemID {
			wantDescription = "击败金色杰王子时有机会获得的S级宠物卡，可领养缀夜星。天赋：" + strings.Join(parts, "、") + "。"
		}
		if link.Description != wantDescription {
			t.Fatalf("reviewed pet card %d description = %q, want %q", pet.CardItemID, link.Description, wantDescription)
		}
	}
	for _, itemID := range []uint32{28034, 28053} {
		seen := make(map[byte]struct{})
		for _, skillID := range links[itemID].InnateSkills {
			seen[skillID] = struct{}{}
		}
		if len(seen) != 3 {
			t.Fatalf("repeated-talent card %d skill IDs = %v, want three distinct client slots", itemID, links[itemID].InnateSkills)
		}
	}
}
