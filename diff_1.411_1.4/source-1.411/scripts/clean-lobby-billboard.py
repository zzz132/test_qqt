"""Stage removal of the unused painted lobby billboard, retaining native geometry.

The gray bar and suns are pixels in bg_selRoom, independent of chat/bugle
widgets. Reflect its adjacent existing blue texture only inside that rectangle.
Support both the native frame and its current 2x sidecar without downgrading
other HD resources or replacing the installed mixed HD index wholesale.
"""
from pathlib import Path
import argparse
import hashlib
import json
import struct

RESOURCE = 'object/ui/bg/bg_selRoom.img'
INDEX = 'res/qqt-hd/index.bin'
RECT = (324, 38, 798, 68)
OLD_NATIVE = 'ab2f562e08a4957f1b1eb0a734dcd6b6e9744e10c9d6ba59b6d72ca3161dd99e'
NEW_NATIVE = 'fd8ec1f6dfb6ace71c2ff0bf248c53a3639e5d37651ca9d43a58707189f22afb'
OLD_KEY = '8a820adb7f284fe423366777649cf36a9523ba29555de7421c8141bff48a5985'
NEW_KEY = 'c60566c3e3faa2b70812e9abbbac9c68f1cdef4210e2e8817d11e9886416884c'
OLD_HD = 'd847a8000796f1054627ee544108c7edb6797a7e301a7c4bb3b99a97fbc40399'
NEW_HD = 'c7fc0a7089f1449872cda0ba8e0f4b3aca8a7d8ce1437249c214e1a91b088296'


def sha(data):
    return hashlib.sha256(data).hexdigest()


def reflect_blue(data, offset, width, height, scale):
    if len(data) != offset + width * height * 4:
        raise ValueError('Unexpected lobby pixel extent')
    result = bytearray(data)
    left, top, right, bottom = (value * scale for value in RECT)
    first, last = 16 * scale, left - 1
    span = last - first + 1
    for y in range(top, bottom):
        for x in range(left, right):
            phase = (x - left) % (2 * span)
            source_x = last - phase if phase < span else first + phase - span
            dest = offset + (y * width + x) * 4
            source = offset + (y * width + source_x) * 4
            result[dest:dest + 4] = data[source:source + 4]
    return bytes(result)


def plan(client):
    client = Path(client)
    native = (client / RESOURCE).read_bytes()
    if sha(native) not in (OLD_NATIVE, NEW_NATIVE):
        raise ValueError('Unknown local lobby background; preserve it for review')
    changed_native = reflect_blue(native, 68, 800, 600, 1)
    if sha(changed_native) != NEW_NATIVE or native[:68] != changed_native[:68]:
        raise ValueError('Lobby native recipe/geometry mismatch')
    index = (client / INDEX).read_bytes()
    if index[:8] != b'QQTHDIM1' or len(index) < 12:
        raise ValueError('Invalid HD index')
    count, = struct.unpack_from('<I', index, 8)
    if not 0 < count < 20000 or len(index) != 12 + count * 80:
        raise ValueError('Invalid HD record count/extent')
    rows = {index[i:i + 32]: index[i:i + 80] for i in range(12, len(index), 80)}
    if len(rows) != count or bytes.fromhex(OLD_KEY) not in rows:
        raise ValueError('Missing/duplicate original lobby HD mapping')
    original = rows[bytes.fromhex(OLD_KEY)]
    if struct.unpack_from('<4I', original, 32) != (800, 600, 1600, 1200):
        raise ValueError('Lobby HD geometry differs')
    pixel_sha = original[48:].hex()
    if pixel_sha not in (OLD_HD, NEW_HD):
        raise ValueError('Unknown local HD lobby artwork; preserve it for review')
    hd = (client / 'res/qqt-hd/pixels' / (pixel_sha + '.bin')).read_bytes()
    if sha(hd) != pixel_sha or hd[:16] != b'QTHDPIX1' + struct.pack('<2I', 1600, 1200):
        raise ValueError('Lobby HD identity/header mismatch')
    changed_hd = reflect_blue(hd, 16, 1600, 1200, 2)
    if sha(changed_hd) != NEW_HD:
        raise ValueError('Lobby HD recipe mismatch')
    key = hashlib.sha256(b'QQTHDS01' + struct.pack('<3I', 8, 800, 600) + changed_native[68:]).digest()
    if key.hex() != NEW_KEY:
        raise ValueError('Cleaned native upload key differs')
    new_row = key + original[32:48] + bytes.fromhex(NEW_HD)
    if key in rows and rows[key] != new_row:
        raise ValueError('Conflicting new lobby HD mapping')
    # Keep the original key for archive fallback and add the loose-file key.
    # Both map to the same cleaned HD plane; all other rows remain exact.
    rows[bytes.fromhex(OLD_KEY)] = original[:48] + bytes.fromhex(NEW_HD)
    rows[key] = new_row
    changed_index = b'QQTHDIM1' + struct.pack('<I', len(rows)) + b''.join(rows[k] for k in sorted(rows))
    relative_hd = 'res/qqt-hd/pixels/' + NEW_HD + '.bin'
    files = {RESOURCE: changed_native, INDEX: changed_index, relative_hd: changed_hd}
    report = {'changed_rect_native': list(RECT), 'native_before_sha256': sha(native),
              'native_after_sha256': NEW_NATIVE, 'hd_before_sha256': pixel_sha, 'hd_after_sha256': NEW_HD,
              'index_before_sha256': sha(index), 'index_after_sha256': sha(changed_index),
              'index_records_before': count, 'index_records_after': len(rows),
              'old_source_key': OLD_KEY, 'new_source_key': key.hex(),
              'other_index_rows_preserved': True, 'native_headers_and_hd_dimensions_preserved': True,
              'only_existing_blue_texture_used': True, 'chat_and_bugle_callbacks_changed': False,
              'files': {path: sha(data) for path, data in files.items()}}
    return files, report


def stage(client):
    """Called only for a fresh release staging tree after original HD checks."""
    files, report = plan(client)
    for path, data in files.items():
        target = Path(client) / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        if sha(target.read_bytes()) != report['files'][path]:
            raise ValueError('Lobby cleanup staging readback mismatch')
    old_pixel = 'res/qqt-hd/pixels/' + OLD_HD + '.bin'
    index = files[INDEX]
    if all(index[i + 48:i + 80].hex() != OLD_HD for i in range(12, len(index), 80)):
        old = Path(client) / old_pixel
        if old.is_file():
            if sha(old.read_bytes()) != OLD_HD:
                raise ValueError('Unknown unreferenced staging pixel')
            old.unlink()  # Fresh staging only; original input/installed art stay preserved.
            report['removed_unreferenced_staging_pixel'] = old_pixel
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    source, output = args.client_root.resolve(strict=True), args.output.resolve()
    if source == output or source in output.parents or output in source.parents or output.exists():
        raise ValueError('Use a new output outside the input client')
    files, report = plan(source)
    for path, data in files.items():
        target = output / 'payload' / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
    (output / 'report.json').write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(report, ensure_ascii=False))


if __name__ == '__main__':
    main()
