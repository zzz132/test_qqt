"""Replay saved probe directories against the current verdict rules.

Read-only: it parses existing audit `result.json` files and reports what the
strict evidence rules would say, without creating a desktop, device or window.
Use it to see which historical directories still qualify as pixel evidence.
"""
from __future__ import annotations

import argparse
import glob
import json
import os
from pathlib import Path
import sys

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import outer_probe_evidence as evidence  # noqa: E402

TASK = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--task', type=Path, default=TASK)
    parser.add_argument('--pattern', default='audit/renderer-explore-exact-*-probe*/result.json')
    args = parser.parse_args()
    paths = sorted(glob.glob(str(args.task / args.pattern)))
    rows = []
    for path in paths:
        try:
            data = json.loads(Path(path).read_text(encoding='utf-8'))
        except Exception as error:
            rows.append({'directory': os.path.basename(os.path.dirname(path)),
                         'read_error': '%s: %s' % (type(error).__name__, error)})
            continue
        verdicts = evidence.evaluate(data.get('probe'), data.get('child'))
        failed = [row['check'] for row in verdicts if not row['passed']]
        rows.append({'directory': os.path.basename(os.path.dirname(path)),
                     'recorded_ok': data.get('ok'),
                     'recorded_created_utc': data.get('created_utc'),
                     'strict_ok': not failed, 'failed_checks': failed})
    for row in rows:
        print(json.dumps(row, ensure_ascii=False, sort_keys=True))
    strict = [row for row in rows if row.get('strict_ok') is True]
    print('REPLAY ' + json.dumps({'directories': len(rows), 'strict_ok': len(strict),
                                  'strict_ok_names': [row['directory'] for row in strict]},
                                 ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
