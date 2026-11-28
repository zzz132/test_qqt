"""Import the approved four cats without reusing the supplier's temporary IDs.

Only deterministic image sizing/cropping/encoding is performed. Each compressed
pack is self-contained for release builds; the external art is needed only to
regenerate it. Use the supplied six-frame game sequences; preserve their 256px HD detail.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import zipfile

import numpy as np
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
from original_pet_archives import write_group
OUT = ROOT / '.cache/original-pet-generation/felines'
DIRS = ('right', 'back', 'left', 'front')
SPEC = importlib.util.spec_from_file_location('encoder', Path(__file__).with_name('build-hellfire-pet-assets.py'))
encoder = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(encoder)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def build(source):
    ghost = source / '幽糖巫喵-v2-幼年补齐-完整包/幽糖巫喵-v2-幼年补齐'
    moon = source / '绯月魅喵-v7-游戏技能放大-完整包/绯月魅喵-v7-游戏技能放大'
    twins = source / '双猫爵-v14-游戏技能放大-完整包/双猫爵-v14-游戏技能放大'
    pets = [dict(name='幽糖巫喵', card=28081, type=25916, growth=131, adult=132),
            dict(name='绯月魅喵', card=28082, type=25917, growth=133, adult=134),
            dict(name='霜月猫爵', card=28083, type=25918, growth=135, adult=136),
            dict(name='夜幕猫爵', card=28084, type=25919, growth=137, adult=138)]
    OUT.mkdir(parents=True, exist_ok=True)
    manifest = dict(schema_version=1, pets=pets, directions=DIRS, files={}, packs={}, animations=[],
                    logical_canvas=[100, 100], native_art_canvas=[128,128], physical_canvas=[256, 256],
                    timing='DIMG has no frame duration; native pet playback controls timing')
    all_files = {}
    for pet in pets:
        for stage, model in [('幼年', pet['growth']), ('成年', pet['adult'])]:
            index = {}
            files = {}
            def put(path, data):
                if path in files and files[path] != data:
                    raise ValueError('Resource collision: ' + path)
                files[path] = data

            def hd(key, image, logical):
                blob = b'QTHDPIX1' + struct.pack('<2I', *image.size) + np.asarray(image)[:, :, [2, 1, 0, 3]].tobytes()
                digest = sha(blob)
                record = bytes.fromhex(key) + struct.pack('<4I', *logical, *image.size) + bytes.fromhex(digest)
                if key in index and index[key] != record:
                    raise ValueError('Ambiguous native-to-HD frame: ' + key)
                index[key] = record
                put('res/qqt-hd/pixels/' + digest + '.bin', blob)

            for action in ['stand', 'walk']:
                base = ghost / stage if pet['card'] == 28081 else (moon / stage if pet['card'] == 28082 else twins / pet['name'] / stage)
                paths = sorted((base / '序列帧/PNG_256' / action).glob('frame_*.png'))
                count, ms = 6, (125 if action == 'stand' else 100)
                if len(paths) != 4 * count:
                    raise ValueError(f'Invalid source frames for {model}/{action}: {len(paths)}')
                smalls, physicals, offsets, hashes = [], [], [], []
                for path in paths:
                    original = path.read_bytes()
                    hashes.append(dict(path=path.relative_to(source).as_posix(), sha256=sha(original)))
                    with Image.open(path) as frame:
                        if frame.size != (256, 256) or frame.mode != 'RGBA':
                            raise ValueError('Expected transparent 256px RGBA: ' + str(path))
                        physical = frame.copy()
                    native = encoder.canonical(physical.resize((128, 128), Image.Resampling.LANCZOS))
                    # Crop both using aligned edges; retain the original canvas registration.
                    box = native.getchannel('A').getbbox()
                    if not box:
                        raise ValueError('Empty source frame: ' + str(path))
                    x0, y0, x1, y1 = box
                    # A full-resolution crop sampled from the original 256px source.
                    hd_box = (x0 * 2, y0 * 2, x1 * 2, y1 * 2)
                    smalls.append(native.crop(box)); physicals.append(physical.crop(hd_box)); offsets.append((x0 - 14, y0 - 24))
                    if action == 'stand' and len(smalls) == count * 3 + 1:
                        portrait = physical.copy()
                raw, keys = encoder.encode(smalls, offsets=offsets)
                put(f'object/pet/pet{model}_{action}.img', raw)
                for key, physical, small in zip(keys, physicals, smalls):
                    hd(key, physical, small.size)
                manifest['animations'].append(dict(model=model, action=action, frames_per_direction=count,
                    source_frame_ms=ms, source_frames=hashes, native_bytes=len(raw)))
            # UI has its own 50px single-direction icon; do not reuse a 100px world sprite.
            thumb = portrait.crop(portrait.getchannel('A').getbbox())
            thumb.thumbnail((92, 92), Image.Resampling.LANCZOS)
            icon = Image.new('RGBA', (100, 100), (207, 243, 255, 255))
            icon.alpha_composite(thumb, ((100 - thumb.width) // 2, (100 - thumb.height) // 2))
            raw, keys = encoder.encode([icon.resize((50, 50), Image.Resampling.LANCZOS)], mode=3, canvas=(50, 50), directions=1)
            put(f'res/uiRes/icon/pet/pet{model}.img', raw)
            if stage == '成年':
                put(f'res/uiRes/icon/petcard/petcard{pet["card"]}.img', raw)
            hd(keys[0], icon, (50, 50))
            # Merge each pack index at installation, so existing HD assets are preserved.
            put(f'feline-index-{model}.bin', b'QQTHDIM1' + struct.pack('<I', len(index)) + b''.join(index[k] for k in sorted(index)))
            for path, data in files.items():
                if path in all_files and all_files[path] != data:
                    raise ValueError('Cross-model collision: ' + path)
                all_files[path] = data
                manifest['files'][path] = sha(data)
            print(f'pet{model}: 6 frames/direction; {len(index)} HD frames', flush=True)
    write_group('felines', all_files, manifest)
    (OUT / 'manifest.json').write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, required=True)
    build(parser.parse_args().source)
