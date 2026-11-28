"""Write original-layout model ZIPs and lossless HD/card supplements."""
import hashlib
import json
from pathlib import Path
import re
import zipfile

ROOT = Path(__file__).resolve().parents[1]
DEST = ROOT / 'build-assets/resource-cache/original-pets'

def read_resource(group, name):
    index = json.loads((DEST / 'index.json').read_text('utf-8'))
    row = index[group][name]
    with zipfile.ZipFile(DEST / row['archive']) as z:
        data = z.read(row['entry'])
    if hashlib.sha256(data).hexdigest() != row['sha256']:
        raise ValueError('Original pet resource checksum: ' + name)
    return data

def materialize(group, directory):
    """Isolated test fixtures; the build source remains the ZIP archives."""
    index = json.loads((DEST / 'index.json').read_text('utf-8'))
    for name in index[group]:
        target = directory / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(read_resource(group, name))
    (directory / 'manifest.json').write_bytes((DEST / 'metadata' / (group+'.json')).read_bytes())

def write_group(group, files, manifest):
    index_path = DEST / 'index.json'
    index = json.loads(index_path.read_text('utf-8')) if index_path.exists() else {}
    archives, records = {}, {}
    for name, data in sorted(files.items()):
        match = re.fullmatch(r'object/pet/pet(\d+)_(stand|walk)\.img', name)
        icon = re.fullmatch(r'res/uiRes/icon/pet/pet(\d+)\.img', name)
        if match or icon:
            model = (match or icon).group(1)
            archive, entry = f'pet/pet{model}.zip', f'pet{model}/{Path(name).name}'
        else:
            archive, entry = f'extras/{group}.zip', name
        archives.setdefault(archive, {})[entry] = data
        records[name] = dict(archive=archive, entry=entry, sha256=hashlib.sha256(data).hexdigest())
    for archive, entries in archives.items():
        path = DEST / archive
        path.parent.mkdir(parents=True, exist_ok=True)
        with zipfile.ZipFile(path, 'w', compression=zipfile.ZIP_DEFLATED) as z:
            for entry, data in sorted(entries.items()):
                info = zipfile.ZipInfo(entry, (2026, 10, 19, 0, 0, 0))
                info.compress_type = zipfile.ZIP_DEFLATED
                z.writestr(info, data)
    # The manifest is embedded metadata, not a runtime-editable allowlist.
    metadata = DEST / 'metadata' / (group + '.json')
    metadata.parent.mkdir(parents=True, exist_ok=True)
    manifest.pop('packs', None)
    metadata.write_text(json.dumps(manifest, ensure_ascii=False, indent=2)+'\n', 'utf-8')
    index[group] = records
    index_path.write_text(json.dumps(index, ensure_ascii=False, indent=2)+'\n', 'utf-8')

def write_directory(group, directory):
    manifest = json.loads((directory / 'manifest.json').read_text('utf-8'))
    files = {p: (directory / p).read_bytes() for p in manifest['files']}
    for name, data in files.items():
        if hashlib.sha256(data).hexdigest() != manifest['files'][name]:
            raise ValueError('Source checksum mismatch: ' + name)
    write_group(group, files, manifest)
