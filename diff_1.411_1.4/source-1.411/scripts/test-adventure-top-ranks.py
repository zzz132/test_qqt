"""Independent checks for the animated 39/40 top-rank resources.

Verifies the shipped DIMG/index/manifest closed loop, that frame 0 is the
approved base art, that 31..38 never changed, and that the profile PYC patch is
a minimal, idempotent fragment replacement.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import sys

from PIL import Image
import numpy as np

ROOT = Path(__file__).resolve().parents[1]
RES = ROOT / 'internal/game/adventureicons/resources'
NATIVE = ROOT / 'assets/art/adventure-ranks/native'
RETAINED = {
    31: 'a766df056e40d69693953e7dbb6eeb15373cb2ab2d1e0fe05524d842c11fb2f8',
    32: '090ebac38b2e7a47a7e25e4bf74190007151cbde5e1635cee4fd9d69e029fbb9',
    33: '4cbf3adbf283a503572f348eb2305818c56dd16859ac5fb6e70c6e31122f6c5a',
    34: '3b1fef2f0f464680f40b5f6f6a21b257b4abf96b24206a95c4a602ea5178c0d4',
    35: '710a953c7d617f303a50f6273077849d70e2c52bf5ed81081977569d81e33ade',
    36: '4aea2ba99187d176dc3eb4df4d3cb0685e95d621f6047413327e56334f95afdd',
    37: '611b888c50c7e65f2ecfb778f87c9ae45d797b24190d51b48d064c3f0f709aff',
    38: '1fbbc4ff4fd071018e990e898d37d33e33e2298db7f17b3a411c08d9a1285dca',
}
FRAMES = 8


def sha(data):
    return hashlib.sha256(data).hexdigest()


def parse_dimg(data):
    assert data[:8] == b'QQF\x1aDIMG', 'not a DIMG'
    version, header_size, count, directions, _, _, cw, ch = struct.unpack_from('<8I', data, 8)
    assert (version, header_size, directions, cw, ch) == (0x10000, 24, 1, 25, 25), hex(version)
    at, frames = 40, []
    for _ in range(count):
        _, x, y, mode, w, h, stride = struct.unpack_from('<Iii4I', data, at)
        at += 28
        assert (x, y, mode, w, h, stride) == (0, 0, 3, 25, 25, 50)
        plane = data[at:at + w * h * 2]
        at += w * h * 2
        alpha = data[at:at + w * h]
        at += w * h
        frames.append((plane, alpha))
    assert at == len(data), (at, len(data))
    return frames


def native_key(plane, alpha):
    return sha(b'QQTHDS01' + struct.pack('<3I', 3, 25, 25) + plane + alpha)


def encode_plane(rgba):
    px = np.asarray(rgba).astype(np.uint16)
    rgb = ((px[:, :, 0] >> 3) << 11) | ((px[:, :, 1] >> 2) << 5) | (px[:, :, 2] >> 3)
    plane = rgb.astype('<u2').tobytes()
    alpha = ((px[:, :, 3] * 32 + 127) // 255).astype(np.uint8).tobytes()
    return plane, alpha


def load_index(path):
    data = path.read_bytes()
    assert data[:8] == b'QQTHDIM1'
    count = struct.unpack_from('<I', data, 8)[0]
    assert len(data) == 12 + count * 80
    return {data[12 + i * 80:12 + i * 80 + 32]: data[12 + i * 80:12 + (i + 1) * 80] for i in range(count)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ui', type=Path, help='installed uiMain.pyc for the patch check')
    parser.add_argument('--pytools', type=Path, help='site-packages holding xdis')
    parser.add_argument('--candidate', type=Path, help='staged candidate directory')
    args = parser.parse_args()

    manifest = json.loads((RES / 'manifest.json').read_text(encoding='utf-8'))
    assert manifest['schema_version'] == 2
    assert manifest['levels'] == list(range(31, 41))
    index = load_index(RES / 'res/qqt-hd/index.bin')
    referenced = {'res/qqt-hd/index.bin'}
    keys = {}
    for level in manifest['levels']:
        rel = 'object/ui/level/adventure/%03d.img' % level
        data = (RES / rel).read_bytes()
        assert sha(data) == manifest['files'][rel], rel
        frames = parse_dimg(data)
        want = FRAMES if level >= 39 else 1
        assert len(frames) == want == manifest['frames'][str(level)], (level, len(frames))
        if level in RETAINED:
            assert sha(data) == RETAINED[level], 'retained badge changed: %d' % level
        alpha0 = frames[0][1]
        for i, (plane, alpha) in enumerate(frames):
            assert alpha == alpha0, 'frame %d of %d moved the silhouette' % (i, level)
            assert set(alpha) <= {0, 32}, 'alpha halo'
            mask = np.frombuffer(alpha, dtype=np.uint8).reshape(25, 25)
            assert not mask[0].any() and not mask[-1].any() and not mask[:, 0].any() and not mask[:, -1].any()
            key = native_key(plane, alpha)
            record = index.get(bytes.fromhex(key))
            assert record is not None, 'missing HD record for %d frame %d' % (level, i)
            lw, lh, dw, dh = struct.unpack_from('<4I', record, 32)
            assert (lw, lh, dw, dh) == (25, 25, 50, 50)
            digest = record[48:].hex()
            plane_path = 'res/qqt-hd/pixels/%s.bin' % digest
            blob = (RES / plane_path).read_bytes()
            assert blob[:8] == b'QTHDPIX1' and len(blob) == 16 + 50 * 50 * 4 and sha(blob) == digest
            referenced.add(plane_path)
            assert key not in keys, 'native key collision %d/%d' % (level, i)
            keys[key] = (level, i)
        referenced.add(rel)
        if level >= 39:
            base = Image.open(NATIVE / ('%03d.png' % level)).convert('RGBA')
            assert base.size == (25, 25)
            plane, alpha = encode_plane(base)
            assert (plane, alpha) == frames[0], 'frame 0 is not the approved base'
            assert manifest['frames'][str(level)] == FRAMES
    assert set(manifest['files']) == referenced, (
        set(manifest['files']) ^ referenced)
    assert len(index) == 8 + 2 * FRAMES, len(index)
    print('PASS: %d frames on one silhouette, %d HD records, manifest closed over %d files'
          % (8 + 2 * FRAMES, len(index), len(referenced)))

    if args.ui:
        sys.path.insert(0, str(args.pytools))
        import importlib.util
        spec = importlib.util.spec_from_file_location(
            'profile_patch', ROOT / 'scripts/patch-adventure-profile-frames.py')
        patch = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(patch)
        before = patch.read_payload(args.ui)
        after = patch.animate(before)
        assert after != before and patch.animate(after) == after
        inserted = after[len(before):] if after.startswith(before) else None
        assert after.replace(patch.FRAMES, b'', 1) == before, 'fragment replacement touched other bytes'
        if args.candidate:
            staged = patch.read_payload(args.candidate / 'uiMain.pyc')
            assert staged == after, 'candidate PYC payload differs from the reviewed fragment'
            meta = json.loads((args.candidate / 'manifest.json').read_text(encoding='utf-8'))
            assert meta['installs_into_input'] is False and meta['preserved_outside_fragment'] is True
            assert sha((args.candidate / 'uiMain.pyc').read_bytes()) == meta['after_sha256']
            print('PASS: candidate uiMain.pyc carries only the %d-byte fragment insertion'
                  % meta['added_bytes'])
    return 0


if __name__ == '__main__':
    sys.exit(main())
