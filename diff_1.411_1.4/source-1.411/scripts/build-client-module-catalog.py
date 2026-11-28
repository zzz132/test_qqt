"""Bind the four source-built modules to the release controller at build time.

Only identities captured immediately after compilation may replace these four
catalog rows. Every other required module keeps its reviewed pinned identity.
This generates a Go compiler overlay; the game never trusts a disk catalog.
"""
import argparse
import hashlib
import json
from pathlib import Path

GENERATED = frozenset(('d3d8.dll', 'qqtrender.pyd', 'qqtfeatures.pyd', 'qqt-practice-rules.exe'))
ROOT = Path(__file__).resolve().parents[1]
CATALOG = ROOT / 'internal/clientmodulepolicy/catalog-20261018.json'


def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def bind(client, records, proof):
    if set(proof) != GENERATED:
        raise ValueError('Compilation evidence must contain exactly the four source-built modules')
    result = []
    seen = set()
    for original in records:
        row = dict(original)
        relative = row['path']
        if relative in seen or '\\' in relative or ':' in relative or '..' in Path(relative).parts:
            raise ValueError('Invalid catalog path: ' + relative)
        seen.add(relative)
        path = (client / relative).resolve()
        if not path.is_relative_to(client.resolve()):
            raise ValueError('Catalog path escapes build tree')
        if not path.exists() and row.get('optional_archive'):
            result.append(row)
            continue
        identity = {'size': path.stat().st_size, 'sha256': digest(path)}
        if relative in GENERATED:
            if row.get('optional_archive') or identity != proof[relative]:
                raise ValueError('Compiled module changed after its build: ' + relative)
            row.update(identity)
        elif identity != {'size': row['size'], 'sha256': row['sha256']}:
            raise ValueError('Pinned module changed: ' + relative)
        result.append(row)
    if not GENERATED.issubset(seen):
        raise ValueError('Generated module absent from reviewed catalog')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--compiled-proof', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    proof = json.loads(args.compiled_proof.read_text(encoding='utf-8-sig'))
    records = bind(args.client_root, json.loads(CATALOG.read_text(encoding='utf-8-sig')), proof)
    args.output.mkdir(parents=True, exist_ok=True)
    catalog = (args.output / 'catalog.json').resolve()
    catalog.write_text(json.dumps(records, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    overlay = args.output / 'overlay.json'
    overlay.write_text(json.dumps({'Replace': {str(CATALOG.resolve()): str(catalog)}}, indent=2), encoding='utf-8')
    print(json.dumps({'catalog_rows': len(records), 'source_built_modules': sorted(GENERATED),
                      'catalog_sha256': digest(catalog), 'overlay': str(overlay.resolve())}))


if __name__ == '__main__':
    main()
