#!/usr/bin/env python3
"""Generate client codex metadata and the player-facing table from the server plan."""
import argparse
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BEGIN = "# BEGIN GENERATED PET CODEX DATA"
END = "# END GENERATED PET CODEX DATA"
TARGETS = ("积分", "勇气", "糖币", "亲密", "材料")


def percent(bps):
    return ("%g" % (bps / 100)) + "%"


def generate():
    plan = json.loads((ROOT / "internal/game/petplan/pet_codex_plan.json").read_text(encoding="utf-8"))
    catalog = json.loads((ROOT / "internal/game/petplan/client_card_plan.json").read_text(encoding="utf-8"))["pets"]
    sale_catalog = catalog
    collection = {pet["card_item_id"]: pet for pet in catalog if pet.get("preview_only")}
    assert {entry["card_item_id"] for entry in plan["collection"]} == set(collection) and len(plan["collection"]) == len(collection)
    catalog = [pet for pet in catalog if not pet.get("preview_only")]
    pets = {pet["card_item_id"]: pet for pet in catalog}
    assert len(pets) == len(catalog) == len(plan["entries"])
    seen = set()
    totals = dict.fromkeys(TARGETS, 0)
    ranks = {rank: [0, 0] for rank in "DCBAS"}
    data = [BEGIN, "qqtPetCodexCards = ("]
    rows = []
    for entry in plan["entries"]:
        card_id = entry["card_item_id"]
        assert card_id not in seen
        seen.add(card_id)
        pet = pets[card_id]
        rank = pet["rank"]
        bps = plan["rank_bonus_basis_points"][rank]
        targets = entry["targets"]
        assert len(targets) == len(set(targets)) == plan["rank_attribute_counts"][rank]
        assert set(targets).issubset(TARGETS)
        data.append("    %r," % ((card_id, pet["name"], rank, bps, tuple(targets)),))
        for target in targets:
            totals[target] += bps // 5 if target == "亲密" else bps
        ranks[rank][0] += 1
        ranks[rank][1] += sum(bps // 5 if target == "亲密" else bps for target in targets)
        bonuses = [target + " +" + percent(bps // 5 if target == "亲密" else bps) for target in targets]
        if len(bonuses) == 1:
            bonuses.append("—")
        rows.append("| %s | %s | %d | %s | %s |" % (rank, pet["name"], card_id, bonuses[0], bonuses[1]))
    data.extend((")", "qqtPetCodexCollectionCards = ("))
    collection_rows = []
    cards = [entry["card_item_id"] for entry in plan["entries"] + plan["collection"]]
    version = 0
    for card_id in cards:
        version = (version * 65599 + card_id) % 2147483647
    for entry in plan["collection"]:
        card_id = entry["card_item_id"]
        pet = collection[card_id]
        bonuses = entry["bonuses"]
        targets = tuple(target for target in TARGETS if target in bonuses)
        assert len(bonuses) == len(targets) == plan["rank_attribute_counts"][pet["rank"]]
        rates = tuple(bonuses[target] for target in targets)
        assert all(0 < rate <= 10000 for rate in rates)
        data.append("    %r," % ((card_id, pet["name"], pet["rank"], rates, targets),))
        for target in TARGETS:
            version = (version * 65599 + bonuses.get(target, 0)) % 2147483647
        values = [target + " +" + percent(bonuses[target] // 5 if target == "亲密" else bonuses[target]) for target in targets]
        collection_rows.append("| %s | %s | %s |" % (pet["name"], pet["rank"], "，".join(values)))
    data.extend((")", "qqtPetCodexSnapshotCards = qqtPetCodexCards + qqtPetCodexCollectionCards",
                 "qqtPetCodexCollectionBonusVersion = %r" % str(version)))
    # Card ownership/sale is independent from release status in the permanent
    # activation codex. Preview cards can be issued by GM or special events.
    data.append("qqtPetSaleCards = (")
    for pet in sale_catalog:
        data.append("    %r," % ((pet["card_item_id"], pet["name"], pet["rank"]),))
    data.extend((")", END))
    path = ROOT / "scripts/feature-ui/uiMain.py"
    old = path.read_text(encoding="utf-8")
    start, end = old.index(BEGIN), old.index(END) + len(END)
    updated = old[:start] + "\n".join(data) + old[end:]
    doc = ["# 宠物图鉴加成表", "", f"常规宠物共 {len(rows)} 种。成功放生一只达到4级的宠物后，永久记录该种图鉴，新增加成在次日北京时间00:00生效；重复放生不叠加。重新领养、换宠物、重登均保留加成，无需携带已放生的宠物。所有激活图鉴自动累计，没有属性选择按钮。", "",
           "D/C/B 每种一个固定属性，分别 +1%/+1.5%/+2%；A 每种两个固定属性，每项 +2.5%；S 每种两个固定属性，每项 +5%；其中亲密固定百分比统一为上述数值的五分之一。", "", "## 常规图鉴全部激活后", "", "| 收益 | 满图鉴加成 | 适用范围 |", "| --- | ---: | --- |"]
    scopes = {"积分": "竞技结算的基础积分；地图捡到的积分不参加加成",
              "勇气": "探险结算勇气；加成不计入基础勇气排行榜，沿用现有限额处理；普通小猪的禁获勇气规则仍生效",
              "糖币": "对局结算糖币；商城退款、赠币、重复宠物卡补偿不加成",
              "亲密": "夫妻同场竞技与探险结算亲密；各自图鉴与出战宠物固定比例相加，再取夫妻较高值一次；闪耀概率保持独立",
              "材料": "探险结算实际捡到的材料数量；不提高宠物卡、装备或其他道具掉率"}
    for target in TARGETS:
        doc.append("| %s | +%s | %s |" % (target, percent(totals[target]), scopes[target]))
    doc.extend(("", "五类合计 **%s 个百分点**。这是分布在不同收益上的合计，不代表任意一项收益都增加 %s%%。" % ("%g" % (sum(totals.values()) / 100), "%g" % (sum(totals.values()) / 100)), "",
                "图鉴与携带宠物的同类固定百分比加成相加；概率翻倍另行触发。亲密度的百分比加成仅保留原来的五分之一，例如75%改为15%；基础亲密不变。其他装备、账户倍率沿用现有结算顺序。", "",
                "存储与每日快照保留原始图鉴比例，读取亲密比例时只转换一次；显示总计直接使用服务器有效比例，不再次除以五。历史亲密和放生激活记录不变，戒指固定亲密、显式购买奖励和婚姻等级经验加成不缩减。", "",
                "材料的小数余量按账号、材料种类分别保存，夫妻亲密的小数余量按夫妻保存；攒够 1 个后发放，重登、重启不丢失，结算失败或重复结算不会多发。其他结算奖励按整数取整。", "",
                "竞技和探险夫妻亲密随结算事务冻结到同一持久队列，后台单次派发；夫妻固定比例取两人较高合计值，闪耀概率也只取较高的一次，同率按固定账号顺序选择，不将两次概率叠加。提前离场者的宠物效果随探险记录保存，重启后仍可恢复。", "",
                "## 等级贡献", "", "| 等级 | 种数 | 每种属性数 | 非亲密／亲密加成 | 该等级合计 |", "| --- | ---: | ---: | ---: | ---: |"))
    for rank, (count, total) in ranks.items():
        doc.append("| %s | %d | %d | %s | %s 个百分点 |" % (rank, count, plan["rank_attribute_counts"][rank], percent(plan["rank_bonus_basis_points"][rank])+"／"+percent(plan["rank_bonus_basis_points"][rank]//5), "%g" % (total / 100)))
    doc.extend(("", "## 每种宠物的固定加成", "", "| 等级 | 宠物 | 宠物卡编号 | 属性一 | 属性二 |", "| --- | --- | ---: | --- | --- |"))
    doc.extend(rows)
    doc.extend(("", "常规宠物的旧领养记录仍保留。图鉴加成以原有放生记录为准。", "",
                "## 珍藏宠物", "", "首次领养永久点亮，加成于次日北京时间 00:00 生效。已有领养记录自动补认，加成于功能启用后首个北京时间 00:00 生效。每种计一次，加成和常规图鉴相加。", "",
                "| 宠物 | 等级 | 加成 |", "| --- | --- | --- |"))
    doc.extend(collection_rows)
    doc.append("")
    return {path: updated, ROOT / "docs/pet-codex-release.md": "\n".join(doc)}, totals, len(rows)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    files, totals, count = generate()
    for path, content in files.items():
        if args.check:
            if not path.exists() or path.read_text(encoding="utf-8") != content:
                raise SystemExit("stale generated codex file: " + str(path))
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8", newline="\n")
    print(json.dumps({"pets": count, "bonus_basis_points": totals, "total_percentage_points": sum(totals.values()) / 100}, ensure_ascii=False))


if __name__ == "__main__":
    main()
