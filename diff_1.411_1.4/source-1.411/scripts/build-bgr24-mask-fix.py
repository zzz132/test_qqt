"""Recover the original BGR24 profile mask and stage a reversible color fix.

Preserves the installed canvas, frame offsets and dimensions. Stores recovered
source/candidates separately; does not change the original exports or client.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import struct

import numpy as np
from PIL import Image

RESOURCE = 'object/ui/guideBar/player/mask_demo.img'
ORIGINAL_SHA = 'f14a6b1183c9d4f0d3302c92f4503ff7654345667faec4b6a56ddfa569988cea'


def digest(data):
    return hashlib.sha256(data).hexdigest()


def descriptor(data):
    if data[:8] != b'QQF\x1aDIMG' or len(data) < 68:
        raise ValueError('Not DIMG')
    fields = struct.unpack_from('<8I', data, 8)
    frame = struct.unpack_from('<7I', data, 40)
    if fields[:4] != (0x10001, 24, 1, 1) or frame[:4] != (0, 0, 0, 16):
        raise ValueError('Expected one BGR24 frame at canvas origin')
    width, height = frame[4:6]
    if not 0 < width <= 16384 or not 0 < height <= 16384 or len(data) != 68+width*height*3:
        raise ValueError('Invalid tightly packed BGR24 payload')
    if fields[4:6] != (0, 0) or fields[6:] != (width, height):
        raise ValueError('Mask must exactly fill its canvas')
    return fields, frame


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--original', type=Path, required=True)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    args = parser.parse_args()
    args.out = args.out.resolve()
    if args.out.exists():
        raise ValueError('Use a new folder to preserve earlier materials')
    if args.client_root.resolve() in args.out.parents or args.out in args.client_root.resolve().parents:
        raise ValueError('Stage outside the player client')
    original = args.original.read_bytes()
    if digest(original) != ORIGINAL_SHA:
        raise ValueError('Original mask differs from the byte-verified source')
    original_fields, original_frame = descriptor(original)
    if original_frame[4:6] != (99, 99):
        raise ValueError('Unexpected original mask size')
    installed = args.client_root/RESOURCE
    previous = installed.read_bytes()
    current_fields, current_frame = descriptor(previous)
    source = Image.frombytes('RGB', original_frame[4:6], original[68:], 'raw', 'BGR').convert('RGBA')
    if source.convert('RGB').tobytes('raw', 'BGR') != original[68:]:
        raise ValueError('Original BGR pixels changed during PNG conversion')
    recovered = source.resize(current_frame[4:6], Image.Resampling.NEAREST)
    spec = importlib.util.spec_from_file_location('encoder', Path(__file__).with_name('build-hd-ui-overrides.py'))
    encoder = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(encoder)
    pixels = encoder.encode_pixels(recovered, 16)
    if pixels != recovered.convert('RGB').tobytes('raw', 'BGR'):
        raise ValueError('BGR24 encoder changed colors/channel order')
    header = bytearray(previous[:68])
    # File stride is ignored by the client; correct it for external decoders.
    struct.pack_into('<I', header, 64, recovered.width*3)
    payload = bytes(header)+pixels
    fields, frame = descriptor(payload)
    if fields != current_fields or frame[:6] != current_frame[:6]:
        raise ValueError('Mask logical geometry changed')
    args.out.mkdir(parents=True)
    target = args.out/'payload'/RESOURCE
    target.parent.mkdir(parents=True)
    target.write_bytes(payload)
    raw = args.out/'original_img'/RESOURCE
    raw.parent.mkdir(parents=True)
    raw.write_bytes(original)
    relative = RESOURCE[:-4]+'__frame00.png'
    records = []
    for variant, image in [('source_png', source),
                           ('HD_2x', source.resize((198,198), Image.Resampling.NEAREST)),
                           ('HD_1_5x', source.resize((149,149), Image.Resampling.NEAREST))]:
        path = args.out/variant/relative
        path.parent.mkdir(parents=True)
        image.save(path)
        with Image.open(path) as opened:
            if opened.mode != 'RGBA' or np.any(np.asarray(opened)[:,:,3] != 255):
                raise ValueError('BGR24 is opaque; PNG acquired transparency')
        records.append(dict(variant=variant, path=path.relative_to(args.out).as_posix(),
                            size=list(image.size), sha256=digest(path.read_bytes())))
    before = Image.frombytes('RGB', current_frame[4:6], previous[68:], 'raw', 'BGR').convert('RGBA')
    before.save(args.out/'before_native_decode.png')
    recovered.save(args.out/'after_native_decode.png')
    manifest = dict(schema_version=1, source_revision='BGR24 profile mask recovered from original packed bytes',
                    anchor=dict(client_exe_sha256=digest((args.client_root/'Client.exe').read_bytes()),
                                qqtsection_sha256=digest((args.client_root/'QQTSection.dll').read_bytes())),
                    files=[dict(path=RESOURCE, sha256=digest(payload), previous_sha256=digest(previous))])
    (args.out/'manifest.json').write_text(json.dumps(manifest, indent=2), encoding='utf-8')
    provenance = dict(original_sha256=digest(original), installed_previous_sha256=digest(previous),
                      output_sha256=digest(payload), original_size=list(source.size),
                      installed_size=list(recovered.size), geometry_preserved=True,
                      source_decoder='DIMG 0x10001 / flag 0x10: tightly packed BGR24, opaque',
                      method='recover original RGB bytes; nearest pixel-mask scaling',
                      outputs=records, limitations=['game/profile mask use needs manual verification'])
    (args.out/'provenance.json').write_text(json.dumps(provenance, indent=2), encoding='utf-8')
    shutil.copy2(Path(__file__).with_name('install-incremental-client-patch.ps1'), args.out/'install.ps1')
    print(json.dumps(provenance))


if __name__ == '__main__':
    main()
