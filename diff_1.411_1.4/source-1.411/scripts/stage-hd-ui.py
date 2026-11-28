"""Stage reviewed HD planes into a newly built client, preserving native geometry.

Only original DIMG files, the pinned index and its content-addressed pixel files
are inputs. Executables, scripts, account files and network settings are never
copied from the asset distribution. All inputs are checked before staging.
"""
import argparse
import configparser
from retired_login_art import is_retired, check_absent
from collections import defaultdict
import hashlib
import importlib.util
import json
from pathlib import Path, PurePosixPath
import shutil
import struct
import zlib


GFX_SHA256 = 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'

# Golden Armor v1.4 art, converted by build-native-login-assets.py.
# These native placeholders use the paired current BGRA planes. The historical
# HD atlas must neither replace them nor authorize arbitrary native changes.
NATIVE_UI_OVERRIDES = {
    'object/ui/login/qqt_native_background.img': '0b332c866630d5b8610b70afb70801ec6815074a00960365ceb0339b6b785a9a',
    'object/ui/login/qqt_native_brand.img': '62192f88750f6dbe93f7e8dbef0a9a501d290678c9b0e5f9890da7d4224067e3',
}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def beneath(root, relative):
    path = PurePosixPath(relative)
    if path.is_absolute() or '..' in path.parts or '\\' in relative or ':' in relative:
        raise ValueError('Unsafe HD resource path: ' + relative)
    target = (root / relative).resolve()
    if not target.is_relative_to(root.resolve()):
        raise ValueError('HD resource path escapes its root: ' + relative)
    return target


def native_frames(data):
    if len(data) < 40 or data[:8] != b'QQF\x1aDIMG':
        raise ValueError('Invalid DIMG header')
    version, header, count, directions = struct.unpack_from('<4I', data, 8)
    if version not in (0x10000, 0x10001) or header != 24 or not 1 <= directions <= count <= 256 or count % directions:
        raise ValueError('Unsupported DIMG frame table')
    canvas, cursor, frames = list(struct.unpack_from('<4I', data, 24)), 40, []
    for _ in range(count):
        if cursor + 16 > len(data):
            raise ValueError('Truncated DIMG frame')
        marker, x, y, mode = struct.unpack_from('<IiiI', data, cursor)
        cursor += 16
        if not mode:
            frames.append(None)
            continue
        if cursor + 12 > len(data):
            raise ValueError('Truncated DIMG descriptor')
        width, height, stride = struct.unpack_from('<3I', data, cursor)
        cursor += 12
        if not 1 <= width <= 8192 or not 1 <= height <= 8192 or width * height > 16000000:
            raise ValueError('Invalid DIMG dimensions')
        if version == 0x10000 and mode in (1, 2, 3) and stride >= width * 2:
            length = width * height * ((2 if mode & 1 else 0) + (1 if mode & 2 else 0))
        elif version == 0x10001 and mode in (8, 16) and stride:
            length = width * height * (4 if mode == 8 else 3)
        else:
            raise ValueError('Unsupported DIMG pixel descriptor')
        if cursor + length > len(data):
            raise ValueError('Truncated DIMG pixels')
        key = sha(b'QQTHDS01' + struct.pack('<3I', mode, width, height) + data[cursor:cursor + length])
        cursor += length
        frames.append(dict(logical_size=[width, height], native_mode=mode,
                           native_offset=[x, y], source_key=key, marker=marker))
    if cursor != len(data):
        raise ValueError('Trailing DIMG data')
    return canvas, frames


def archive_reader(client):
    data = (client / 'data/object.idx').read_bytes()
    if len(data) < 16:
        raise ValueError('Truncated object index')
    version, count, cursor, size = struct.unpack_from('<4I', data)
    if version != 100 or cursor != 16 or len(data) != cursor + size:
        raise ValueError('Unsupported object index')
    files = {}
    package = client / 'data/object.pkg'
    for _ in range(count):
        length, = struct.unpack_from('<H', data, cursor)
        cursor += 2
        path = data[cursor:cursor + length].decode('ascii').replace('\\', '/').lower()
        cursor += length
        number, start, expanded, compressed = struct.unpack_from('<4I', data, cursor)
        cursor += 16
        if number or start + compressed > package.stat().st_size or path in files:
            raise ValueError('Invalid object archive entry')
        files[path] = start, expanded, compressed
    if cursor != len(data):
        raise ValueError('Trailing object index')

    def read(relative):
        loose = beneath(client, relative)
        if loose.is_file():
            return loose.read_bytes()
        entry = files.get(relative.lower())
        if entry is None:
            raise ValueError('Missing native resource: ' + relative)
        start, expanded, compressed = entry
        with package.open('rb') as stream:
            stream.seek(start)
            raw = zlib.decompress(stream.read(compressed))
        if len(raw) != expanded:
            raise ValueError('Invalid expanded object size: ' + relative)
        return raw

    return read


