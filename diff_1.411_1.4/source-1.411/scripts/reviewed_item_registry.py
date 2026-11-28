"""Synchronize reviewed item rows, accepting only explicitly known old text.

Resource ownership and commodity exclusions are checked in both source and
Python 2.3 tables before writes. Unrelated rows and module bindings survive.
"""


def sync(registry, root, wanted, legacy=None, forbidden_commodity_ids=(), check=False,
         legacy_variants=(), storefront=(), retired_storefront=()):
    legacy = legacy or {}
    resources = {value[:2] for value in wanted.values()}
    source = root/'object/itemCFG.py'
    pyc = source.with_suffix('.pyc')
    original = source.read_bytes()
    rows = registry.read_source_dictionary(source, 'itemList')
    before = registry.read_python23_data(pyc)
    normalize = lambda row: tuple(v.decode('gbk') if isinstance(v, bytes) else v for v in row)
    compiled = {key: normalize(value) for key, value in before['itemList'].items()}
    for table in (rows, compiled):
        for key, value in table.items():
            if key in wanted:
                if (value != wanted[key] and value != legacy.get(key)
                        and not any(value == variant.get(key) for variant in legacy_variants)):
                    raise RuntimeError(f'item {key} has an unreviewed definition')
            elif value[:2] in resources:
                raise RuntimeError(f'resource is already assigned to item {key}')
    commodity = root/'object/commodityCFG.py'
    commodity_original = commodity.read_bytes()
    commodity_rows = registry.read_source_dictionary(commodity, 'commodityList', source_bytes=commodity_original)
    commodity_pyc = commodity.with_suffix('.pyc')
    commodity_before = registry.read_python23_data(commodity_pyc)
    compiled_commodities = {key: normalize(value) for key, value in commodity_before['commodityList'].items()}
    offers = {key: wanted[key][:4] for key in storefront}
    retired = {key: wanted[key][:4] for key in retired_storefront}
    known_offers = dict(offers)
    known_offers.update(retired)
    forbidden = set(wanted) | set(forbidden_commodity_ids)
    for table in (commodity_rows, compiled_commodities):
        for key, value in table.items():
            if key in known_offers and value[:2] == known_offers[key][:2]:
                if value == known_offers[key] or any(
                    key in variant and value == variant[key][:4]
                    for variant in (legacy, *legacy_variants)
                ):
                    continue
            if key in forbidden or value[:2] in resources:
                raise RuntimeError(f'reward-only item appears in commodity registry: {key}')
    item_update = prepare_update(registry, source, 'itemList', original, rows, before, compiled, wanted, check)
    offer_update = prepare_update(registry, commodity, 'commodityList', commodity_original,
                                  commodity_rows, commodity_before, compiled_commodities, offers, check,
                                  remove_ids=tuple(retired))
    for update in (item_update, offer_update):
        if update is not None:
            update()
    return item_update is not None or offer_update is not None


def prepare_update(registry, source, dictionary, original, rows, before, compiled, wanted, check, remove_ids=()):
    changed_source = {key: value for key, value in wanted.items() if rows.get(key) != value}
    changed_pyc = {key: value for key, value in wanted.items() if compiled.get(key) != value}
    remove_source = set(remove_ids) & set(rows)
    remove_pyc = set(remove_ids) & set(compiled)
    if not changed_source and not changed_pyc and not remove_source and not remove_pyc:
        return None
    if check:
        raise RuntimeError(f'reviewed {dictionary} is stale: source={list(changed_source)}, bytecode={list(changed_pyc)}, retired={sorted(remove_source | remove_pyc)}')
    prepared = original
    if changed_source or remove_source:
        def replace(match):
            key = int(match.group('item_id'))
            if key in remove_source:
                return ''
            if key not in changed_source:
                return match.group(0)
            return f"{match.group('indent')}{key}:{changed_source[key]!r}{match.group('comma')}{match.group('trailing')}{match.group('carriage')}"
        text = registry.SOURCE_ENTRY_PATTERN.sub(replace, original.decode('gbk'))
        missing = {key: value for key, value in changed_source.items() if key not in rows}
        if missing:
            close = text.rfind('}')
            if close < 0 or text[close+1:].strip():
                raise RuntimeError('unsupported item registry suffix')
            line = text.rfind('\n', 0, close)+1
            nl = '\r\n' if '\r\n' in text else '\n'
            text = text[:line]+''.join(f'\t\t{key}:{value!r},{nl}' for key, value in missing.items())+text[line:]
        prepared = text.encode('gbk')
        expected = {**rows, **wanted}
        for key in remove_source:
            del expected[key]
        if registry.read_source_dictionary(source, dictionary, source_bytes=prepared) != expected:
            raise RuntimeError('prepared registry changes unrelated source rows')
    pyc = source.with_suffix('.pyc')
    pyc_original = pyc.read_bytes()
    encoded = {key: tuple(v.encode('gbk') if isinstance(v, str) else v for v in value) for key, value in changed_pyc.items()}

    def apply():
        if encoded or remove_pyc:
            registry.rewrite_final_dictionary_rows(pyc, dictionary, before, encoded, pyc_original, (source, original), remove_ids=remove_pyc)
        if source.read_bytes() != original:
            raise RuntimeError(f'{dictionary} source changed during synchronization')
        if prepared != original:
            source.write_bytes(prepared)

    return apply
