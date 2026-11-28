"""Audit all installed map planes and render hero occlusion via hidden original GFX.

Player clients, desktop size and map data are read-only. The output is a fresh
isolated directory; no production client is launched.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import shutil
import struct
import subprocess
import zlib

import numpy as np
from PIL import Image, ImageDraw


def module(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def first_plane(data):
    version, header, count, directions = struct.unpack_from('<4I', data, 8)
    if data[:8] != b'QQF\x1aDIMG' or version != 65536 or header != 24:
        raise ValueError('Unexpected hero DIMG')
    cursor = 40
    for _ in range(count):
        marker, x, y, mode = struct.unpack_from('<IiiI', data, cursor)
        cursor += 16
        if mode == 0:
            continue
        w, h, stride = struct.unpack_from('<3I', data, cursor)
        cursor += 12
        if marker or mode != 3 or stride < w*2:
            raise ValueError('Unexpected hero pixel mode')
        plane = data[cursor:cursor+w*h*3]
        if len(plane) != w*h*3:
            raise ValueError('Truncated hero pixels')
        return w, h, x, y, plane
    raise ValueError('Hero sprite is empty')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    native = repo/'native/qqt-scale'
    client, out = args.client.resolve(strict=True), args.output.resolve()
    if out.exists() or out == client or out.is_relative_to(client) or client.is_relative_to(out):
        raise ValueError('Choose a fresh output outside the player client')
    if hashlib.sha256((client/'GFX.dll').read_bytes()).hexdigest() != 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386':
        raise ValueError('Unknown GFX baseline')
    archive = module('archive', 'build-dot-hd-patch.py')
    decoder = module('decoder', 'stage-hd-ui.py')
    package, files = archive.archive(client)
    def read(path):
        loose = client/path
        if loose.is_file():
            return loose.read_bytes()
        start, expanded, compressed = files[path]
        data = zlib.decompress(package[start:start+compressed])
        if len(data) != expanded:
            raise ValueError('Archive length differs: '+path)
        return data
    paths = {p for p in files if p.startswith('object/mapelem/') and p.endswith('.img')}
    paths.update(p.relative_to(client).as_posix().lower() for p in (client/'object/mapElem').rglob('*.img'))
    compiled = {bytes(int(b, 16) for b in re.findall(r'0x([0-9a-f]{2})', line)).hex()
                for line in (native/'map_pixel_pins.h').read_text().splitlines() if line.strip().startswith('{0x')}
    sources, missed = set(), []
    for path in sorted(paths):
        _, frames = decoder.native_frames(read(path))
        for index, frame in enumerate(frames):
            if frame and frame['native_mode'] == 3:
                sources.add(frame['source_key'])
                if frame['source_key'] not in compiled:
                    missed.append(dict(path=path, frame=index, key=frame['source_key']))
    if missed:
        raise ValueError('Map planes lack verified source pins: '+repr(missed[:3]))
    if not sources:
        raise ValueError('No map source planes found')
    # Read the user's actual hero map and its exact frame/object offsets.
    map_data = (client/'map/sculpture13_8.map').read_bytes()
    if struct.unpack_from('<5I', map_data) != (4, 6, 8, 15, 13):
        raise ValueError('Hero map shape differs')
    ids = list(range(1, 13))+[20, 21, 22]
    records = []
    for id in ids:
        w, h, x, y, pixels = first_plane(read('object/mapelem/sculpture/elem%d_stand.img' % id))
        records.append(struct.pack('<3I2i', 12000+id, w, h, x, y)+pixels)
    hero = b'QHEROQA1'+struct.pack('<I', len(records))+b''.join(records)+map_data[20:20+3*195*4]
    config = read('object/mapelem/mapelem.py').decode('latin1')
    offsets = {}
    for match in re.finditer(r'^class QQTMapElem(\d+)\(QQTMapElem\):\s*\n(.*?)(?=^class |\Z)', config, re.M|re.S):
        id = int(match[1])-12000
        if id in ids:
            offset = re.search(r'^\s*offset\s*=\s*\((-?\d+),\s*(-?\d+)\)', match[2], re.M)
            offsets[id] = (int(offset[1]), int(offset[2])) if offset else (0, 0)
    if len(offsets) != 15 or offsets[3] != (2, 13) or offsets[11] != (2, 29):
        raise ValueError('Hero object offsets differ')
    offset_data = struct.pack('<I', len(offsets))+b''.join(struct.pack('<3i', id, *offsets[id]) for id in sorted(offsets))
    out.mkdir(parents=True)
    common = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
              '-DUNICODE', '-D_UNICODE', '-I', str(native)]
    subprocess.run(common+['-shared', str(native/'gfx_asset_capture_test.cpp'), str(native/'window.cpp'),
        str(native/'qqt-scale-mingw.def'), '-Wl,--kill-at', '-luser32', '-lole32', '-luuid', '-lbcrypt',
        '-lwindowscodecs', '-o', str(out/'d3d8.dll')], check=True)
    subprocess.run(common+[str(native/'gfx_hero_occlusion_test.cpp'), '-luser32', '-lole32', '-luuid',
        '-o', str(out/'hero-occlusion-test.exe')], check=True)
    checks = []
    names = ('swatches.png', 'gold-only.png', 'brick-only.png', 'composition.png', 'actual-hero-map.png')
    for width in (800, 1200, 1600):
        for load in ('sync', 'async'):
            for mode, enabled in (('original', 0), ('sharp', 1)):
                run = out/('%d-%s-%s' % (width, load, mode))
                (run/'res/qqt-hd').mkdir(parents=True)
                (run/'config').mkdir()
                for path in ('GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp', 'config/GFX.ini', 'res/qqt-hd/index.bin'):
                    shutil.copy2(client/path, run/path)
                shutil.copy2(out/'d3d8.dll', run/'d3d8.dll')
                shutil.copy2(out/'hero-occlusion-test.exe', run/'hero-occlusion-test.exe')
                (run/'hero.bin').write_bytes(hero)
                (run/'map-offsets.bin').write_bytes(offset_data)
                (run/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n[Text]\nsmooth=1\n[Map]\nhero_floor_lift=0\npixel_edges=%d\n' % enabled)
                result = subprocess.run([str(run/'hero-occlusion-test.exe'), str(width), load], cwd=run,
                    capture_output=True, timeout=45)
                (run/'engine.log').write_bytes(result.stdout+result.stderr)
                if result.returncode:
                    raise ValueError('GFX render failed: '+str((width, load, mode, result.returncode)))
    for width in (800, 1200, 1600):
        for load in ('sync', 'async'):
            for name in names:
                original = np.asarray(Image.open(out/f'{width}-{load}-original/{name}').convert('RGB'))
                sharp = np.asarray(Image.open(out/f'{width}-{load}-sharp/{name}').convert('RGB'))
                if original.shape != sharp.shape or original.shape != (width*3//4, width, 3):
                    raise ValueError('Physical raster size changed')
                if width in (800, 1600):
                    if not np.array_equal(original, sharp): raise ValueError('Integer-scale art changed')
                elif name in ('gold-only.png', 'brick-only.png'):
                    bg = original[0, 0]
                    if not np.array_equal(np.any(original != bg, axis=2), np.any(sharp != bg, axis=2)):
                        raise ValueError('Sprite silhouette shifted')
                elif np.array_equal(original, sharp):
                    raise ValueError('Fractional edge processing had no effect')
                checks.append(dict(width=width, load=load, scene=name, passed=True))
            for target in (800, 1200):
                resized = np.asarray(Image.open(out/f'{width}-{load}-sharp/resize-{target}.png').convert('RGB'))
                reference = np.asarray(Image.open(out/f'{target}-{load}-sharp/swatches.png').convert('RGB'))
                if not np.array_equal(resized, reference): raise ValueError('Resize selected wrong texture')
        for name in names:
            sync = np.asarray(Image.open(out/f'{width}-sync-sharp/{name}').convert('RGB'))
            async_ = np.asarray(Image.open(out/f'{width}-async-sharp/{name}').convert('RGB'))
            if not np.array_equal(sync, async_): raise ValueError('Async map upload differs')
    # A compact export of the approved adjacent-cell gold-then-stone order.
    comparison = Image.new('RGB', (400, 200), (245, 245, 245))
    draw = ImageDraw.Draw(comparison)
    for column, mode in enumerate(('original', 'sharp')):
        image = Image.open(out/f'1200-sync-{mode}/composition.png')
        x, bottom = (45+3*190)*3//2, 160*3//2
        comparison.paste(image.crop((x-8, bottom-112, x+92, bottom+82)), (column*200+8, 6))
        draw.text((column*200+112, 20), mode, fill=(20, 40, 65))
    comparison.save(out/'hero-comparison.png')
    report = dict(passed=True, map_resource_files=len(paths), unique_map_planes=len(sources),
        source_pins=len(compiled), missed_planes=missed, checks=checks,
        approved_order='Next-cell gold then stone; foreground brick covers pillar foot.',
        player_client_modified=False, limitations=['Hidden original-GFX rendering; no live practice session.',
            'Pixel filtering preserves source art and adds no new texture detail.'])
    (out/'verification.json').write_text(json.dumps(report, indent=2)+'\n', encoding='utf-8')
    print(json.dumps({k: report[k] for k in ('passed', 'map_resource_files', 'unique_map_planes')}))


if __name__ == '__main__':
    main()