def validate(asset_root, manifest_path):
    check_absent(asset_root)
    manifest = json.loads(manifest_path.read_text(encoding='utf-8'))
    if any(is_retired(row['resource']) for row in manifest['frames']):
        raise ValueError('Retired login art remains in HD manifest')
    if manifest.get('schema_version') != 1 or manifest.get('patch_type') != 'qqt-dot-hd':
        raise ValueError('Unsupported HD manifest')
    rows = manifest['frames']
    enabled = [row for row in rows if row['hd_file_sha256'] is not None]
    if len(rows) != manifest['reviewed_frames'] or len(enabled) != manifest['hd_frames']:
        raise ValueError('HD coverage differs from manifest')
    if len(rows) - len(enabled) != manifest['retained_frames']:
        raise ValueError('Retained HD coverage differs from manifest')
    if sha((asset_root / 'GFX.dll').read_bytes()) != GFX_SHA256:
        raise ValueError('Unknown source GFX')
    index_path = asset_root / 'res/qqt-hd/index.bin'
    index = index_path.read_bytes()
    if sha(index) != manifest['index_sha256'] or index[:8] != b'QQTHDIM1' or len(index) < 12:
        raise ValueError('HD index checksum/header mismatch')
    count, = struct.unpack_from('<I', index, 8)
    if not 0 < count <= 20000 or count != manifest['index_records'] or len(index) != 12 + count * 80:
        raise ValueError('Invalid HD index size')
    expected = {}
    resources = defaultdict(list)
    identities = set()
    for row in enabled:
        identity = row['resource'], row['frame']
        if identity in identities or not row['resource'].startswith('object/ui/') or not row['resource'].endswith('.img'):
            raise ValueError('Duplicate or unsupported HD frame')
        identities.add(identity)
        resources[row['resource']].append(row)
        value = (*row['logical_size'], *row['physical_size'], row['hd_file_sha256'])
        previous = expected.setdefault(row['source_key'], value)
        if value != previous:
            raise ValueError('Conflicting HD source aliases')
    checked, files = {}, {}
    for offset in range(12, len(index), 80):
        source = index[offset:offset + 32].hex()
        dimensions = struct.unpack_from('<4I', index, offset + 32)
        pixel_sha = index[offset + 48:offset + 80].hex()
        if source in checked or expected.get(source) != (*dimensions, pixel_sha):
            raise ValueError('HD index differs from reviewed frame mapping')
        lw, lh, width, height = dimensions
        if min(dimensions) <= 0 or max(dimensions) > 8192 or (width, height) != (lw * 2, lh * 2):
            raise ValueError('Invalid HD plane dimensions')
        relative = 'res/qqt-hd/pixels/' + pixel_sha + '.bin'
        path = beneath(asset_root, relative)
        blob = path.read_bytes()
        if len(blob) != 16 + width * height * 4 or blob[:8] != b'QTHDPIX1' or sha(blob) != pixel_sha:
            raise ValueError('HD pixel checksum/size mismatch: ' + pixel_sha)
        if struct.unpack_from('<2I', blob, 8) != (width, height):
            raise ValueError('HD pixel dimensions mismatch')
        checked[source] = dimensions
        files[relative] = pixel_sha
    if set(checked) != set(expected):
        raise ValueError('Missing reviewed HD source keys')
    for relative, frames in resources.items():
        path = beneath(asset_root, relative)
        raw = path.read_bytes()
        canvas, native = native_frames(raw)
        for row in frames:
            number = row['frame']
            if not 0 <= number < len(native) or native[number] is None or canvas != row['canvas']:
                raise ValueError('HD source frame/canvas mismatch: ' + relative)
            for key in ('logical_size', 'native_mode', 'native_offset', 'source_key'):
                if native[number][key] != row[key]:
                    raise ValueError('HD source geometry/pixels mismatch: ' + relative)
        files[relative] = sha(raw)
    files['res/qqt-hd/index.bin'] = sha(index)
    return manifest, files


