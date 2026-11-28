"""Register reviewed authored items and their explicitly approved offers."""
import json
from pathlib import Path
import reviewed_item_registry

PLAN = Path(__file__).resolve().parents[1]/'internal/game/authoreditems/catalog.json'
LEGACY = PLAN.with_name('legacy-text.json')
PREVIOUS = PLAN.with_name('previous-text.json')
STOREFRONT_PREVIOUS = PLAN.with_name('storefront-previous-text.json')
STOREFRONT_BONUS_TEXT = PLAN.with_name('storefront-bonus-text.json')


def definition(row):
    return (row['category'],row['resource_id'],row['name'],row['description'],'',0)


def rows(path):
    result = {}
    for row in json.loads(path.read_text(encoding='utf8')):
        if row['item_id'] in result:
            raise RuntimeError(f"duplicate authored item {row['item_id']} in {path.name}")
        result[row['item_id']] = definition(row)
    return result


def previous_variants():
    # A single item may have several shipped descriptions. Keep each exact
    # record rather than collapsing this history into one value per item ID.
    return tuple({row['item_id']: definition(row)}
                 for row in json.loads(PREVIOUS.read_text(encoding='utf8')))


def sync(registry, root, check=False):
    items = json.loads(PLAN.read_text(encoding='utf8'))
    storefront = [row['item_id'] for row in items if row.get('storefront')]
    retired = [row['item_id'] for row in items
               if row.get('reference_text') and not row.get('storefront')]
    return reviewed_item_registry.sync(registry, root, rows(PLAN), rows(LEGACY),
                                       check=check, legacy_variants=(*previous_variants(), rows(STOREFRONT_PREVIOUS),
                                                                    rows(STOREFRONT_BONUS_TEXT)),
                                       storefront=storefront,
                                       retired_storefront=tuple(retired)+tuple(range(32990,33000))+(34000,34001)+tuple(range(34008,34014)))
