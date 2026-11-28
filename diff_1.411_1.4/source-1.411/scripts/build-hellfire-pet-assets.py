"""Deterministically slice approved atlases and encode native + 2x pet planes.

Does not generate/redesign artwork. Original imagegen atlases remain untouched.
Requires Pillow and numpy; use only after reviewing the source atlases.
"""
import hashlib
import json
from pathlib import Path
import struct

import numpy as np
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / 'assets/hellfire-dragon-pet-20261003'
PAYLOAD = ROOT / '.cache/original-pet-generation/hellfire'
STAGES = [('young', 126, (24, 28)), ('growth', 127, (48, 45)), ('adult', 128, (96, 90))]
# Retain the approved pre-reduction normalization, then scale each rounded
# native frame to 80%. Both native/HD pixels still come from the source atlas.
PRE_REDUCTION_LIMITS = {'young': (24, 28), 'growth': (60, 56), 'adult': (120, 112)}
VISIBLE_SCALE_PERCENT = 80


def sha(data):
    return hashlib.sha256(data).hexdigest()


def frames(atlas, close_left_loop=False):
    image = Image.open(atlas).convert('RGBA')
    if image.size != (1536, 1024):
        raise ValueError('Unexpected atlas size: ' + str(atlas))
    alpha = np.asarray(image)[:, :, 3]
    energy = np.count_nonzero(alpha >= 32, axis=1)
    cuts = [0]
    for low, high in [(230, 300), (475, 550), (720, 790)]:
        gap = low + int(np.argmin(energy[low:high]))
        if energy[gap] != 0:
            raise ValueError('Sprite rows overlap: ' + str(atlas))
        cuts.append(gap)
    cuts.append(1024)
    output = []
    for row in range(4):
        column_energy = np.count_nonzero(alpha[cuts[row]:cuts[row+1], :] >= 32, axis=0)
        columns = [0]
        for boundary in range(1, 6):
            low, high = boundary*256-32, boundary*256+32
            gap = low + int(np.argmin(column_energy[low:high]))
            if column_energy[gap] != 0:
                raise ValueError('Sprite columns overlap: ' + str(atlas))
            columns.append(gap)
        columns.append(1536)
        for col in range(6):
            # The last left-facing generated follow pose touches the outside
            # edge. Close that movement loop with its complete first pose;
            # never ship the cropped tail or invent pixels to repair it.
            if close_left_loop and row == 2 and col == 5:
                first, rect = output[row*6]
                output.append((first.copy(), list(rect)))
                continue
            cell = image.crop((columns[col], cuts[row], columns[col+1], cuts[row+1]))
            a = np.asarray(cell)[:, :, 3]
            ys, xs = np.where(a >= 32)
            if not len(xs) or (col == 0 and min(xs) < 2) or (col == 5 and max(xs) >= cell.width-2):
                raise ValueError('Empty/clipped sprite column: ' + str(atlas))
            bbox = (max(0, int(min(xs))-2), max(0, int(min(ys))-2),
                    min(cell.width, int(max(xs))+3), min(cell.height, int(max(ys))+3))
            output.append((cell.crop(bbox), [columns[col]+bbox[0], cuts[row]+bbox[1],
                                           columns[col]+bbox[2], cuts[row]+bbox[3]]))
    return output


def canonical(image):
    pixels = np.asarray(image).copy()
    # Canonicalize imperceptible alpha noise and invisible RGB, preserving the
    # approved silhouette/shading and original source PNGs.
    pixels[pixels[:, :, 3] < 4] = 0
    return Image.fromarray(pixels)


