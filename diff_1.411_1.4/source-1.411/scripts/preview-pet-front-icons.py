"""Build approved pet icon resources and before/after sheets from local sources.

Never writes to a client. --resource-output explicitly regenerates the Go inputs.
The before view reproduces qqt-pet-card-art, including its six authored overrides.
"""
import argparse
import base64
import csv
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import struct
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
CACHE = ROOT / 'build-assets/resource-cache'
NEAREST = Image.Resampling.NEAREST


def sha(data):
    return hashlib.sha256(data).hexdigest()


def module(name):
    spec = importlib.util.spec_from_file_location(name, ROOT / 'scripts' / name)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def decode(data, index=0):
    """Decode the selected DIMG frame, retaining its canvas and HD content key."""
    assert data[:8] == b'QQF\x1aDIMG'
    count, directions = struct.unpack_from('<2I', data, 16)
    assert count and directions and count % directions == 0
    canvas = struct.unpack_from('<2I', data, 32)
    offset = 40
    for frame in range(count):
        marker, x, y, mode = struct.unpack_from('<IiiI', data, offset)
        assert marker == 0
        offset += 16
        if mode == 0:
            continue
        w, h, stride = struct.unpack_from('<3I', data, offset)
        offset += 12
        bpp = {1: 2, 3: 3, 8: 4, 16: 3, 0x11000000: 3}[mode]
        raw = data[offset:offset + w*h*bpp]
        offset += len(raw)
        if frame != index or not w or not h:
            continue
        assert len(raw) == w*h*bpp
        if mode == 8:
            im = Image.frombytes('RGBA', (w, h), raw, 'raw', 'BGRA')
        elif mode == 16:
            im = Image.frombytes('RGB', (w, h), raw, 'raw', 'BGR').convert('RGBA')
        else:
            pixels = []
            for i in range(w*h):
                v = struct.unpack_from('<H', raw, i*2)[0]
                a = 255 if mode == 1 else (min(32, raw[w*h*2+i])*255+16)//32
                pixels.append(((v >> 11)*255//31, ((v >> 5) & 63)*255//63, (v & 31)*255//31, a))
            im = Image.new('RGBA', (w, h))
            im.putdata(pixels)
        key = sha(b'QQTHDS01' + struct.pack('<3I', mode, w, h) + raw)
        return im, canvas, (x, y), key
    raise ValueError(f'No visible frame {index}')


def zip_resource(archive, basename):
    with ZipFile(CACHE / archive) as z:
        names = [n for n in z.namelist() if n.lower().endswith('/' + basename.lower())]
        assert len(names) == 1, (archive, basename, names)
        return z.read(names[0]), names[0]


def png_data(im):
    out = io.BytesIO()
    im.save(out, format='PNG', optimize=True)
    return out.getvalue()


def data_url(im):
    return 'data:image/png;base64,' + base64.b64encode(png_data(im)).decode('ascii')


def encode_icon(im):
    """Legacy RGB565 + 0..32 alpha, including the full transparent canvas."""
    w, h = im.size
    result = bytearray(b'QQF\x1aDIMG' + struct.pack('<15I', 65536,24,1,1,0,0,w,h,0,0,0,3,w,h,w*2))
    pixels, alpha = bytearray(), bytearray()
    for y in range(h):
        for x in range(w):
            r,g,b,a = im.getpixel((x,y))
            pixels.extend(struct.pack('<H',(r>>3)<<11 | (g>>2)<<5 | b>>3))
            alpha.append((a*32+127)//255)
    return bytes(result + pixels + alpha)


def old_portrait(im):
    # Same 42px nearest-neighbour sizing, centering, matte and RGB565 as Go.
    out = Image.new('RGBA', (50, 50))
    draw = ImageDraw.Draw(out)
    draw.rectangle((1, 1, 48, 48), fill=(22, 110, 165, 255))
    draw.rectangle((3, 3, 46, 46), fill=(207, 243, 255, 255))
    w, h = im.size
    size = (42, max(1, h*42//w)) if w > h else (max(1, w*42//h), 42)
    # Go's sampler uses floor(x*source/dest), rather than Pillow's centers.
    sample = Image.new('RGBA', size)
    sample.putdata([im.getpixel((x*w//size[0], y*h//size[1])) for y in range(size[1]) for x in range(size[0])])
    out.alpha_composite(sample, ((50-size[0])//2, (50-size[1])//2))
    pixels = []
    for r, g, b, a in [out.getpixel((x, y)) for y in range(50) for x in range(50)]:
        pixels.append(((r >> 3)*255//31, (g >> 2)*255//63, (b >> 3)*255//31, (a*32+127)//255*255//32))
    out.putdata(pixels)
    return out


# Native 62px slot: this rectangle stays inside the bevel on all four sides.
# Tuple bounds use exclusive right/bottom coordinates.
SLOT_SAFE_RECT = (9, 10, 53, 52)
ICON_CANVAS = (56, 56)
ICON_ORIGIN = (3, 2)  # on_slot centers 56x56 inside its 62x60 image area.


def fit_front(im, smooth=False):
    """Contain all visible pixels inside the slot's inner face, without cropping."""
    box = im.getchannel('A').getbbox()
    assert box, 'Empty front art'
    art = im.crop(box)
    left, top, right, bottom = SLOT_SAFE_RECT
    width, height = right-left, bottom-top
    ratio = min(1, width/art.width, height/art.height)
    size = (max(1, min(width, round(art.width*ratio))),
            max(1, min(height, round(art.height*ratio))))
    if size != art.size:
        art = art.resize(size, Image.Resampling.LANCZOS if smooth else NEAREST)
    out = Image.new('RGBA', ICON_CANVAS)
    x, y = left+(width-art.width)//2, top+(height-art.height)//2
    out.alpha_composite(art, (x-ICON_ORIGIN[0], y-ICON_ORIGIN[1]))
    visible = out.getchannel('A').getbbox()
    bounds = [visible[0]+ICON_ORIGIN[0], visible[1]+ICON_ORIGIN[1],
              visible[2]+ICON_ORIGIN[0], visible[3]+ICON_ORIGIN[1]]
    assert left <= bounds[0] < bounds[2] <= right
    assert top <= bounds[1] < bounds[3] <= bottom
    return out, dict(source_visible_size=[box[2]-box[0], box[3]-box[1]],
                     fit_scale=round(ratio, 8), slot_visible_bounds=bounds,
                     safe_rect=list(SLOT_SAFE_RECT), cropped=False)


def native_icon(data):
    im, size, origin, key = decode(data)
    result = Image.new('RGBA', size)
    result.alpha_composite(im, origin)
    if result.width > 60 or result.height > 60:
        # Original card18 declares 66x66, but its artwork is only 36x44.
        # Remove excess transparent canvas so it fits the shared 60px widget.
        art = result.crop(result.getchannel('A').getbbox())
        assert art.width <= 56 and art.height <= 56
        result = Image.new('RGBA', (56, 56))
        result.alpha_composite(art, ((56-art.width)//2, (56-art.height)//2))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True, help='Read-only source of the native empty backpack grid')
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--visualization', type=Path)
    parser.add_argument('--resource-output', type=Path, help='Explicitly regenerate the embedded approved card pack')
    parser.add_argument('--check-resources', action='store_true', help='Verify the embedded pack without writing it')
    args = parser.parse_args()
    if args.check_resources and not args.resource_output:
        parser.error('--check-resources requires --resource-output')
    args.output.mkdir(parents=True, exist_ok=True)
    plan = json.loads((ROOT/'internal/game/petplan/client_card_plan.json').read_text('utf8'))['pets']
    planned = {p['card_item_id']: p for p in plan}
    catalog = json.loads((ROOT/'data/qqt_pet_catalog.json').read_text('utf8'))
    definitions = {p['pet_type_id']: p for p in catalog['definitions']}
    old_links = {p['item_id']: p for p in catalog['card_links']}
    mappings = json.loads((ROOT/'internal/game/petcatalog/pet_card_types.json').read_text('utf8'))['mappings']
    owned = module('original_pet_archives.py')
    index = json.loads((CACHE/'original-pets/index.json').read_text('utf8'))
    stage = module('stage-hd-ui.py')
    food, size, origin, _ = decode(stage.archive_reader(args.client_root)('object/ui/pet/dlg_food.img'))
    background = Image.new('RGBA', size)
    background.alpha_composite(food, origin)
    slot = background.crop((3, 0, 65, 62))
    (args.output/'native-slot.png').write_bytes(png_data(slot))
    font = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 18)
    small = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 14)
    titlefont = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 25)

    def on_slot(icon):
        assert icon.width <= 60 and icon.height <= 60
        out = Image.new('RGBA', (62, 62), '#49bfe9')
        out.alpha_composite(slot)
        out.alpha_composite(icon, ((62-icon.width)//2, (60-icon.height)//2))
        # Same number corner as the native itemNum declaration; preview value 1.
        draw = ImageDraw.Draw(out)
        f = ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', 11)
        draw.text((49, 44), '1', font=f, fill='white', stroke_width=1, stroke_fill='#345d74')
        return out

    rows, images, visual, resources = [], {}, [], {}
    for mapping in mappings:
        card, pet_type = mapping['item_id'], mapping['pet_type_id']
        item = planned.get(card, old_links.get(card))
        assert item is not None
        name = item['name']
        custom = 28079 <= card <= 28084
        group = 'hellfire' if card == 28079 else 'camel' if card == 28080 else 'felines'
        if custom:
            model = {28079: 127, 28080: 129, 28081: 132, 28082: 134, 28083: 136, 28084: 138}[card]
            source_path = f'object/pet/pet{model}_stand.img'
            source = owned.read_resource(group, source_path)
        else:
            model = definitions[pet_type]['level_4_resource_id']
            source_path = f'object/pet/pet{model}_stand.img'
            source, member = zip_resource(f'pet-model-zips/pet/pet{model}.zip', f'pet{model}_stand.img')
        if custom:
            current = native_icon(owned.read_resource(group, f'res/uiRes/icon/petcard/petcard{card}.img'))
            current_kind = '专用卡图'
        elif card in planned:
            current = old_portrait(decode(source)[0])
            current_kind = '当前生成器复现'
        else:
            original, member = zip_resource(f'item-zips/petcard/petcard{card-28000}.zip', f'petcard{card-28000}.img')
            current = native_icon(original)
            current_kind = '历史原版卡图'
        if card <= 28046:
            resource = card-28000
            archive = f'item-zips/petcard/petcard{resource}.zip'
            raw, member = zip_resource(archive, f'petcard{resource}.img')
            proposed = native_icon(raw)
            kind, frame = '原版卡图', 0
            path = f'res/uiRes/icon/petcard/petcard{resource}.img'
            provenance = f'build-assets/resource-cache/{archive}::{member}'
            model_for_front = None
        else:
            count, dirs = struct.unpack_from('<2I', source, 16)
            assert dirs == 4, (card, dirs)
            frame = count//dirs*3
            im, _, _, key = decode(source, frame)
            raw, path, model_for_front = source, source_path, model
            kind = '自制素材正面' if custom else '原版模型正面'
            if custom:
                provenance = f"build-assets/resource-cache/original-pets/{index[group][source_path]['archive']}::{index[group][source_path]['entry']}"
                # Prefer the source's real HD plane; never fabricate extra detail.
                index_path = f'feline-index-{model}.bin' if group == 'felines' else 'res/qqt-hd/index.bin'
                hd_index = owned.read_resource(group, index_path)
                entries = {hd_index[o:o+32].hex(): hd_index[o+32:o+80] for o in range(12, len(hd_index), 80)}
                if key in entries:
                    blob_key = entries[key][16:].hex()
                    hd = owned.read_resource(group, f'res/qqt-hd/pixels/{blob_key}.bin')
                    w, h = struct.unpack_from('<2I', hd, 8)
                    im = Image.frombytes('RGBA', (w, h), hd[16:], 'raw', 'BGRA')
            else:
                provenance = f'build-assets/resource-cache/pet-model-zips/pet/pet{model}.zip::{member}'
            proposed = im
        # Apply the same containment policy to original cards AND model fronts.
        # Checking only a sprite's 56px canvas let original art cover the bevel.
        proposed, fit = fit_front(proposed, smooth=custom)
        encoded = encode_icon(proposed)
        resources[f'petcard{card}.img'] = encoded
        row = dict(card_item_id=card, pet_type_id=pet_type, name=name,
                   scope='当前方案' if card in planned else '历史卡',
                   preview_only=item.get('preview_only', False), source_kind=kind,
                   source_path=path, source_container=provenance, source_sha256=sha(raw),
                   source_frame=frame, front_model_id=model_for_front,
                   current_model_id=model, current_kind=current_kind,
                   proposed_size=list(proposed.size), containment=fit, resource_sha256=sha(encoded),
                   shared_by=['宠物背包', '商城', '物品背包', '宠物图鉴'])
        rows.append(row)
        before, after = on_slot(current), on_slot(proposed)
        images[card] = (before, after)
        visual.append(dict(id=card, name=name, source=kind, scope=row['scope'],
                           before=data_url(before), after=data_url(after)))

    rows.sort(key=lambda r: r['card_item_id'])
    assert len(rows) == len({r['card_item_id'] for r in rows}) == 85
    assert sum(r['source_kind'] == '原版卡图' for r in rows) == 46
    assert sum(r['source_kind'] == '原版模型正面' for r in rows) == 33
    assert sum(r['source_kind'] == '自制素材正面' for r in rows) == 6
    if args.resource_output:
        buf = io.BytesIO()
        with ZipFile(buf, 'w') as archive:
            for name, data in sorted(resources.items()):
                info = ZipInfo(name, (2026, 11, 5, 0, 0, 0))
                info.compress_type = ZIP_DEFLATED
                archive.writestr(info, data)
        payload = dict(schema_version=1, canvas=[56,56], safe_rect=[6,8,50,50],
                       rows=rows, archive_sha256=sha(buf.getvalue()))
        files = {'resources.zip':buf.getvalue(),
                 'catalog.json':(json.dumps(payload,ensure_ascii=False,indent=2)+'\n').encode('utf8')}
        for name, data in files.items():
            target = args.resource_output/name
            if args.check_resources:
                if not target.is_file() or target.read_bytes() != data:
                    raise ValueError('Approved pet card resource differs: '+str(target))
            else:
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(data)
    (args.output/'containment.json').write_text(json.dumps(dict(
        safe_rect=list(SLOT_SAFE_RECT), checked=len(rows), overflow_count=0,
        cropped_count=0, scaled_down_count=sum(r['containment']['fit_scale'] < 1 for r in rows),
        rows=[dict(card_item_id=r['card_item_id'], **r['containment']) for r in rows]),
        ensure_ascii=False, indent=2)+'\n', 'utf8')
    (args.output/'mapping.json').write_text(json.dumps(dict(schema_version=1, review_only=True, rows=rows), ensure_ascii=False, indent=2)+'\n', 'utf8')
    with (args.output/'mapping.csv').open('w', encoding='utf-8-sig', newline='') as handle:
        columns = ['card_item_id','pet_type_id','name','scope','source_kind','source_path','source_frame','front_model_id','source_container','source_sha256']
        writer = csv.DictWriter(handle, fieldnames=columns, extrasaction='ignore')
        writer.writeheader()
        writer.writerows(rows)
    lines = ['# 宠物正面卡图对应表（预览方案）', '',
             '共85张，含原版卡图46张、原版模型正面33张和自制素材正面6张。当前方案69张，历史卡16张。', '',
             '当前对照按现有生成器与专用资源重现；本预览未安装到客户端。背包、商城、物品背包、图鉴共用同一候选卡图。', '',
             '正面图统一限制在62×62格子的内侧安全区域 `(9,10)～(53,52)`（右、下坐标不包含），可见范围最多44×42像素。收去透明边后按比例缩小并居中，小图保持原尺寸。逐张核对可见像素均在内框以内。', '',
             '原版卡图保留其自身设计，包括早期卡片自带的彩框，不额外生成蓝色内框。模型补图使用方向3（从0起算，即第4方向），统一输出56×56透明画布；自制宠物优先使用已校验的对应高清正面帧。完整边界数据见 containment.json。', '',
             '| 卡片ID | 宠物类型ID | 名称 | 范围 | 正面来源 | 原版卡图/模型 | 帧索引 |',
             '| --- | --- | --- | --- | --- | --- | --- |']
    for row in rows:
        lines.append(f"| {row['card_item_id']} | {row['pet_type_id']} | {row['name']} | {row['scope']} | {row['source_kind']} | {Path(row['source_path']).name} | {row['source_frame']} |")
    (args.output/'mapping.md').write_text('\n'.join(lines)+'\n', 'utf8')

    page_size = 28
    pages = (len(rows) + page_size - 1) // page_size
    for page in range(pages):
        sheet = Image.new('RGB', (1120, 1500), '#edf5f8')
        draw = ImageDraw.Draw(sheet)
        draw.text((24, 16), f'宠物正面卡图对照 · {page+1}/{pages}', font=titlefont, fill='#143c50')
        draw.text((24, 54), '左：当前构建卡图   右：正面方案   ·   原版背包格子 / 离线预览', font=small, fill='#3b6173')
        for i, row in enumerate(rows[page*page_size:(page+1)*page_size]):
            x, y = 20 + i%4*276, 94 + i//4*198
            draw.text((x, y), f"{row['card_item_id']} {row['name']}", font=font, fill='#143c50')
            for column, icon in enumerate(images[row['card_item_id']]):
                sheet.paste(icon.resize((124,124), NEAREST), (x+column*132,y+30))
            draw.text((x+6,y+158), '当前', font=small, fill='#526c78')
            draw.text((x+142,y+158), row['source_kind'], font=small, fill='#275e5f')
        sheet.save(args.output/f'comparison-{page+1}.png', optimize=True)
    # Exact native 4x3 empty-grid background, populated with the reference's pets.
    sample = [28045,28044,28042,28041,28040,28034,28033,28031,28029,28028,28026,28025]
    native = Image.new('RGBA', size, '#49bfe9')
    native.alpha_composite(background)
    for i, card in enumerate(sample):
        native.alpha_composite(images[card][1], (3+i%4*62, i//4*62))
    native = native.crop((0, 0, 254, 186))
    native.resize((762,558), NEAREST).save(args.output/'backpack-reference.png', optimize=True)
    if args.visualization:
        ordered = sample + [r['card_item_id'] for r in rows if r['card_item_id'] not in sample]
        by_id = {r['id']: r for r in visual}
        payload = dict(rows=[by_id[card] for card in ordered], reference=data_url(native))
        template = Path(__file__).with_suffix('.html').read_text('utf8')
        assert template.count('__PET_REVIEW_DATA__') == 1
        html = template.replace('__PET_REVIEW_DATA__', json.dumps(payload, ensure_ascii=False).replace('</','<\\/'))
        assert len(html.encode('utf8')) < 1000000
        args.visualization.parent.mkdir(parents=True, exist_ok=True)
        args.visualization.write_text(html, 'utf8')
    print(json.dumps(dict(cards=len(rows), original_cards=46, original_front_frames=33, authored_front_frames=6,
                          sheets=pages, output=str(args.output.resolve())), ensure_ascii=False))


if __name__ == '__main__':
    main()
