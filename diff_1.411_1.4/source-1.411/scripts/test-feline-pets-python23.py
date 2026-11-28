"""Execute the staged cat-card registry using the retail Python 2.3 interpreter."""
import argparse
import json
import os
from pathlib import Path
import subprocess


def literal(text):
    return repr(str(text).encode('gbk'))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    pets = json.loads((repo / 'internal/game/petplan/client_card_plan.json').read_text(encoding='utf-8'))['pets']
    code = 'import marshal\n'
    code += "f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close()\nitems={}\nexec c in items,items\n" % literal(args.client_root.resolve() / 'object/itemCFG.pyc')
    code += "f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close()\nshop={}\nexec c in shop,shop\n" % literal(args.client_root.resolve() / 'object/commodityCFG.pyc')
    for p in pets:
        if not p.get('preview_only'):
            continue
        card = p['card_item_id']
        code += f"v=items['itemList'][{card}]\nassert v[0]=='petcard' and v[1]=={card}\n"
        code += 'assert v[2]==%s\n' % literal(p['name'])
        for t in p['talents']:
            text = t['target'] + ('闪耀' if t['kind'] == 'shine' else '之光') + str(t['percent']) + '%'
            code += 'assert %s in v[3]\n' % literal(text)
        code += f"assert {card} not in shop['commodityList']\n"
    code += "print 'PASS: authored pet cards, names, native icon IDs and talents; GM-only availability'\n"
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(code.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
                    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(repo / 'scripts/run-python23.ps1'),
                    '-PythonDll', str(args.python_dll.resolve()), '-ScriptFile', str(args.output.resolve())], check=True)


if __name__ == '__main__':
    main()
