"""Install the approved statue frames in the native object index."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import struct
import zlib


ASSETS = Path(__file__).resolve().parents[1] / 'assets/boss-petrification'
CLOTH_IDS = (10901, 11801, 11901, 12001, 12101, 12201, 20001)


def stage(client, check=False):
    index_path = client / 'data/object.idx'
    package_path = client / 'data/object.pkg'
    index = bytearray(index_path.read_bytes())
    package = bytearray(package_path.read_bytes())
    version, count, cursor, size = struct.unpack_from('<4I', index)
    if version != 100 or cursor != 16 or cursor + size != len(index):
        raise ValueError('Unexpected object index header')

    entries = {}
    for slot in range(1, count + 1):
        path_length, = struct.unpack_from('<H', index, cursor)
        name_end = cursor + 2 + path_length
        name = index[cursor + 2:name_end].decode('ascii').replace('/', '\\').lower()
        package_number, start, expanded, length = struct.unpack_from('<4I', index, name_end)
        if package_number or start + length > len(package) or name in entries:
            raise ValueError('Invalid object index entry: ' + name)
        entries[name] = (slot, cursor, name_end, start, expanded, length)
        cursor = name_end + 16
    if cursor != len(index):
        raise ValueError('Trailing object index data')

    changed = False
    report = []
    for cloth in CLOTH_IDS:
        path = f'object/cloth/cloth{cloth}_sit.img'
        name = path.replace('/', '\\')
        payload = (ASSETS / path).read_bytes()
        previous = entries.get(name)
        if previous is None and cloth != 20001:
            raise ValueError('Original statue entry is missing: ' + path)
        if previous is not None:
            slot, row, metadata, start, expanded, length = previous
            current = zlib.decompress(package[start:start + length])
            if len(current) != expanded:
                raise ValueError('Invalid expanded resource size: ' + path)
        else:
            current = None

        if current != payload:
            if check:
                raise ValueError('Statue resource differs: ' + path)
            compressed = zlib.compress(payload)
            start, length = len(package), len(compressed)
            package.extend(compressed)
            if previous is None:
                count += 1
                slot, row = count, len(index)
                encoded_name = name.encode('ascii')
                index.extend(struct.pack('<H', len(encoded_name)) + encoded_name)
                metadata = len(index)
                index.extend(bytes(16))
            struct.pack_into('<4I', index, metadata, 0, start, len(payload), length)
            changed = True

        report.append(dict(resource=path, index_slot=slot, index_offset=row,
                           package_offset=start, compressed_bytes=length,
                           decoded_bytes=len(payload), sha256=hashlib.sha256(payload).hexdigest()))

    if changed:
        struct.pack_into('<4I', index, 0, 100, count, 16, len(index) - 16)
        # Preserve every existing package byte and index position. Write the
        # extended package first so the old index remains readable on retry.
        for path, data in ((package_path, package), (index_path, index)):
            temporary = path.with_suffix(path.suffix + '.petrification.tmp')
            temporary.write_bytes(data)
            os.replace(temporary, path)
    return report


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    rows = stage(args.client_root, args.check)
    if not args.check and stage(args.client_root, check=True) != rows:
        raise ValueError('Indexed statue readback differs')
    if args.report:
        args.report.parent.mkdir(parents=True, exist_ok=True)
        args.report.write_text(json.dumps(rows, indent=2) + '\n', encoding='utf-8')
    print(f'Verified {len(rows)} indexed boss petrification resources')