def encode(images, mode=8, canvas=(100, 100), offsets=None, directions=4):
    version = 0x10001 if mode == 8 else 0x10000
    data = bytearray(b'QQF\x1aDIMG' + struct.pack('<8I', version, 24, len(images), directions, 0, 0, *canvas))
    keys = []
    for number, image in enumerate(images):
        pixels = np.asarray(image)
        w, h = image.size
        x, y = offsets[number] if offsets else (0, 0)
        stride = (w * 4 + 7) & ~7 if mode == 8 else w * 2
        data.extend(struct.pack('<Iii4I', 0, x, y, mode, w, h, stride))
        if mode == 8:
            plane = pixels[:, :, [2, 1, 0, 3]].tobytes()
        else:
            p = pixels.astype(np.uint16)
            rgb = ((p[:, :, 0] >> 3) << 11) | ((p[:, :, 1] >> 2) << 5) | (p[:, :, 2] >> 3)
            plane = rgb.astype('<u2').tobytes() + ((p[:, :, 3] * 32 + 127) // 255).astype(np.uint8).tobytes()
        data.extend(plane)
        keys.append(sha(b'QQTHDS01' + struct.pack('<3I', mode, w, h) + plane))
    return bytes(data), keys


def main():
    PAYLOAD.mkdir(parents=True, exist_ok=True)
    manifest_path = PAYLOAD / 'manifest.json'
    previous_files = (json.loads(manifest_path.read_text(encoding='utf-8'))['files']
                      if manifest_path.exists() else {})
    records, files, index = [], {}, {}
    previews, animations, portraits = [], [], []

    def write(relative, data):
        path = PAYLOAD / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        files[relative] = sha(data)

    def hd_plane(key, image, logical):
        blob = b'QTHDPIX1' + struct.pack('<2I', *image.size) + np.asarray(image)[:, :, [2, 1, 0, 3]].tobytes()
        digest = sha(blob)
        record = bytes.fromhex(key) + struct.pack('<4I', *logical, *image.size) + bytes.fromhex(digest)
        if key in index and index[key] != record:
            raise ValueError('Conflicting HD upload key')
        index[key] = record
        write('res/qqt-hd/pixels/' + digest + '.bin', blob)

    for stage, model, limit in STAGES:
        sources = ({action: 'young_ball_'+action+'.png' for action in ('stand', 'walk')}
                   if stage == 'young' else
                   {'stand': 'approved_growth_stand.png', 'walk': 'growth_walk.png'}
                   if stage == 'growth' else
                   {action: 'majestic_adult_'+action+'.png' for action in ('stand', 'walk')})
        source = {action: frames(ART / 'source' / name,
                                close_left_loop=stage == 'adult' and action == 'walk')
                  for action, name in sources.items()}
        # Preserve the approved second-stage proportions and double the
        # previously rounded native sizes. The newly designed majestic adult
        # has its own shared stand/walk scale within the requested 120x112.
        base_limit = (30, 34) if stage == 'growth' else PRE_REDUCTION_LIMITS[stage]
        factor = 2 if stage == 'growth' else 1
        scale = min(base_limit[0] / max(f.width for group in source.values() for f, _ in group),
                    base_limit[1] / max(f.height for group in source.values() for f, _ in group))
        for action, group in source.items():
            native, physical, offsets = [], [], []
            for number, (frame, source_rect) in enumerate(group):
                size = (max(1, round(frame.width*scale))*factor, max(1, round(frame.height*scale))*factor)
                if stage != 'young':
                    size = tuple(max(1, (v * VISIBLE_SCALE_PERCENT + 50) // 100) for v in size)
                small = canonical(frame.resize(size, Image.Resampling.LANCZOS))
                hd = canonical(frame.resize((size[0]*2, size[1]*2), Image.Resampling.LANCZOS))
                x, y = 50-size[0]//2, 75-size[1]
                native.append(small); physical.append(hd); offsets.append((x, y))
                records.append(dict(stage=stage, model=model, action=action, frame=number,
                                    active=model != 126,
                                    direction=('right','back','left','front')[number//6], source=sources[action], source_rect=source_rect,
                                    source_frame=12 if stage == 'adult' and action == 'walk' and number == 17 else number,
                                    logical_size=list(size), native_offset=[x,y], ground_anchor=[50,75]))
            relative = 'object/pet/pet%d_%s.img' % (model, action)
            raw, keys = encode(native, offsets=offsets)
            write(relative, raw)
            for key, image, small in zip(keys, physical, native):
                hd_plane(key, image, small.size)
            if action == 'stand':
                previews.append(physical[18])
                portraits.append(group[0][0])
            else:
                animations.append(physical[18:24])

    for number, portrait in enumerate(portraits):
        # 2x card art comes from the reviewed atlas, never from an enlarged
        # low-resolution native bitmap. Normal inventory icons remain 50x50.
        hd = Image.new('RGBA', (100, 100))
        draw = ImageDraw.Draw(hd)
        draw.rectangle((2,2,97,97), fill=(22,110,165,255))
        draw.rectangle((6,6,93,93), fill=(207,243,255,255))
        thumb = portrait.copy(); thumb.thumbnail((84,84), Image.Resampling.LANCZOS)
        hd.alpha_composite(thumb, ((100-thumb.width)//2,(100-thumb.height)//2))
        small = hd.resize((50,50), Image.Resampling.LANCZOS)
        raw, keys = encode([small], mode=3, canvas=(50,50), directions=1)
        write('res/uiRes/icon/pet/pet%d.img' % STAGES[number][1], raw)
        if number == 1:
            write('res/uiRes/icon/petcard/petcard28079.img', raw)
        hd_plane(keys[0], hd, (50,50))

    write('res/qqt-hd/index.bin', b'QQTHDIM1' + struct.pack('<I',len(index)) + b''.join(index[k] for k in sorted(index)))
    (PAYLOAD/'manifest.json').write_text(json.dumps(dict(schema_version=1, pet_type_id=25914, card_item_id=28079,
        model_ids=[100,127,128], starter_model_id=100, authored_model_ids=[126,127,128],
        unused_candidate_model_ids=[126], growth_scale_from_early_approved_revision=1.6,
        visible_scale_from_previous_revision=0.8,
        visible_scale_applies_to_models=[127,128], icons_rescaled=False,
        adult_nominal_size_relative_to_growth=2, logical_caps={str(model):list(limit) for _,model,limit in STAGES},
        adult_sources={action:'majestic_adult_'+action+'.png' for action in ('stand','walk')},
        adult_source_sha256={action:sha((ART/'source'/('majestic_adult_'+action+'.png')).read_bytes()) for action in ('stand','walk')},
        approved_source_sha256=sha((ART/'source/approved_growth_stand.png').read_bytes()),
        hd_upload_keys=len(index), directions=['right','back','left','front'], frames=records, files=files),
        ensure_ascii=False, indent=2)+'\n', encoding='utf-8')

    # Remove only obsolete planes listed by the previous generated manifest.
    # Unknown files and reviewed source/rollback fixtures are never deleted.
    for relative, expected in previous_files.items():
        if relative in files or not relative.startswith('res/qqt-hd/pixels/'):
            continue
        path = PAYLOAD / relative
        if (path.suffix != '.bin' or len(path.stem) != 64 or path.is_symlink()
                or not path.resolve().is_relative_to(PAYLOAD.resolve())):
            raise ValueError('Unsafe obsolete generated plane: ' + str(path))
        if path.exists():
            if sha(path.read_bytes()) != expected:
                raise ValueError('Modified obsolete generated plane: ' + str(path))
            path.unlink()

    preview = Image.new('RGB',(780,340),(214,244,250))
    draw = ImageDraw.Draw(preview)
    for col, (image, (_, model, limit)) in enumerate(zip(previews, STAGES)):
        image = image.copy()
        preview.paste(image,(col*260+(260-image.width)//2,25+240-image.height),image)
        label = ('Unused model 126' if model == 126 else
                 'Lv %s  model %d  <= %dx%d' % (['','4-6','7-10'][col],model,*limit))
        draw.text((col*260+20,290),label,fill=(0,64,92))
    draw.text((20,315),'Shown at 2x. Lv 1-3 uses original model100; not included here.',fill=(0,64,92))
    preview.save(ART/'preview.png')
    loop=[]
    for frame in range(6):
        image=Image.new('RGBA',(780,320),(214,244,250,255))
        for col,group in enumerate(animations):
            sprite=group[frame]
            image.alpha_composite(sprite,(col*260+130-sprite.width//2,290-sprite.height))
        loop.append(image.convert('RGB'))
    loop[0].save(ART/'follow.gif',save_all=True,append_images=loop[1:],duration=120,loop=0)
    print(json.dumps(dict(frames=len(records), hd_upload_keys=len(index), logical_caps=[list(x[2]) for x in STAGES],payload_files=len(files))))


if __name__ == '__main__':
    main()
    from original_pet_archives import write_directory
    write_directory('hellfire', PAYLOAD)
