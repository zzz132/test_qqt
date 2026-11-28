"""Remove reviewed shop equipment reward text from source and Python 2.3 tables."""
import json
import re
from pathlib import Path

PLAN = Path(__file__).resolve().parents[1] / 'internal/game/itemeffect/cosmetic_equipment.json'
ITEMS = {row['item_id']: row for row in json.loads(PLAN.read_text(encoding='utf8'))}
RESOURCES = {(row['category'], row['resource_id']): row for row in ITEMS.values()}
BONUS_SUFFIX = re.compile(r'[\[［](?:积分|经验|勇气|声望)(?:/(?:积分|经验|勇气|声望))*[\]］]?')
BUNDLE_SUFFIX = re.compile(r'[\[［（(]\d+(?:天|日|月|年|个)[\]］）)]?')


def cosmetic_text(item_id):
    row = ITEMS[item_id]
    return row['name'], row['description']


def normalize(value):
    return tuple(v.decode('gbk') if isinstance(v, bytes) else v for v in value)


def desired_rows(table, dictionary):
    wanted = {}
    for key, value in table.items():
        row = ITEMS.get(key) if dictionary == 'itemList' else RESOURCES.get(value[:2])
        if row is None:
            continue
        if value[:2] != (row['category'], row['resource_id']):
            raise RuntimeError(f'cosmetic equipment {key} has a different resource')
        variants = [(r['name'], r['description']) for r in row['legacy_text']]
        variants.append((row['name'], row['description']))
        # Alternate duration and quantity offers retain their own bundle suffix.
        clean_name = BONUS_SUFFIX.sub('', value[2])
        suffix = clean_name[len(row['name']):] if clean_name.startswith(row['name']) else None
        alias = dictionary == 'commodityList' and suffix is not None and BUNDLE_SUFFIX.fullmatch(suffix)
        if (value[2:4] not in variants and
                not (alias and value[3] in {description for _, description in variants})):
            raise RuntimeError(f'cosmetic equipment {key} has unreviewed text')
        wanted[key] = value[:2] + (clean_name, row['description']) + value[4:]
    return wanted


def sync(registry, root, check=False):
    prepared = []
    for stem, dictionary in (('itemCFG', 'itemList'), ('commodityCFG', 'commodityList')):
        source = root / 'object' / (stem + '.py')
        original = source.read_bytes()
        rows = registry.read_source_dictionary(source, dictionary, source_bytes=original)
        pyc = source.with_suffix('.pyc')
        bytecode = pyc.read_bytes()
        before = registry.read_python23_data(pyc)
        compiled = {key: normalize(value) for key, value in before[dictionary].items()}
        desired_source = desired_rows(rows, dictionary)
        desired_compiled = desired_rows(compiled, dictionary)
        if desired_source.keys() != desired_compiled.keys():
            raise RuntimeError(f'{dictionary} cosmetic identities differ between source and bytecode')
        changed_source = {key: row for key, row in desired_source.items() if row != rows[key]}
        changed_compiled = {key: row for key, row in desired_compiled.items() if row != compiled[key]}
        if not changed_source and not changed_compiled:
            continue
        if check:
            raise RuntimeError(f'{dictionary} still contains reviewed equipment reward text')

        def replace(match):
            key = int(match.group('item_id'))
            if key not in changed_source:
                return match.group(0)
            return f"{match.group('indent')}{key}:{changed_source[key]!r}{match.group('comma')}{match.group('trailing')}{match.group('carriage')}"

        output = registry.SOURCE_ENTRY_PATTERN.sub(replace, original.decode('gbk')).encode('gbk')
        if registry.read_source_dictionary(source, dictionary, source_bytes=output) != {**rows, **desired_source}:
            raise RuntimeError(f'{dictionary} cosmetic migration changed unrelated source rows')
        encoded = {key: tuple(v.encode('gbk') if isinstance(v, str) else v for v in row)
                   for key, row in changed_compiled.items()}
        prepared.append((source, original, output, pyc, bytecode, dictionary, before, encoded))

    for source, original, output, pyc, bytecode, dictionary, before, encoded in prepared:
        if encoded:
            registry.rewrite_final_dictionary_rows(pyc, dictionary, before, encoded, bytecode, (source, original))
        if source.read_bytes() != original:
            raise RuntimeError(f'{dictionary} source changed during cosmetic migration')
        if output != original:
            source.write_bytes(output)
    return bool(prepared)
