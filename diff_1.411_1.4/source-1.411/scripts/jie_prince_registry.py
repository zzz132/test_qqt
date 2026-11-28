"""Register Golden Armor tickets and their reviewed storefront offers."""
import hashlib
from pathlib import Path

import reviewed_item_registry


LEGACY_ENTRIES = {
    990: ('platform', 90, '黄金甲入场券', '黄金甲外城的入场券。挑战杰王子时，每名参战玩家消耗一张。', '', 0),
    991: ('platform', 91, '将军令', '击败黄金甲外城的杰王子后掉落。每名玩家在同一局最多拾取一枚。', '', 0),
}
PRE_INNER_ENTRIES = {
    990: ('platform', 90, '黄金甲入场券', '绘有黄金战甲的神秘战帖，勇者凭此叩开王城大门。持有它可进入黄金甲外城挑战杰王子，全员须持有，每人每次入场消耗1张。', '', 0),
    991: ('platform', 91, '将军令', '号令三军的将军信物，击败黄金甲外城的杰王子后可获得，是进入黄金甲内城的凭证。内城暂未开放，请妥善保管。', '', 0),
}
ENTRIES = dict(PRE_INNER_ENTRIES)
ENTRIES[991] = ('platform', 91, '将军令', '号令三军的将军信物，击败黄金甲外城的杰王子后可获得。进入黄金甲内城挑战金色杰王子战士时，全员须持有，每人每次入场消耗1枚。', '', 0)
# Accept only the two original placeholder icons when upgrading an existing
# patched client. Unknown resource ownership still fails before any writes.
LEGACY_ICON_SHA256 = {
    90: 'ab99731f321fdc2b0589061d0f4e85c49cc8a1e063486c9f64f897bb335566c8',
    91: '8de8ed6ea11d87615afee7d2f5b385c6077728ebd47f33dda04b38201da7410f',
}
ICON_DIR = Path('res/uiRes/icon/platform')
ASSETS = Path(__file__).resolve().parents[1] / 'assets/jie-prince-boss'


def sync(registry, root, check=False):
    missing = []
    for _, resource, *_ in ENTRIES.values():
        relative = ICON_DIR / f'platform{resource}.img'
        icon = (ASSETS / relative).read_bytes()
        target = root / relative
        if target.is_file():
            old = target.read_bytes()
            if old != icon:
                if hashlib.sha256(old).hexdigest() != LEGACY_ICON_SHA256[resource]:
                    raise RuntimeError(f'Golden Armor icon conflicts with existing resource: {target}')
                if check:
                    raise RuntimeError(f'Golden Armor icon is stale: {target}')
                missing.append((target, icon))
        elif check:
            raise RuntimeError(f'Golden Armor icon is missing: {target}')
        else:
            missing.append((target, icon))
    # Both map entrance tickets are reviewed one-piece shop offers.
    changed = reviewed_item_registry.sync(registry, root, ENTRIES, LEGACY_ENTRIES,
                                          check=check, storefront=(990, 991),
                                          legacy_variants=(PRE_INNER_ENTRIES,))
    for target, icon in missing:
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(icon)
    return changed or bool(missing)
