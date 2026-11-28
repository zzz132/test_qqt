"""Retire SuperBomb offers in copies, retaining all imported item definitions."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT/'scripts'))
import authored_item_registry
import reviewed_item_registry


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    original, output = args.client_root.resolve(), args.output.resolve()
    if original == output or original in output.parents or output in original.parents:
        raise RuntimeError('use a separate test directory')
    output.mkdir(parents=True, exist_ok=False)
    names = ['object/'+stem+suffix for stem in ('itemCFG', 'commodityCFG') for suffix in ('.py', '.pyc')]
    digest = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
    hashes = {name: digest(original/name) for name in names}
    for name in names:
        dest = output/name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(original/name, dest)
    spec = importlib.util.spec_from_file_location('superbomb_registry_test', ROOT/'scripts/patch-python23-item-registry.py')
    registry = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = registry
    spec.loader.exec_module(registry)
    registry.configure_xdis(ROOT/'build-assets/pytools')
    ids = {row['item_id'] for row in json.loads(authored_item_registry.PLAN.read_text(encoding='utf8')) if row.get('reference_text')}
    assert len(ids) == 1082
    wanted = {key: value for key, value in authored_item_registry.rows(authored_item_registry.PLAN).items() if key in ids}
    commodity = output/'object/commodityCFG.pyc'
    before = registry.read_python23_data(commodity)
    sync = lambda check=False: reviewed_item_registry.sync(registry, output, wanted,
        check=check, retired_storefront=ids, legacy_variants=(authored_item_registry.rows(authored_item_registry.STOREFRONT_PREVIOUS),
            authored_item_registry.rows(authored_item_registry.STOREFRONT_BONUS_TEXT)))
    sync()
    after = registry.read_python23_data(commodity)
    expected = dict(before)
    expected['commodityList'] = {key: value for key, value in before['commodityList'].items() if key not in ids}
    assert after == expected
    assert not ids.intersection(registry.read_source_dictionary(output/'object/commodityCFG.py', 'commodityList'))
    item_before = registry.read_python23_data(original/'object/itemCFG.pyc')['itemList']
    item_after = registry.read_python23_data(output/'object/itemCFG.pyc')['itemList']
    assert ids.issubset(item_after)
    assert set(item_before) == set(item_after)
    assert all(item_before[i][:2] == item_after[i][:2] for i in ids)
    assert not sync() and not sync(True)
    # Execute DELETE_SUBSCR in the actual legacy interpreter as well.
    script = output/'native-retirement.py'
    script.write_text("import marshal\nf=open(%r,'rb');f.read(8);c=marshal.load(f);f.close();n={};exec c in n\nassert not [i for i in %r if i in n['commodityList']]\nprint 'PASS: 1082 SuperBomb offers absent in retail Python 2.3'\n" % (str(commodity), sorted(ids)), encoding='ascii', newline='\n')
    subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
        '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT/'scripts/run-python23.ps1'),
        '-PythonDll', str(original/'python23.dll'), '-ScriptFile', str(script)], check=True)
    # Exercise the actual authored build wrapper as well.
    assert not authored_item_registry.sync(registry, output)
    assert not authored_item_registry.sync(registry, output, check=True)
    assert hashes == {name: digest(original/name) for name in names}
    print('PASS: item definitions retained; unrelated bindings preserved; migration idempotent; original untouched')


if __name__ == '__main__':
    main()
