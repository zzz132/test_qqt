"""Verify opt-in HD loading through the production factory and original GFX.

Hidden GFX windows only; no player process or desktop resolution changes.
"""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess

from PIL import Image, ImageChops


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', required=True, type=Path)
    parser.add_argument('--compiler', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    source = repo / 'native/qqt-scale'
    output = args.output.resolve()
    client = args.client.resolve(strict=True)
    if output.exists() or output == client or client in output.parents or output in client.parents:
        raise ValueError('Choose a fresh isolated output directory')
    if digest(client / 'GFX.dll') != 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386':
        raise ValueError('Unknown GFX test baseline')
    output.mkdir(parents=True)
    common = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE',
              '-I', str(source), '-I', str(source / 'third_party')]
    subprocess.run(common + ['-shared', str(source / 'gfx_asset_capture_test.cpp'), str(source / 'window.cpp'),
                   str(source / 'qqt-scale-mingw.def'), '-Wl,--kill-at', '-luser32', '-lgdi32', '-lole32', '-luuid',
                   '-lbcrypt', '-lwindowscodecs', '-o', str(output / 'd3d8.dll')], check=True)
    subprocess.run(common + [str(source / 'gfx_hd_runtime_test.cpp'), '-luser32', '-lole32', '-luuid',
                   '-o', str(output / 'gfx-hd-runtime-test.exe')], check=True)
    original = b''.join(struct.pack('<I', 0xff000000 | ((x*13) << 16) | ((y*17) << 8) | ((x+y)*7))
                        for y in range(12) for x in range(16))
    hd = b''.join(struct.pack('<I', struct.unpack_from('<I', original, ((y//2)*16+x//2)*4)[0]
                              ^ (0x00030303 if (x+y) % 2 else 0)) for y in range(24) for x in range(32))
    pixels = b'QTHDPIX1' + struct.pack('<2I', 32, 24) + hd
    source_key = hashlib.sha256(b'QQTHDS01' + struct.pack('<3I', 8, 16, 12) + original).digest()
    pixels_key = hashlib.sha256(pixels).digest()
    entry = source_key + struct.pack('<4I', 16, 12, 32, 24) + pixels_key
    scenarios = ['enabled', 'disabled', 'missing-index', 'duplicate-index', 'unknown-gfx', 'corrupt-pixels',
                 'large-index', 'max-index', 'over-cap-index', 'truncated-large-index', 'duplicate-large-index']
    results = []
    for scenario in scenarios:
        root = output / scenario
        (root / 'res/qqt-hd/pixels').mkdir(parents=True)
        (root / 'config').mkdir()
        for name in ['GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp']:
            dest = root / name
            dest.parent.mkdir(exist_ok=True)
            shutil.copyfile(client / name, dest)
        for name in ['d3d8.dll', 'gfx-hd-runtime-test.exe']:
            shutil.copyfile(output / name, root / name)
        shutil.copyfile(repo / 'assets/client-config/GFX.ini', root / 'config/GFX.ini')
        (root / 'config/HDUI.ini').write_text('[HDUI]\nenabled=' + ('0' if scenario == 'disabled' else '1') + '\n', encoding='ascii')
        count = 2 if scenario == 'duplicate-index' else 1
        entries = entry * count
        if scenario in ('large-index', 'max-index', 'over-cap-index',
                        'truncated-large-index', 'duplicate-large-index'):
            count = 65536 if scenario == 'max-index' else 65537 if scenario == 'over-cap-index' else 20001
            entries = entry + b''.join(
                hashlib.sha256(b'HD_CAPACITY_TEST' + struct.pack('<I', i)).digest() +
                struct.pack('<4I', 1, 1, 4, 4) + pixels_key
                for i in range(count - 1))
            if scenario == 'truncated-large-index':
                entries = entries[:-80]
            elif scenario == 'duplicate-large-index':
                entries = entries[:-80] + entry
        if scenario != 'missing-index':
            (root / 'res/qqt-hd/index.bin').write_bytes(b'QQTHDIM1' + struct.pack('<I', count) + entries)
        (root / 'res/qqt-hd/pixels' / (pixels_key.hex() + '.bin')).write_bytes(pixels)
        if scenario == 'corrupt-pixels':
            damaged = bytearray(pixels)
            damaged[-1] ^= 1
            (root / 'res/qqt-hd/pixels' / (pixels_key.hex() + '.bin')).write_bytes(damaged)
        if scenario == 'unknown-gfx':
            # Harmless PE overlay in this test copy changes the version pin.
            with (root / 'GFX.dll').open('ab') as stream:
                stream.write(b'QA_UNKNOWN_VERSION')
        enabled = scenario in ('enabled', 'large-index', 'max-index')
        with (root / 'engine.log').open('w', encoding='utf-8') as log:
            process = subprocess.run([str(root / 'gfx-hd-runtime-test.exe'),
                          'enabled' if enabled else 'corrupt' if scenario == 'corrupt-pixels' else 'fallback'], cwd=root,
                          stdout=log, stderr=subprocess.STDOUT, timeout=60)
        checks = []
        if process.returncode == 0 and enabled:
            for mode in range(4):
                with Image.open(root / f'captures/mode-{mode}-actual.png') as actual, \
                     Image.open(root / f'captures/mode-{mode}-reference.png') as reference:
                    if actual.size != (1200, 900) or reference.size != actual.size:
                        raise ValueError('Unexpected native capture size')
                    # RGB comparison catches black blocks and incorrect sampling;
                    # exclude nothing and use no pixel/channel tolerance here.
                    difference = ImageChops.difference(actual.convert('RGB'), reference.convert('RGB'))
                    checks.append(dict(mode=mode, identical=difference.getbbox() is None,
                         actual_sha256=digest(root / f'captures/mode-{mode}-actual.png'),
                         reference_sha256=digest(root / f'captures/mode-{mode}-reference.png')))
        passed = process.returncode == 0 and all(c['identical'] for c in checks)
        results.append(dict(scenario=scenario, returncode=process.returncode, passed=passed, pixels=checks,
                            engine_log_sha256=digest(root / 'engine.log')))
        print(json.dumps(results[-1]), flush=True)
    report = dict(schema=1, scenarios=results, passed=sum(r['passed'] for r in results),
                  failed=sum(not r['passed'] for r in results), installed=False,
                  player_client_modified=False, desktop_resolution_modified=False,
                  source_hashes={str(p.relative_to(repo)): digest(p) for p in
                      [source/'scaler.cpp', source/'hd_image_adapter.h', source/'gfx_hd_runtime_test.cpp',
                       source/'gfx_asset_capture_test.cpp', Path(__file__)]},
                  test_proxy_sha256=digest(output/'d3d8.dll'),
                  limitations=['Synthetic source fixture; actual character animation acceptance is separate.',
                               'Original GFX factory, upload, quad/polygon, release and interface recreation tested.',
                               'No actual Client.exe page, gameplay, animation or device-loss test.'])
    (output / 'verification.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    if report['failed']:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
