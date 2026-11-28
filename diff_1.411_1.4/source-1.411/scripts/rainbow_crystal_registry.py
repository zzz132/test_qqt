"""Activity-only crystal registration; no commodity or five-pack is created."""
from pathlib import Path
import re
import reviewed_item_registry

ITEM_ID = 20065
NAME = "炫水晶"
LEGACY_DESCRIPTION = "用于锻造道具。每次消耗1个，100%成功，必出5级特效；39种颜色随机，不出黑色，七彩概率7/248（约2.82%）。"
DESCRIPTION = "珍稀锻造材料，可通过2026年万圣节活动兑换获得。每次消耗1个，锻造必定成功并获得5级特效。随机产生39种颜色，不含黑色；其中七彩概率约为2.82%。"
ENTRY = ("forge", 8, NAME, DESCRIPTION, "", 0)


def sync(registry, root, check=False):
    desc = root / "config/propdescrip.xml"
    old_desc = desc.read_bytes()
    text = old_desc.decode("gbk")
    descriptions = list(re.finditer(r'<prop(\d+)\s+id="20065"[^>]*>', text))
    if len(descriptions) > 1:
        raise RuntimeError("duplicate crystal tooltip")
    if descriptions:
        tag = descriptions[0].group()
        if f'name="{NAME}"' not in tag or not any(f'description="{value}"' in tag for value in (DESCRIPTION, LEGACY_DESCRIPTION)):
            raise RuntimeError("crystal tooltip is already assigned differently")
        text = text[:descriptions[0].start()] + tag.replace(f'description="{LEGACY_DESCRIPTION}"', f'description="{DESCRIPTION}"') + text[descriptions[0].end():]
    if not descriptions:
        anchor = re.search(r'(?m)^.*<prop\d+\s+id="20057"[^\r\n]*', text)
        if anchor is None:
            raise RuntimeError("purple crystal tooltip anchor is missing")
        index = max(map(int, re.findall(r'<prop(\d+)\s+id=', text))) + 1
        nl = "\r\n" if "\r\n" in text else "\n"
        row = f'<prop{index} id="20065" name="{NAME}" description="{DESCRIPTION}"></prop{index}>'
        text = text[:anchor.end()] + nl + row + text[anchor.end():]
    prepared_desc = text.encode("gbk")
    if check and prepared_desc != old_desc:
        raise RuntimeError("activity crystal tooltip is incomplete or stale")
    changed = reviewed_item_registry.sync(registry, root, {ITEM_ID: ENTRY},
        {ITEM_ID: ("forge", 8, NAME, LEGACY_DESCRIPTION, "", 0)},
        forbidden_commodity_ids=(120065,), check=check)
    if not check and prepared_desc != old_desc:
        desc.write_bytes(prepared_desc)
        changed = True
    return changed
