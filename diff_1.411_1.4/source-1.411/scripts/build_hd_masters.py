"""Compose the optional 1.4 display atlas from its retail catalog and the approved art."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import struct
import tempfile
from concurrent.futures import ThreadPoolExecutor
from rebuild_actor_masters import rebuild
from PIL import Image

RECORD = struct.Struct('<32s4I32s')
INDEX_HEADER = struct.Struct('<8sI')
PLANE_HEADER = struct.Struct('<8s2I')


def source_rows(path):
    data = path.read_bytes()
    magic, count = INDEX_HEADER.unpack_from(data)
    if magic != b'QQTHDIM1' or not 0 < count <= 65536 or len(data) != 12 + count*RECORD.size:
        raise ValueError(f'Invalid HD index {path}')
    rows = list(RECORD.iter_unpack(data[12:]))
    if len({row[0] for row in rows}) != count:
        raise ValueError('Duplicate source key')
    return rows


def room_tabs(header):
    pattern = r'\{\s*((?:0x[\da-fA-F]{2}\s*,\s*){31}0x[\da-fA-F]{2})\s*\}'
    entries = re.findall(pattern, header.read_text(encoding='utf-8'))
    keys = {bytes(int(value,16) for value in row.split(',')) for row in entries}
    if len(keys) != 6:
        raise ValueError('Expected six protected room-tab states')
    return keys


def make_plane(source, token):
    digest, w, h, width, height, keep = token
    if not all(0 < n <= 8192 for n in (w, h, width, height)) or 16 + 4*width*height > 64*1024**2:
        raise ValueError('Invalid HD plane dimensions')
    filename = source/'pixels'/(digest.hex()+'.bin')
    if filename.stat().st_size != 16 + 4*width*height:
        raise ValueError(f'Wrong pixel length {filename}')
    data = filename.read_bytes()
    if PLANE_HEADER.unpack_from(data) != (b'QTHDPIX1',width,height) or hashlib.sha256(data).digest() != digest:
        raise ValueError(f'Invalid HD plane {filename}')
    size = (width,height) if keep else ((3*w+1)//2,(3*h+1)//2)
    if keep and size != (2*w,2*h):
        raise ValueError('Protected room tab lost its approved 2x artwork')
    if (width,height) == size:
        return data,size,digest
    donor = Image.frombytes('RGBA',(width,height),data[16:],'raw','BGRA')
    master = donor.convert('RGBa').resize(size,Image.Resampling.LANCZOS).convert('RGBA')
    data = PLANE_HEADER.pack(b'QTHDPIX1',*size) + master.tobytes('raw','BGRA')
    return data,size,hashlib.sha256(data).digest()


REPO = Path(__file__).resolve().parents[1]
FORMAL = REPO / 'assets/art/character-monster-hd/formal-masters'
TAB_HEADER = REPO / 'native/qqt-scale/room_tab_planes.h'


def rows_by_key(path):
    return {key: (w, h, W, H, blob) for key, w, h, W, H, blob in source_rows(path)}


def read_master(path, row):
    w, h, width, height, digest = row
    if min(w, h) <= 0 or (width, height) != ((3*w+1)//2, (3*h+1)//2):
        raise ValueError(f'Invalid formal master size: {path}')
    size = PLANE_HEADER.size + 4*width*height
    if size > 64*1024**2 or path.stat().st_size != size:
        raise ValueError(f'Invalid master length: {path}')
    data = path.read_bytes()
    if PLANE_HEADER.unpack_from(data) != (b'QTHDPIX1', width, height) or hashlib.sha256(data).digest() != digest:
        raise ValueError(f'Invalid master pixels: {path}')
    return data


def compose(client, output, *, formal_cache=None, compiler=None, check=False, jobs=4):
    client = client.resolve(strict=True)
    source = client / 'res/qqt-hd'
    output = output.resolve()
    shared = output == source / 'masters'
    if not shared and (source.is_relative_to(output) or output.is_relative_to(source)):
        raise ValueError('Use a separate directory for the optional atlas')
    if not 1 <= jobs <= 32:
        raise ValueError('Expected 1–32 workers')
    source_index = source / 'index.bin'
    original = rows_by_key(source_index)
    reviewed = rows_by_key(FORMAL / 'index.bin')
    tabs = room_tabs(TAB_HEADER)
    if not tabs <= original.keys() or tabs & reviewed.keys():
        raise ValueError('Missing or overridden approved room-tab states')
    if len(original.keys() | reviewed.keys()) > 65536:
        raise ValueError('Combined atlas exceeds the client index capacity')
    for key in original.keys() & reviewed.keys():
        if original[key][:2] != reviewed[key][:2]:
            raise ValueError(f'Source geometry changed: {key.hex()}')
    original_digest = hashlib.sha256(source_index.read_bytes()).digest()
    output.parent.mkdir(parents=True, exist_ok=True)
    if output.exists() and not check:
        # Reuse an identical, fully verified previous generation.
        return compose(client, output, check=True, jobs=jobs)
    with tempfile.TemporaryDirectory(prefix='.qqt-art-', dir=output.parent) as temp:
        work = Path(temp)
        stage = output if check else work / 'atlas'
        pixels = source / 'pixels' if shared and check else stage / 'pixels'
        if not check:
            pixels.mkdir(parents=True)
        master_pixels = None
        if not check:
            if formal_cache:
                master_pixels = formal_cache.resolve(strict=True) / 'pixels'
            else:
                master_pixels = rebuild(client, work, compiler, reviewed, make_plane)
        written = set()
        rows = {}
        for key, row in reviewed.items():
            rows[key] = row
            name = row[4].hex() + '.bin'
            if name in written:
                continue
            if check:
                read_master(pixels / name, row)
            else:
                saved = FORMAL / 'pixels' / name
                data = read_master(saved if saved.is_file() else master_pixels / name, row)
                (pixels / name).write_bytes(data)
            written.add(name)

        def convert(key):
            w, h, W, H, digest = original[key]
            plane, size, target = make_plane(source, (digest, w, h, W, H, key in tabs))
            return key, (w, h, *size, target), plane

        pending = sorted(original.keys() - reviewed.keys())
        with ThreadPoolExecutor(max_workers=jobs) as pool:
            for start in range(0, len(pending), 32):
                for key, row, data in pool.map(convert, pending[start:start+32]):
                    rows[key] = row
                    name = row[4].hex() + '.bin'
                    if name in written:
                        continue
                    if check:
                        if (pixels / name).read_bytes() != data:
                            raise ValueError(f'Converted 1.4 pixels differ: {name}')
                    else:
                        (pixels / name).write_bytes(data)
                    written.add(name)
        index = INDEX_HEADER.pack(b'QQTHDIM1', len(rows)) + b''.join(
            RECORD.pack(key, *rows[key]) for key in sorted(rows))
        if check:
            if (stage / 'index.bin').read_bytes() != index or (stage / 'base.sha256').read_bytes() != original_digest:
                raise ValueError('Optional atlas index differs from the reviewed composition')
            expected = written | {r[4].hex()+'.bin' for r in original.values()} if shared else written
            if {p.name for p in pixels.iterdir()} != expected:
                raise ValueError('Optional atlas pixel inventory differs')
        else:
            (stage / 'index.bin').write_bytes(index)
            (stage / 'base.sha256').write_bytes(original_digest)
            if shared:
                # The startup scanner and renderer both recognize this same
                # content-addressed pixel store. Publish the index last.
                store = source / 'pixels'
                for blob in pixels.iterdir():
                    dest = store / blob.name
                    if dest.exists():
                        if dest.read_bytes() != blob.read_bytes():
                            raise ValueError(f'Conflicting shared pixel file: {blob.name}')
                        blob.unlink()
                    else:
                        blob.replace(dest)
                pixels.rmdir()
            stage.rename(output)
    print(f'{len(original)} base frames, {len(rows)} combined, {len(written)} planes, {len(tabs)} protected tab states')
    return len(rows)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--out', type=Path)
    parser.add_argument('--formal-cache', type=Path, help='Optional reviewed 1.31 qqt-hd directory')
    parser.add_argument('--compiler', default=os.environ.get('QQT_SCALE_CXX'))
    parser.add_argument('--jobs', type=int, default=4)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    compose(args.client_root, args.out or args.client_root/'res/qqt-hd/masters',
            formal_cache=args.formal_cache, compiler=args.compiler, check=args.check, jobs=args.jobs)
