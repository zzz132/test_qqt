// combinecheck validates the authoritative combine recipe catalog and can
// export a player-facing Markdown synthesis table. It never opens the player
// database and does not mutate account data.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"qqtang/internal/game/craftcatalog"
)

func main() {
	recipesPath := flag.String("recipes", "", "authoritative combine recipe JSON")
	markdownPath := flag.String("markdown", "", "optional Markdown table output path")
	flag.Parse()
	if strings.TrimSpace(*recipesPath) == "" {
		fmt.Fprintln(os.Stderr, "-recipes is required")
		os.Exit(2)
	}

	catalog, err := craftcatalog.LoadCombineJSON(*recipesPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if strings.TrimSpace(*markdownPath) != "" {
		if err = os.WriteFile(*markdownPath, []byte(renderMarkdown(catalog)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	categories := make(map[string]int)
	for _, recipe := range catalog.Recipes {
		categories[recipe.Category]++
	}
	type categoryCount struct {
		Name    string `json:"name"`
		Recipes int    `json:"recipes"`
	}
	counts := make([]categoryCount, 0, len(categories))
	for name, count := range categories {
		counts = append(counts, categoryCount{Name: name, Recipes: count})
	}
	sort.Slice(counts, func(i, j int) bool { return counts[i].Name < counts[j].Name })
	result := struct {
		Version    uint32          `json:"version"`
		Recipes    int             `json:"recipes"`
		Categories []categoryCount `json:"categories"`
		Markdown   string          `json:"markdown,omitempty"`
	}{Version: catalog.Version, Recipes: len(catalog.Recipes), Categories: counts, Markdown: *markdownPath}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func renderMarkdown(catalog *craftcatalog.CombineCatalog) string {
	var output strings.Builder
	fmt.Fprintf(&output, "# QQ堂道具合成表（配方版本 %d）\n\n", catalog.Version)
	output.WriteString("本表由服务端实际加载的权威配方自动生成。客户端提交的成品和材料编号必须与本表完全一致，材料数量由服务端决定。\n\n")
	output.WriteString("## 使用方法\n\n")
	output.WriteString("1. 背包中持有对应的合成书，并使用一次完成学习；合成书不会消失。\n")
	output.WriteString("2. 准备表中所列的全部材料和数量，在游戏合成界面选择成品后执行合成。\n")
	output.WriteString("3. 合成成功后，各项材料按表扣除，成品增加 1 件。材料不足或配方不符时不会部分扣料。\n\n")
	output.WriteString("## 完整配方\n\n")
	output.WriteString("| 序号 | 分类 | 成品（道具 ID） | 合成书 ID | 所需材料 | 说明 |\n")
	output.WriteString("|---:|---|---|---:|---|---|\n")
	for index, recipe := range catalog.Recipes {
		materials := make([]string, 0, len(recipe.Materials))
		for _, material := range recipe.Materials {
			materials = append(materials, fmt.Sprintf("%s（%d）×%d", escape(material.Name), material.ItemID, material.Quantity))
		}
		fmt.Fprintf(&output, "| %d | %s | %s（%d） | %d | %s | %s |\n",
			index+1, escape(recipe.Category), escape(recipe.Name), recipe.ProductItemID,
			recipe.BookItemID, strings.Join(materials, "；"), escape(recipe.Description))
	}
	output.WriteString("\n## 服务端规则\n\n")
	output.WriteString("- 合成书、成品和材料均按道具 ID 校验，客户端不能自报其他配方。\n")
	output.WriteString("- 扣除全部材料与发放成品在同一数据库事务中完成；任一步失败都会整体回滚。\n")
	output.WriteString("- 已学习状态会在登录和背包状态变化时从合成书状态自动修复，避免旧账号丢失配方。\n")
	return output.String()
}

func escape(value string) string {
	value = strings.ReplaceAll(value, "|", "\\|")
	value = strings.ReplaceAll(value, "\r", " ")
	return strings.ReplaceAll(value, "\n", " ")
}
