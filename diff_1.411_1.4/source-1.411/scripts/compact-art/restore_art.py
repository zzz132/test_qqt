"""Losslessly restore approved 1.5x art using only this installer's native inputs.

Runs in the isolated installer Python, never inside the game's Python 2.3 VM.
All intermediate scaling stays in memory. Only approved final planes are written.
"""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path, PurePosixPath
import argparse
import ctypes
import hashlib
import io
import json
import lzma
import os
import struct
import tempfile
import threading
import time
import zlib
from PIL import Image
import master_reference as reference

TOOL = Path(__file__).resolve().parent
ROW = struct.Struct('<32s4I32s')
PLANE = struct.Struct('<8sII')
MEDIA_ROW = struct.Struct('<II')
MAX_KEYS = 131072
MAX_BLOCK_BYTES = 64 * 1024**2
STORE_LOCK = threading.Lock()
sha = lambda data: hashlib.sha256(data).hexdigest()


def subfile(root, name):
    rel = PurePosixPath(name)
    if not name or rel.is_absolute() or '..' in rel.parts or ':' in name or '\\' in name:
        raise ValueError('Invalid relative asset path')
    target = root.joinpath(*rel.parts)
    if not target.resolve().is_relative_to(root.resolve()):
        raise ValueError('Asset path outside client')
    return target


def store(path, data):
    # Windows does not allow replacing a destination another worker has open.
    # Multiple approved source keys can intentionally share one physical plane.
    with STORE_LOCK:
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.exists() and path.read_bytes() == data:
            return
        with tempfile.NamedTemporaryFile(dir=path.parent, prefix='.qqt-art-', delete=False) as fp:
            temp = Path(fp.name)
            fp.write(data)
        try:
            os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)


