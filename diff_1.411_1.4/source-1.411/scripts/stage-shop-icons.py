"""Install the reviewed icon bytes directly from the source resource ZIPs."""
import argparse
import hashlib
import json
import tempfile
from pathlib import Path, PurePosixPath
from zipfile import ZipFile

ROOT = Path(__file__).resolve().parents[1]
CATALOG = ROOT / 'assets/shop-icon-frame/catalog.json'
CACHE = ROOT / 'build-assets/resource-cache/item-zips'


def source_icons():
    catalog = json.loads(CATALOG.read_text(encoding='utf8'))
    if catalog['schema_version'] != 1:
        raise ValueError('unsupported shop icon catalog')
    result = {}
    for row in catalog['icons']:
        relative = PurePosixPath(row['path'])
        archive = PurePosixPath(row['archive'])
        if (relative.is_absolute() or '..' in relative.parts or
                not row['path'].startswith('res/uiRes/icon/') or relative.suffix != '.img' or
                archive.is_absolute() or '..' in archive.parts or archive.suffix != '.zip'):
            raise ValueError('unsafe shop icon resource path')
        with ZipFile(CACHE / archive) as source:
            data = source.read(row['member'])
        if hashlib.sha256(data).hexdigest() != row['sha256']:
            raise ValueError(f"source shop icon changed: {row['path']}")
        if row['path'] in result:
            raise ValueError(f"duplicate shop icon: {row['path']}")
        result[row['path']] = data
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--source-only', action='store_true')
    args = parser.parse_args()
    files = source_icons()
    if args.source_only:
        print(f'{len(files)} original ZIP icon resources verified')
        return
    if args.client_root is None:
        parser.error('--client-root is required')
    root = args.client_root.resolve(strict=True)
    changed = []
    for relative, data in files.items():
        destination = (root / relative).resolve()
        if not destination.is_relative_to(root):
            raise ValueError('shop icon destination escapes the client')
        if not destination.is_file() or destination.read_bytes() != data:
            changed.append((destination, data))
    if args.check and changed:
        raise ValueError(f'{len(changed)} installed shop icons differ from reviewed resource ZIPs')
    for destination, data in changed:
        destination.parent.mkdir(parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile(dir=destination.parent, prefix='.shop-icon-', suffix='.tmp', delete=False) as temporary:
            temporary.write(data)
        Path(temporary.name).replace(destination)
    print(f'{len(files)} shop icons verified; {len(changed)} installed from original resource ZIPs')


if __name__ == '__main__':
    main()