def configure_hd(path, default_filter_on):
    config = configparser.ConfigParser(interpolation=None)
    config.optionxform = str
    config.read(path, encoding='ascii')
    if not config.has_section('HDUI'):
        config.add_section('HDUI')
    config.set('HDUI', 'enabled', '1')
    if default_filter_on:
        if not config.has_section('Renderer'):
            config.add_section('Renderer')
        if not any(key.lower() == 'hdenabled' for key in config['Renderer']):
            config.set('Renderer', 'hdEnabled', '1')
    with path.open('w',encoding='ascii') as stream:
        config.write(stream,space_around_delimiters=False)


def stage(asset_root, client_root, manifest_path, report_path, default_filter_on=False):
    asset_root, client_root = asset_root.resolve(strict=True), client_root.resolve(strict=True)
    if asset_root.is_relative_to(client_root) or client_root.is_relative_to(asset_root):
        raise ValueError('Keep the fresh release separate from HD asset inputs')
    manifest, files = validate(asset_root, manifest_path)
    if sha((client_root / 'GFX.dll').read_bytes()) != GFX_SHA256:
        raise ValueError('Unknown target GFX')
    read = archive_reader(client_root)
    overrides = {}
    for relative, digest in files.items():
        if not relative.startswith('object/'):
            continue
        actual = read(relative)
        if relative in NATIVE_UI_OVERRIDES:
            if sha(actual) != NATIVE_UI_OVERRIDES[relative]:
                raise ValueError('Unapproved generated login resource: ' + relative)
            original_canvas, original_frames = native_frames(beneath(asset_root, relative).read_bytes())
            canvas, frames = native_frames(actual)
            geometry = lambda rows: [None if row is None else
                tuple(row[key] for key in ('logical_size', 'native_mode', 'native_offset')) for row in rows]
            if canvas != original_canvas or geometry(frames) != geometry(original_frames):
                raise ValueError('Generated login geometry differs: ' + relative)
            overrides[relative] = sha(actual)
        elif sha(actual) != digest:
            raise ValueError('Fresh client native resource differs from reviewed original: ' + relative)
    for relative, digest in files.items():
        if relative in overrides:
            continue
        source, target = beneath(asset_root, relative), beneath(client_root, relative)
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, target)
        if sha(target.read_bytes()) != digest:
            raise ValueError('HD resource changed while staging: ' + relative)
    configure_hd(client_root / 'config/HDUI.ini', default_filter_on)
    # Original input validation remains strict. Apply the reviewed visual
    # cleanup only after copying those inputs into the fresh staging tree.
    lobby_cleanup = None
    if 'object/ui/bg/bg_selRoom.img' in files:
        spec = importlib.util.spec_from_file_location('lobby_billboard_cleanup',
                    Path(__file__).with_name('clean-lobby-billboard.py'))
        cleaner = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cleaner)
        lobby_cleanup = cleaner.stage(client_root)
        files.update(lobby_cleanup['files'])
        retired = lobby_cleanup.get('removed_unreferenced_staging_pixel')
        if retired:
            files.pop(retired, None)
    report = dict(schema_version=1, reviewed_frames=manifest['reviewed_frames'], hd_frames=manifest['hd_frames'],
                  index_records=lobby_cleanup['index_records_after'] if lobby_cleanup else manifest['index_records'],
                  source_index_records=manifest['index_records'], retained_frames=manifest['retained_frames'],
                  original_resource_files=sum(name.startswith('object/') for name in files),
                  manifest_sha256=sha(manifest_path.read_bytes()), index_sha256=files['res/qqt-hd/index.bin'],
                  source_index_sha256=manifest['index_sha256'],
                  renderer_sha256=sha((client_root / 'd3d8.dll').read_bytes()),
                  full_gameplay_acceptance=False, logical_geometry_preserved=True,
                  native_ui_overrides=overrides, lobby_billboard_cleanup=lobby_cleanup,
                  files=dict(files, **overrides))
    report_path.parent.mkdir(parents=True, exist_ok=True)
    report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    return {key: value for key, value in report.items() if key != 'files'}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--asset-root', type=Path, required=True)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--manifest', type=Path, required=True)
    parser.add_argument('--report', type=Path, required=True)
    parser.add_argument('--default-filter-on', action='store_true')
    args = parser.parse_args()
    print(json.dumps(stage(args.asset_root, args.client_root, args.manifest, args.report,
                           args.default_filter_on), ensure_ascii=False))
