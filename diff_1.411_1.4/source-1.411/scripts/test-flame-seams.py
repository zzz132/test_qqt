"""Verify every original flame frame through pinned GFX and production draw hooks.

Hidden test windows only. Pixel planes, DIMG geometry, player clients and desktop
settings are read-only. Requires Pillow, NumPy and the project's x86 LLVM-MinGW compiler.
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
from PIL import Image, ImageChops


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def flame_frames(data):
    if data[:8] != b'QQF\x1aDIMG':
        raise ValueError('Unexpected flame format')
    version, header, count, directions = struct.unpack_from('<4I', data, 8)
    if (version, header, directions) != (0x10000, 24, 1) or not 1 <= count <= 9:
        raise ValueError('Unexpected flame header')
    cursor = 40
    for index in range(count):
        marker, x, y, mode = struct.unpack_from('<4I', data, cursor)
        cursor += 16
        if mode == 0:
            continue
        w, h, stride = struct.unpack_from('<3I', data, cursor)
        cursor += 12
        if marker or mode != 3 or not (0 < w <= 40 and 0 < h <= 40) or stride < w*2 or stride > ((w*2+7)&~7):
            raise ValueError('Unexpected flame plane')
        pixels = data[cursor:cursor+w*h*3]
        if len(pixels) != w*h*3:
            raise ValueError('Truncated flame plane')
        cursor += len(pixels)
        yield dict(frame=index, width=w, height=h, x=x, y=y, pixels=pixels,
                   key=hashlib.sha256(b'QQTHDS01'+struct.pack('<3I', mode, w, h)+pixels).hexdigest())
    if cursor != len(data):
        raise ValueError('Trailing flame bytes')


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client', required=True, type=Path)
    p.add_argument('--compiler', required=True, type=Path)
    p.add_argument('--output', required=True, type=Path)
    p.add_argument('--palette', choices=['original', 'ice', 'pink'], default='original')
    a = p.parse_args()
    repo = Path(__file__).resolve().parents[1]
    native = repo/'native/qqt-scale'
    client, out = a.client.resolve(strict=True), a.output.resolve()
    if out.exists() or out == client or client in out.parents or out in client.parents:
        raise ValueError('Use a new output outside the player client')
    if sha(client/'GFX.dll') != 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386':
        raise ValueError('Unknown GFX baseline')
    spec = importlib.util.spec_from_file_location('dot_patch', Path(__file__).with_name('build-dot-hd-patch.py'))
    archive = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(archive)
    package, files = archive.archive(client)
    frames = []
    resources = {}
    base = dict(original=0, ice=100, pink=110)[a.palette]
    for number in range(base + 1, base + 11):
        resource = f'object/flame/flame{number}_stand.img'
        path = client/resource
        if path.is_file():
            data = path.read_bytes()
        else:
            start, expanded, compressed = files[resource]
            data = zlib.decompress(package[start:start+compressed])
            if len(data) != expanded:
                raise ValueError('Archive size differs')
        resources[resource] = hashlib.sha256(data).hexdigest()
        frames.extend(dict(resource=resource, **f) for f in flame_frames(data))
    if len(frames) != 69:
        raise ValueError('Flame corpus differs from original frame layout')
    pins = native/'flame_image_pins.h'
    if a.palette != 'original':
        pins = native/'blast_wave_image_pins.inc'
    compiled = {bytes(int(b, 16) for b in re.findall(r'0x([0-9a-f]{2})', row)).hex()
                for row in pins.read_text().splitlines() if row.strip().startswith('{0x')}
    source_keys = {f['key'] for f in frames}
    if len(source_keys) != 47 or not source_keys.issubset(compiled):
        raise ValueError('Compiled seams miss actual flame pixel planes')
    out.mkdir(parents=True)
    for name in ['GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp', 'res/qqt-hd/index.bin']:
        dest = out/name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(client/name, dest)
    floor_resource='object/mapelem/snow/elem1_stand.img'
    floor_path=client/floor_resource
    if floor_path.is_file():
        floor_data=floor_path.read_bytes()
    else:
        start,expanded,compressed=files[floor_resource]
        floor_data=zlib.decompress(package[start:start+compressed])
        if len(floor_data)!=expanded:
            raise ValueError('Snow floor archive size differs')
    floor=list(flame_frames(floor_data))
    if len(floor)!=1 or (floor[0]['width'],floor[0]['height'],floor[0]['x'],floor[0]['y'])!=(40,40,0,0):
        raise ValueError('Unexpected snow floor geometry')
    (out/'floor.bin').write_bytes(b'QFSNOW01'+floor[0]['pixels'])
    resources[floor_resource]=hashlib.sha256(floor_data).hexdigest()
    index=(client/'res/qqt-hd/index.bin').read_bytes()
    for offset in range(12,len(index),80):
        if index[offset:offset+32].hex()==floor[0]['key']:
            pixel_key=index[offset+48:offset+80].hex()
            pixel_path=client/f'res/qqt-hd/pixels/{pixel_key}.bin'
            if sha(pixel_path)!=pixel_key:
                raise ValueError('Snow HD pixel plane hash differs')
            dest=out/f'res/qqt-hd/pixels/{pixel_key}.bin'
            dest.parent.mkdir(parents=True,exist_ok=True)
            shutil.copyfile(pixel_path,dest)
    (out/'config').mkdir()
    shutil.copyfile(repo/'assets/client-config/GFX.ini', out/'config/GFX.ini')
    (out/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n', encoding='ascii')
    with (out/'frames.bin').open('wb') as stream:
        stream.write(b'QFSEAM02'+struct.pack('<I', len(frames)))
        for f in frames:
            stream.write(struct.pack('<4I', f['width'], f['height'], f['x'], f['y'])+f['pixels'])
            w,h=f['width'],f['height']
            rgb=np.frombuffer(f['pixels'][:w*h*2],'<u2').reshape(h,w)
            alpha=np.frombuffer(f['pixels'][w*h*2:],np.uint8).reshape(h,w)
            stream.write(np.pad(rgb,1,mode='edge').astype('<u2').tobytes())
            stream.write(np.pad(alpha,1,mode='edge').tobytes())
    common = [str(a.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
              '-DUNICODE', '-D_UNICODE', '-I', str(native), '-I', str(native/'third_party')]
    subprocess.run(common+['-shared', str(native/'gfx_asset_capture_test.cpp'), str(native/'window.cpp'),
        str(native/'qqt-scale-mingw.def'), '-Wl,--kill-at', '-luser32', '-lgdi32', '-lole32', '-luuid', '-lbcrypt',
        '-lwindowscodecs', '-o', str(out/'d3d8.dll')], check=True)
    subprocess.run(common+[str(native/'gfx_flame_seam_test.cpp'), '-luser32', '-lole32', '-luuid',
        '-o', str(out/'gfx-flame-seam-test.exe')], check=True)
    with (out/'engine.log').open('w', encoding='utf-8') as stream:
        subprocess.run([str(out/'gfx-flame-seam-test.exe')], cwd=out, stdout=stream,
                       stderr=subprocess.STDOUT, check=True, timeout=60)
    checks = []
    for size in [800, 1200, 1228, 1364, 1600, 1760, 2000]:
        for load in range(2):
            for layout in range(3):
                for method in range(7 if layout==0 else 5):
                    actual = out/f'captures/{size}-{load}-{layout}-{method}-0.png'
                    reference = out/f'captures/{size}-{load}-{layout}-{method}-1.png'
                    with Image.open(actual) as x, Image.open(reference) as y:
                        if x.size != (size, size*3//4) or y.size != x.size:
                            raise ValueError('Physical resolution differs')
                        # Compare RGB: RGBA getbbox misses equal alpha channels.
                        identical = ImageChops.difference(x.convert('RGB'), y.convert('RGB')).getbbox() is None
                    checks.append(dict(width=size, height=size*3//4, load_path=['sync','async'][load],
                        layout=['horizontal','vertical','cross'][layout], draw_path=method,
                        identical=identical, actual_sha256=sha(actual), reference_sha256=sha(reference)))
        sync = Image.open(out/f'captures/seams-{size}-0.png').convert('RGB')
        asynchronous = Image.open(out/f'captures/seams-{size}-1.png').convert('RGB')
        negative = Image.open(out/f'captures/seams-{size}-2.png').convert('RGB')
        if ImageChops.difference(sync, asynchronous).getbbox() is not None or ImageChops.difference(sync, negative).getbbox() is None:
            raise ValueError('Asynchronous flame differs or negative control made no change')
    report = dict(schema=2, palette=a.palette, passed=all(c['identical'] for c in checks), original_frames=len(frames),
                  logical_edge_extension=1, interior_pixels_stretched=False, crop_bounds_extended=False,
                  background='Actual original/installed HD snow floor, 40-pixel grid',
                  unique_planes=len(source_keys), checks=checks, resources=resources,
                  source_hashes={str(f.relative_to(repo)): sha(f) for f in
                    [pins, native/'hd_image_adapter.h', native/'gfx_flame_seam_test.cpp', Path(__file__)]},
                  player_client_modified=False, desktop_resolution_modified=False,
                  limitations=['Original GFX rendering with actual explosion pixels; no multiplayer game session.'])
    (out/'verification.json').write_text(json.dumps(report, indent=2)+'\n', encoding='utf-8')
    print(json.dumps(dict(passed=report['passed'], frames=len(frames), comparisons=len(checks))))
    if not report['passed']:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
