// talentcheck 打印指定宠物卡的天赋与效果规则，用于验证负百分比/高百分比天赋。
package main

import (
	"fmt"
	"os"
	"strconv"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/itemeffect"
	"qqtang/internal/game/petcatalog"
)

func main() {
	root := os.Args[1]
	wanted := map[uint32]bool{}
	for _, arg := range os.Args[2:] {
		if value, err := strconv.Atoi(arg); err == nil {
			wanted[uint32(value)] = true
		}
	}
	entries, err := itemcatalog.Load(root)
	if err != nil {
		fmt.Println("itemcatalog:", err)
		os.Exit(1)
	}
	catalog, err := petcatalog.Load(root)
	if err != nil {
		fmt.Println("petcatalog:", err)
		os.Exit(1)
	}
	fmt.Printf("道具条目 %d，宠物卡 %d，技能 %d\n", len(entries), len(catalog.CardLinks), len(catalog.Skills))
	for _, card := range catalog.CardLinks {
		if wanted[card.ItemID] {
			fmt.Printf("卡片 %d %s 宠物类型=%d 天赋ID=%v\n  描述=%q\n",
				card.ItemID, card.Name, card.PetTypeID, card.InnateSkills, card.Description)
		}
	}
	for _, definition := range itemeffect.Discover(entries) {
		if !wanted[definition.ItemID] {
			continue
		}
		for _, rule := range definition.Rules {
			fmt.Printf("  规则 target=%s kind=%s percent=%d chance=%d status=%s\n",
				rule.Target, rule.Kind, rule.Percent, rule.Chance, rule.Status)
		}
	}
}
