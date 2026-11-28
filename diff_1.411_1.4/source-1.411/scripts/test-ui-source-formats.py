"""Compare exported PNG pixels against original native DIMG plane bytes.

This detects incorrect BGR24 interpretation even when a PNG upload test passes.
Requires Pillow, numpy, pefile and unicorn (for the shared independent parser).
Keeps old sources and allows explicit, separately stored corrections.
"""
import argparse
import csv
import hashlib
import importlib.util
import json
from pathlib import Path

import numpy as np
from PIL import Image


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def child(root, relative):
    path = (root/relative).resolve()
    if root.resolve() not in path.parents:
        raise ValueError('Input path leaves its root')
    return path


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source', type=Path, required=True)
    p.add_argument('--inventory', type=Path, required=True)
    p.add_argument('--corrections', type=Path)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    if a.output.exists():
        raise ValueError('Preserve earlier results; use a new output file')
    for root in [a.source, *([a.corrections] if a.corrections else [])]:
        if root.resolve() in a.output.resolve().parents:
            raise ValueError('Write reports separately from source images')
    spec = importlib.util.spec_from_file_location('native_loader_probe', Path(__file__).with_name('test-client-dimg-loader.py'))
    parser = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(parser)
    cache, results, identities = {}, [], set()
    with a.inventory.open(encoding='utf-8-sig', newline='') as stream:
        rows = list(csv.DictReader(stream))
    for row in rows:
        category, resource = row['类别'], row['原资源']
        key = (category, resource)
        identity = (category, row['原路径'])
        if identity in identities:
            raise ValueError('Duplicate frame identity')
        identities.add(identity)
        if key not in cache:
            folder = '原始IMG' if category == '原版逐帧PNG' else '当前覆盖IMG'
            raw = child(a.source, Path(folder)/resource)
            cache[key] = parser.parse_direct(raw.read_bytes())
        frame = cache[key]['frames'][int(row['帧序'])]
        original = child(a.source, Path(category)/row['原路径'])
        if sha(original) != row['原图SHA256']:
            raise ValueError('Original PNG was overwritten or changed')
        chosen = original
        if a.corrections:
            correction = child(a.corrections, Path(category)/row['原路径'])
            if correction.is_file():
                chosen = correction
        png = np.asarray(Image.open(chosen).convert('RGBA'))
        if row['放置'] == 'canvas':
            x, y = int(row['原x']), int(row['原y'])
            png = png[y:y+frame['height'], x:x+frame['width']]
        if png.shape != (frame['height'], frame['width'], 4):
            raise ValueError('PNG crop differs from the native frame geometry')
        mode = frame['mode']
        if mode == 8:
            encoded = {'packed': np.ascontiguousarray(png[:,:,[2,1,0,3]]).tobytes()}
        elif mode == 16:
            encoded = {'packed': np.ascontiguousarray(png[:,:,[2,1,0]]).tobytes()}
        else:
            rgba = png.astype(np.uint16)
            rgb = ((rgba[:,:,0]>>3)<<11)|((rgba[:,:,1]>>2)<<5)|(rgba[:,:,2]>>3)
            encoded = {'rgb565': rgb.astype('<u2').tobytes(),
                       'alpha32': ((rgba[:,:,3]*32+127)//255).astype(np.uint8).tobytes()}
        matches = {name: encoded[name] == data for name, data in frame['planes'].items()}
        opaque = mode != 16 or bool(np.all(png[:,:,3] == 255))
        results.append(dict(category=category, resource=resource, path=row['原路径'], frame=int(row['帧序']),
                            mode=mode, original_sha256=sha(original), chosen_sha256=sha(chosen),
                            corrected=chosen != original, plane_matches=matches,
                            opaque_bgr24=opaque, passed=all(matches.values()) and opaque))
    report = dict(frames=len(results), passed=sum(r['passed'] for r in results),
                  corrected=sum(r['corrected'] for r in results),
                  failures=[r for r in results if not r['passed']], results=results,
                  limitations=['native file planes compared to PNG frame crops; no UI layout or visual-quality assertion'])
    a.output.parent.mkdir(parents=True, exist_ok=True)
    a.output.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({k:report[k] for k in ('frames', 'passed', 'corrected', 'failures')}, ensure_ascii=False))
    if report['failures']:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
