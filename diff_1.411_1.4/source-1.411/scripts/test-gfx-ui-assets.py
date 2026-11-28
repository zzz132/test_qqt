"""Load and draw RGBA frames in the pinned original GFX engine, offscreen.

The test-only wrapper captures a GPU framebuffer, not the desktop. This tests
upload, frame pixels, alpha composition and complete panned coverage. It does
not exercise the client's DIMG loader or prove final widget sizes/hotspots/click regions.
Source images and player clients are read-only. Requires Windows, Pillow,
numpy, and the x86 LLVM-MinGW compiler used by the native wrapper.
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess

import numpy as np
from PIL import Image

REPO = Path(__file__).resolve().parents[1]
GFX_SHA256 = 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'
BACKGROUND = np.array([111, 117, 145], dtype=np.float64)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def checked_path(root, relative):
    path = (root / relative).resolve(strict=True)
    if root.resolve() not in path.parents:
        raise ValueError('Frame path leaves its input tree')
    return path


def synthetic_frames(output):
    images = [Image.new('RGBA', (32, 32), (55, 197, 131, 255)),
              Image.new('RGBA', (32, 32), (255, 0, 0, 0))]
    a = np.zeros((32, 48, 4), np.uint8)
    for index, alpha in enumerate([0, 64, 128, 255]):
        a[:, index*12:(index+1)*12] = [239, 48, 80, alpha]
    images.append(Image.fromarray(a))
    a = np.zeros((195, 2318, 4), np.uint8)
    for x in range(a.shape[1]):
        a[:, x] = [x % 251, (x // 50) % 255, 200, 255]
    images.append(Image.fromarray(a))
    yy, xx = np.indices((121, 127))
    a = np.stack((xx*2, yy*2, (xx+yy) % 255, np.full_like(xx, 255)), 2).astype(np.uint8)
    images.append(Image.fromarray(a))
    yy, xx = np.indices((37, 35))
    a = np.stack((xx*7, yy*7 % 255, np.full_like(xx, 123), np.full_like(xx, 255)), 2).astype(np.uint8)
    images.append(Image.fromarray(a))
    inputs = output / 'synthetic-inputs'
    inputs.mkdir()
    rows = []
    for index, image in enumerate(images):
        path = inputs / f'{index:04}.png'
        image.save(path)
        rows.append(dict(path=path, label=f'synthetic-{index}', source_sha256=digest(path)))
    return rows


def prepare_rows(args):
    if args.self_test:
        return synthetic_frames(args.output)
    if not (args.inventory and args.source and args.candidate):
        raise ValueError('Provide inventory, source and candidate, or use --self-test')
    with args.inventory.open(encoding='utf-8-sig', newline='') as stream:
        originals = list(csv.DictReader(stream))
    with (args.candidate / 'inventory.csv').open(encoding='utf-8-sig', newline='') as stream:
        candidates = {(r['category'], r['path']): r for r in csv.DictReader(stream)}
    keys = [(r['类别'], r['原路径']) for r in originals]
    if len(keys) != len(set(keys)):
        raise ValueError('Duplicate frame identities in inventory')
    if args.limit:
        originals = originals[:args.limit]
    records = []
    for row in originals:
        relative = Path(row['类别']) / row['原路径']
        original = checked_path(args.source, relative)
        if digest(original) != row['原图SHA256']:
            raise ValueError(f'Original changed: {relative}')
        candidate = checked_path(args.candidate, Path('HD_1_5x') / relative)
        meta = candidates[(row['类别'], row['原路径'])]
        if digest(candidate) != meta['output15_sha256'] or meta['source_sha256'] != row['原图SHA256']:
            raise ValueError(f'Candidate changed: {relative}')
        with Image.open(candidate) as image:
            if image.mode != 'RGBA' or image.size != (int(row['宽_1_5x']), int(row['高_1_5x'])):
                raise ValueError(f'Candidate dimensions or alpha changed: {relative}')
        records.append(dict(path=candidate, label=relative.as_posix(), resource=row['原资源'],
                            frame=int(row['帧序']), source_sha256=digest(original), candidate_sha256=digest(candidate)))
    return records


def verify_view(source, capture, pan_x, pan_y, tile_caps=(512, 512)):
    if capture.shape != (900, 1200, 4):
        raise ValueError('Native framebuffer dimensions changed')
    # GFX stores (dimension+.5)/POT as each texture's UV extent. Its one-texture
    # and tiled paths generate different quads (RVA 0x5908). Do not mistake
    # those native sampling rules for damaged art. Large surfaces use 512px
    # tiles in this pinned build; exact point-sample boundaries may choose the
    # lower texel after GPU floating-point interpolation.
    tiled = source.shape[1] > tile_caps[0] or source.shape[0] > tile_caps[1]
    if tiled:
        fx = (np.arange(1200)+.5)/1.5-8+pan_x
        fy = (np.arange(900)-.5)/1.5-8+pan_y
    else:
        fx = ((np.arange(1200)-12)/1.5+pan_x)*(source.shape[1]+.5)/source.shape[1]
        fy = ((np.arange(900)-12)/1.5+pan_y)*(source.shape[0]+.5)/source.shape[0]
    xs = np.floor(fx).astype(int)
    ys = np.floor(fy).astype(int)
    inside_x = (xs >= 0) & (xs < source.shape[1])
    inside_y = (ys >= 0) & (ys < source.shape[0])
    expected = np.full((900, 1200, 3), BACKGROUND)
    sampled = source[np.clip(ys, 0, source.shape[0]-1)[:, None],
                     np.clip(xs, 0, source.shape[1]-1)[None, :]].astype(float)
    alpha = sampled[:, :, 3:4] / 255
    composed = np.rint(sampled[:, :, :3]*alpha+BACKGROUND*(1-alpha))
    interior = inside_y[:, None] & inside_x[None, :]
    expected[interior] = composed[interior]
    # The original engine leaves output row zero outside its opaque background
    # quad. It is a known raster edge, not treated as transparent-asset damage.
    valid = np.ones((900, 1200), dtype=bool)
    valid[:2] = False
    for edge in (12-pan_x*1.5, 12+(source.shape[1]-pan_x)*1.5):
        valid[:, np.abs(np.arange(1200)-edge) <= 2] = False
    for edge in (12-pan_y*1.5, 12+(source.shape[0]-pan_y)*1.5):
        valid[np.abs(np.arange(900)-edge) <= 2] = False
    error = np.max(np.abs(capture[:, :, :3].astype(float)-expected), 2)
    tie_x = np.isclose(fx, np.rint(fx), atol=1e-7, rtol=0) & inside_x & (xs > 0)
    tie_y = np.isclose(fy, np.rint(fy), atol=1e-7, rtol=0) & inside_y & (ys > 0)
    for lower_x, lower_y in [(True, False), (False, True), (True, True)]:
        allowed = (tie_x[None, :] if lower_x else inside_x[None, :]) & (tie_y[:, None] if lower_y else inside_y[:, None])
        if not allowed.any():
            continue
        tx = xs-lower_x*tie_x.astype(int)
        ty = ys-lower_y*tie_y.astype(int)
        alternate = source[np.clip(ty, 0, source.shape[0]-1)[:, None], np.clip(tx, 0, source.shape[1]-1)[None, :]].astype(float)
        coverage = alternate[:, :, 3:4]/255
        composited = np.rint(alternate[:, :, :3]*coverage+BACKGROUND*(1-coverage))
        alt_error = np.max(np.abs(capture[:, :, :3].astype(float)-composited), 2)
        error = np.where(allowed, np.minimum(error, alt_error), error)
    return dict(compared_pixels=int(valid.sum()), mismatch_pixels=int(np.count_nonzero((error > 2) & valid)),
                maximum_channel_error=float(error[valid].max()),
                mean_max_channel_error=float(error[valid].mean()))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--inventory', type=Path)
    parser.add_argument('--source', type=Path)
    parser.add_argument('--candidate', type=Path)
    parser.add_argument('--limit', type=int, default=0)
    parser.add_argument('--self-test', action='store_true')
    parser.add_argument('--packed-bgr24', action='store_true',
                        help='Upload opaque inputs through GFX flag 0x10 / BGR24')
    parser.add_argument('--recheck-existing', type=Path,
                        help='Recheck preserved engine captures without restarting or changing their inputs')
    args = parser.parse_args()
    args.output = args.output.resolve()
    if args.output.exists():
        raise ValueError('Use a new isolated output directory; preserve prior evidence')
    gfx = args.client_root / 'GFX.dll'
    if digest(gfx) != GFX_SHA256:
        raise ValueError('GFX version does not match the verified x86 API')
    if args.client_root.resolve() in args.output.parents:
        raise ValueError('Test output must be outside the player client')
    args.output.mkdir(parents=True)
    if args.recheck_existing:
        engine_root=args.recheck_existing.resolve(strict=True)
        old=json.loads((engine_root/'verification.json').read_text(encoding='utf-8'))
        if digest(engine_root/'GFX.dll')!=GFX_SHA256 or digest(engine_root/'d3d8.dll')!=old['wrapper_sha256']:
            raise ValueError('Preserved engine or capture wrapper changed')
        rows=json.loads((engine_root/'inputs.json').read_text(encoding='utf-8'))
        for row in rows:
            row['path']=Path(row['path'])
            if digest(row['path'])!=row.get('candidate_sha256',row['source_sha256']):
                raise ValueError('Preserved input image changed')
        lines=(engine_root/'engine.log').read_text(encoding='utf-8').splitlines()
        complete=old['engine_run_complete'] and old['gfx_sha256']==digest(gfx)
        wrapper_sha=old['wrapper_sha256']
        compiler_sha=old['compiler_sha256']
    else:
        engine_root=args.output
    for name in ([] if args.recheck_existing else ['GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp']):
        dest = args.output / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(args.client_root / name, dest)
    config = args.output / 'config/GFX.ini'
    if not args.recheck_existing:
        config.parent.mkdir()
        shutil.copy2(REPO / 'assets/client-config/GFX.ini', config)
    native = REPO / 'native/qqt-scale'
    common = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static']
    if not args.recheck_existing:
        subprocess.run(common + ['-shared', '-DUNICODE', '-D_UNICODE', '-I', str(native / 'third_party'),
                             str(native / 'gfx_asset_capture_test.cpp'), str(native / 'window.cpp'),
                             '-luser32', '-lole32', '-luuid', '-lbcrypt', '-lwindowscodecs', str(native / 'qqt-scale-mingw.def'),
                             '-Wl,--kill-at', '-o', str(args.output / 'd3d8.dll')], check=True)
        executable = args.output / 'gfx-asset-test.exe'
        subprocess.run(common + [str(native / 'gfx_asset_test.cpp'), '-luser32', '-lole32', '-luuid', '-o', str(executable)], check=True)
        rows = prepare_rows(args)
    if not rows:
        raise ValueError('Empty test inventory')
    if not args.recheck_existing:
        with (args.output / 'jobs.bin').open('wb') as stream:
            stream.write(b'QQTQA001'+struct.pack('<I', len(rows)))
            for row in rows:
                with Image.open(row['path']) as image:
                    rgba = np.asarray(image.convert('RGBA'))
                    if args.packed_bgr24 and np.any(rgba[:,:,3] != 255):
                        raise ValueError('BGR24 has no alpha; inputs must be opaque')
                    stream.write(struct.pack('<II', image.width, image.height))
                    stream.write(rgba[:, :, [2, 1, 0, 3]].tobytes())
    serialized = [{**row, 'path': str(row['path'])} for row in rows]
    (args.output / 'inputs.json').write_text(json.dumps(serialized, ensure_ascii=False, indent=2), encoding='utf-8')
    if not args.recheck_existing:
        print(f'Prepared {len(rows)} frames; running original GFX', flush=True)
        with (args.output / 'engine.log').open('w', encoding='utf-8') as log:
            process = subprocess.run([str(executable)]+(['--packed-bgr24'] if args.packed_bgr24 else []), cwd=args.output, stdout=log, stderr=subprocess.STDOUT, timeout=600)
        lines = (args.output / 'engine.log').read_text(encoding='utf-8').splitlines()
        complete = process.returncode == 0 and f'DONE {len(rows)} 0' in lines
        wrapper_sha=digest(args.output/'d3d8.dll')
        compiler_sha=digest(args.compiler)
    frames = [line.split() for line in lines if line.startswith('FRAME ')]
    complete = complete and len(frames) == len(rows)
    tiling = [line.split()[1:] for line in lines if line.startswith('TILING ')]
    tile_caps = tuple(map(int, tiling[0])) if tiling else (512, 512)
    results = []
    for fields in frames:
        _, number, width, height, image_id, views, hr = fields
        index = int(number)
        row = rows[index]
        source = np.asarray(Image.open(row['path']).convert('RGBA'))
        if source.shape[:2] != (int(height), int(width)):
            raise ValueError('Engine dimensions differ from input')
        checks = []
        view = 0
        for y in range(0, int(height), 580):
            for x in range(0, int(width), 780):
                path = engine_root / f'captures/{index:04}-{view:02}.png'
                if path.is_file() and path.stat().st_size:
                    captured = np.asarray(Image.open(path).convert('RGBA'))
                    check=verify_view(source, captured, x, y, tile_caps)
                    check.update(capture=path.relative_to(engine_root).as_posix(),capture_sha256=digest(path))
                    checks.append(check)
                view += 1
        passed = hr == '00000000' and len(checks) == int(views) and all(r['mismatch_pixels'] == 0 for r in checks)
        results.append(dict(label=row['label'], frames_loaded=bool(int(image_id)), image_id=int(image_id), views=int(views),
                            hresult=hr, passed=passed, pixel_checks=checks))
        if (index+1) % 50 == 0:
            print(f'Pixel checked {index+1}/{len(rows)}', flush=True)
    corruption_checks=[]
    if args.self_test:
        for index, name in [(1,'black_rectangle_on_transparent_asset'), (0,'red_blue_channel_swap')]:
            source=np.asarray(Image.open(rows[index]['path']).convert('RGBA'))
            captured=np.asarray(Image.open(engine_root/f'captures/{index:04}-00.png').convert('RGBA')).copy()
            if index==1:
                captured[200:230,200:230,:3]=0
            else:
                captured[16:58,16:58,:3]=captured[16:58,16:58,[2,1,0]]
            detected=verify_view(source,captured,0,0,tile_caps)['mismatch_pixels']
            if detected<900:
                raise ValueError(f'Corruption escaped detection: {name}')
            corruption_checks.append(dict(case=name,corrupt_pixels_detected=detected,passed=True))
    report = dict(frames=len(rows), engine_run_complete=complete,
                  passed=sum(r['passed'] for r in results), failed=sum(not r['passed'] for r in results),
                  gfx_sha256=digest(gfx), compiler_sha256=compiler_sha,
                  wrapper_sha256=wrapper_sha, engine_caps=lines[0] if lines else '',
                  preserved_capture_root=str(engine_root), sampling_model='GFX one-texture half-texel UV extent / tiled quad path v2',
                  gfx_tile_caps=tile_caps,
                  pixel_format_upload=next((line.split()[1] for line in lines if line.startswith('PIXEL_FORMAT ')), 'BGRA32'),
                  corruption_checks=corruption_checks,
                  client_modified=False, desktop_resolution_modified=False,
                  limitations=['raw BGRA32/BGR24 upload; client DIMG loader not exercised',
                               'native 1200x900 GPU target; 800x600 logical image sizes are unchanged in this probe',
                               'two-pixel outer raster edge band excluded from comparison',
                               'does not verify game widget layout, click regions, animation timing or art clarity'],
                  results=results)
    (args.output / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({k: v for k, v in report.items() if k != 'results'}, ensure_ascii=False), flush=True)
    if not complete or report['failed']:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
