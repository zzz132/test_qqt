"""Build a one-resource, reversible shop currency patch from verified inputs."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import importlib.util

from currency_atlas import (GAMEUI_SHA256, MONEY_ATLAS, MONEY_HD_SHA256,
                            MONEY_ORIGINAL_SHA256, original_money_atlas)


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify_shop_metrics(path, pytools):
    sys.path.insert(0, str(pytools))
    from xdis.load import load_module
    from xdis.bytecode import Bytecode
    from xdis.op_imports import get_opcode_module
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3):
        raise ValueError('Expected the original Python 2.3 shop module')
    matches = []

    def walk(item):
        if item.co_name == 'sugarMoney':
            matches.append(item)
        for child in item.co_consts:
            if hasattr(child, 'co_code'):
                walk(child)

    walk(code)
    if len(matches) != 1:
        raise ValueError('Expected exactly one original sugarMoney widget')
    instructions = list(Bytecode(matches[0], get_opcode_module((2, 3))))
    assignments = {following.argval: current.argval
                   for current, following in zip(instructions, instructions[1:])
                   if current.opname == 'LOAD_CONST' and following.opname == 'STORE_NAME'}
    expected = dict(type='NUMLABEL', bkimage=MONEY_ATLAS, textwidth=9, textheight=13)
    if any(assignments.get(key) != value for key, value in expected.items()):
        raise ValueError('Shop widget differs from the verified 9x13 currency label')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--original', type=Path, required=True)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    args = parser.parse_args()
    repo = Path(__file__).resolve().parent.parent
    client = args.client_root.resolve(strict=True)
    data = original_money_atlas(args.original)
    if sha(client / 'gameUI.dll') != GAMEUI_SHA256:
        raise ValueError('Native UI module differs from the verified baseline')
    shop = client / 'res/uiRes/uiShop.pyc'
    verify_shop_metrics(shop, repo / 'build-assets/pytools')
    if (client / MONEY_ATLAS).is_file():
        before = sha(client / MONEY_ATLAS)
    else:
        spec = importlib.util.spec_from_file_location('stage_currency', repo / 'scripts/stage-currency-atlas.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        before = hashlib.sha256(module.archive_atlas(client)).hexdigest()
    if before not in (MONEY_HD_SHA256, MONEY_ORIGINAL_SHA256):
        raise ValueError('Client currency artwork is not a recognized original or HD atlas')
    if args.out.exists() and any(args.out.iterdir()):
        raise ValueError('Choose a new or empty package directory')
    target = args.out / 'payload' / MONEY_ATLAS
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(data)
    revision = subprocess.check_output(['git', '-C', str(repo), 'rev-parse', 'HEAD'], text=True).strip()
    manifest = dict(schema_version=1, resource=MONEY_ATLAS, sha256=MONEY_ORIGINAL_SHA256,
                    previous_sha256=MONEY_HD_SHA256, gameui_sha256=GAMEUI_SHA256,
                    ui_shop_sha256=sha(shop), source_revision=revision,
                    cell_width=9, cell_height=13, original_canvas=[135, 13], hd_canvas=[203, 20])
    (args.out / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')
    shutil.copy2(repo / 'scripts/install-currency-display-fix.ps1', args.out / 'install.ps1')
    print(json.dumps(dict(bytes=len(data), sha256=MONEY_ORIGINAL_SHA256, output=str(args.out))))


if __name__ == '__main__':
    main()