def catalog(path):
    data = path.read_bytes()
    if len(data) < 12:
        raise ValueError('Truncated art index')
    magic, count = struct.unpack_from('<8sI', data)
    if magic != b'QQTHDIM1' or not 0 < count <= MAX_KEYS or len(data) != 12 + count * ROW.size:
        raise ValueError('Invalid art index')
    rows = list(ROW.iter_unpack(data[12:]))
    if len({r[0] for r in rows}) != count:
        raise ValueError('Duplicate art key')
    for _, w, h, W, H, digest in rows:
        if not 0 < w <= 2048 or not 0 < h <= 2048 or (W, H) != ((3 * w + 1) // 2, (3 * h + 1) // 2):
            raise ValueError('Art is outside the approved 1.5x geometry')
    return rows


def checked_plane(out, row, raw):
    _, w, h, W, H, expected = row
    if len(raw) != 4 * W * H:
        raise ValueError('Wrong plane length')
    blob = PLANE.pack(b'QTHDPIX1', W, H) + raw
    if sha(blob) != expected.hex():
        raise ValueError('Plane differs from approved master: ' + row[0].hex())
    store(out / (expected.hex() + '.bin'), blob)
    return expected


def decompress_source(package, pos, packed, size, expected):
    if not 0 <= pos < len(package) or not 0 < packed <= len(package) - pos or not 0 < size <= MAX_BLOCK_BYTES:
        raise ValueError('Invalid native archive range')
    decoder = zlib.decompressobj()
    data = decoder.decompress(package[pos:pos + packed], size + 1)
    if len(data) != size or not decoder.eof or decoder.unused_data or sha(data) != expected:
        raise ValueError('Native archive source mismatch')
    return data


def restore_native(runtime, extra, plan, package):
    done = set()
    for pos, packed, size, digest, names in plan['archive']:
        data = decompress_source(package, pos, packed, size, digest)
        for name in names:
            if name in done:
                raise ValueError('Duplicate native destination')
            store(subfile(extra, name), data)
            done.add(name)
    for canonical, digest, size, aliases in plan['aliases']:
        source = subfile(runtime, canonical)
        if not source.is_file():
            source = subfile(extra, canonical)
        data = source.read_bytes()
        if len(data) != size or sha(data) != digest:
            raise ValueError('Canonical native image mismatch')
        for name in aliases:
            if name in done:
                raise ValueError('Duplicate native alias')
            store(subfile(extra, name), data)
            done.add(name)
    return done


class NativeSources:
    def __init__(self, runtime, extra, package):
        self.runtime, self.extra, self.package = runtime, extra, package
        idx = (runtime / 'data/object.idx').read_bytes()
        if len(idx) < 16:
            raise ValueError('Truncated native archive index')
        ver, count, offset, size = struct.unpack_from('<4I', idx)
        if ver != 100 or offset != 16 or offset + size != len(idx) or count > 100000:
            raise ValueError('Invalid native archive index')
        cursor = 16; self.entries = {}
        for _ in range(count):
            if cursor + 2 > len(idx):
                raise ValueError('Truncated native archive name')
            length = struct.unpack_from('<H', idx, cursor)[0]; cursor += 2
            if cursor + length + 16 > len(idx):
                raise ValueError('Truncated native archive entry')
            name = idx[cursor:cursor + length].decode('ascii').replace('\\', '/').lower(); cursor += length
            pi, pos, raw, packed = struct.unpack_from('<4I', idx, cursor); cursor += 16
            subfile(runtime, name)
            if pi or name in self.entries or not 0 <= pos < len(package) or not 0 < packed <= len(package) - pos:
                raise ValueError('Invalid native archive entry')
            self.entries[name] = pos, packed, raw
        if cursor != len(idx):
            raise ValueError('Trailing native archive index bytes')

    def read(self, kind, name, digest, visuals):
        if kind == 'archive':
            data = decompress_source(self.package, *self.entries[name], digest)
        elif kind in ('loose', 'ingredient'):
            root = TOOL / 'ingredients' if kind == 'ingredient' else self.runtime
            target = subfile(root, name)
            if kind == 'loose' and not target.is_file():
                target = subfile(self.extra, name)
            data = target.read_bytes()
        elif kind == 'direct':
            matches = [(res, mode) for res, variants in visuals.items()
                       for key, w, h, mode in variants if name == key + '.raw']
            if len(matches) != 1:
                raise ValueError('Unknown direct native image')
            res, mode = matches[0]
            with Image.open(subfile(self.runtime, res)) as image:
                data = image.convert('RGBA' if mode == 8 else 'RGB').tobytes('raw', 'BGRA' if mode == 8 else 'BGR')
        else:
            raise ValueError('Unknown native source type')
        if sha(data) != digest:
            raise ValueError('Original native source mismatch: ' + name)
        return data


def unpack_media(file, rows, out):
    decoder = lzma.LZMADecompressor(memlimit=128 * 1024**2)
    raw = decoder.decompress(file.read_bytes(), max_length=MAX_BLOCK_BYTES + 1)
    if len(raw) > MAX_BLOCK_BYTES or not decoder.eof or decoder.unused_data or len(raw) < 9:
        raise ValueError('Invalid compressed art block')
    magic, method, count = struct.unpack_from('<4sBI', raw)
    if magic != b'QTP2' or method not in (0, 1) or not 0 < count <= len(rows):
        raise ValueError('Invalid art media header')
    cursor = 9; done = set()
    for _ in range(count):
        if cursor + MEDIA_ROW.size > len(raw):
            raise ValueError('Truncated art media row')
        idx, size = MEDIA_ROW.unpack_from(raw, cursor); cursor += MEDIA_ROW.size
        if idx >= len(rows) or not 0 < size <= len(raw) - cursor:
            raise ValueError('Invalid art media row')
        row = rows[idx]; payload = raw[cursor:cursor + size]; cursor += size
        if method == 1:
            with Image.open(io.BytesIO(payload), formats=['WEBP']) as image:
                if image.size != row[3:5]:
                    raise ValueError('Invalid lossless art dimensions')
                pixels = image.convert('RGBA').tobytes('raw', 'BGRA')
        else:
            pixels = payload
        if row[-1] in done:
            raise ValueError('Duplicate art media plane')
        done.add(checked_plane(out, row, pixels))
    if cursor != len(raw):
        raise ValueError('Unexpected art media trailing bytes')
    return done


def render(app, out, extra, report):
    start = time.monotonic()
    inputs = json.loads((TOOL / 'ingredients/installation.json').read_bytes())
    for name, digest in inputs['support_sha256'].items():
        if sha(subfile(TOOL, name).read_bytes()) != digest:
            raise ValueError('Installer artwork dependency mismatch: ' + name)
    runtime = app / 'runtime/client-patched'
    hd = runtime / 'res/qqt-hd'
    for name in ('index.bin', 'masters/index.bin'):
        if sha((hd / name).read_bytes()) != inputs['index_sha256']:
            raise ValueError('Unpaired artwork index')
    rows = catalog(hd / 'index.bin')
    if len(rows) != inputs['source_keys'] or len({r[-1] for r in rows}) != inputs['physical_planes']:
        raise ValueError('Incorrect artwork coverage')
    by_key = {r[0].hex(): r for r in rows}
    plan = json.loads((TOOL / 'ingredients/native-plan.json').read_bytes())
    package = (runtime / 'data/object.pkg').read_bytes()
    if sha(package) != plan['object_pkg_sha256'] or sha((runtime / 'data/object.idx').read_bytes()) != plan['object_idx_sha256']:
        raise ValueError('Native source package changed')
    native_done = restore_native(runtime, extra, plan, package)
    sources = NativeSources(runtime, extra, package)
    out.mkdir(parents=True, exist_ok=True)
    complete = set()
    with ThreadPoolExecutor(3) as pool:
        for done in pool.map(lambda name: unpack_media(TOOL / 'media' / name, rows, out), inputs['media'], buffersize=6):
            if complete & done:
                raise ValueError('Duplicate art media group')
            complete.update(done)
    reference.init(TOOL / 'actor4.dll')
    new = json.loads((TOOL / 'ingredients/new-recipes.json').read_bytes())
    formal = json.loads((TOOL / 'ingredients/formal-recipes.json').read_bytes())
    tasks = [('new', group) for group in new['groups']] + [('formal', group) for group in formal['groups']]
    expected_keys = {'new': set(), 'formal': set()}
    for method, (_, _, _, frames) in tasks:
        for frame in frames:
            key = frame[0]
            if key not in by_key or key in expected_keys[method]:
                raise ValueError('Unexpected or duplicate generated key')
            expected_keys[method].add(key)
    if {k: len(v) for k, v in expected_keys.items()} != inputs['generated_source_keys'] or expected_keys['new'] & expected_keys['formal']:
        raise ValueError('Incorrect native recipe coverage')

    def generate(task):
        method, (kind, name, digest, frames) = task
        data = sources.read(kind, name, digest, new['separate_visuals'])
        produced = []
        for frame in frames:
            key, offset, mode, w, h = frame[:5]
            row = by_key[key]
            if (w, h) != row[1:3] or mode not in (1, 3, 8, 16):
                raise ValueError('Wrong native frame geometry')
            length = w * h * {1: 2, 3: 3, 8: 4, 16: 3}[mode]
            if offset < 0 or offset + length > len(data):
                raise ValueError('Truncated native frame')
            packed = data[offset:offset + length]
            if sha(b'QQTHDS01' + struct.pack('<III', mode, w, h) + packed) != key:
                raise ValueError('Native source key mismatch')
            if method == 'new':
                if len(frame) != 6:
                    raise ValueError('Wrong native recipe version')
                pixels = reference.make_master(mode, w, h, packed, tile=frame[5])
            else:
                if len(frame) != 5:
                    raise ValueError('Wrong formal recipe version')
                buff = ctypes.create_string_buffer(w * h * 64)
                if reference._native(mode, w, h, packed, len(packed), buff, len(buff)):
                    raise ValueError('Cannot reconstruct native actor')
                pixels = reference.downsample_bgra(buff.raw, 4 * w, 4 * h, row[3], row[4])
            produced.append(checked_plane(out, row, pixels))
        return len(frames), produced

    generated_keys = 0
    with ThreadPoolExecutor(4) as pool:
        for count, produced in pool.map(generate, tasks, buffersize=12):
            complete.update(produced); generated_keys += count
            if generated_keys % 2000 < count:
                print('Restored native source keys:', generated_keys, flush=True)
    if complete != {row[-1] for row in rows}:
        raise ValueError('Incomplete final artwork planes')
    result = {'ok': True, 'source_keys': len(rows), 'physical_planes': len(complete),
              'generated_source_keys': generated_keys, 'native_files_restored': len(native_done),
              'all_output_sha256_match': True, 'saved_intermediate_images': 0,
              'seconds': round(time.monotonic() - start, 3)}
    if report:
        store(report, (json.dumps(result, indent=2) + '\n').encode('utf-8'))
    print(json.dumps(result), flush=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=['render'])
    parser.add_argument('app', type=Path)
    parser.add_argument('pixels', type=Path)
    parser.add_argument('native', type=Path)
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    render(args.app.resolve(), args.pixels.resolve(), args.native.resolve(), args.report)


if __name__ == '__main__':
    main()
