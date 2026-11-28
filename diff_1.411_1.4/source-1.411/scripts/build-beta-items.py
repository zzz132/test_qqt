#!/usr/bin/env python3
"""Build beta cosmetics from the supplied archive or square-art directory.

Game-size bubble pixels are preserved. Namecard long/short/expanded art maps
to retail stand/walk/trigger; the whole-page PNG is a preview sheet only.
Existing normalized packs are preserved. No commodity entries are created.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import struct
import sys
import zipfile
import cosmetic_layout
from set_quality_icons import black_icon, FRAME_PROVENANCE

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[1]


def build(source, output, source_directory=None, export_directory=None, square_directory=None, bubble_archive=None):
    spec = importlib.util.spec_from_file_location('authored_builder', ROOT/'scripts/build-authored-items-1.3.py')
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    files = helper.archive(bubble_archive or source) if not square_directory else {}
    catalog = json.loads((ROOT/'internal/game/authoreditems/catalog.json').read_text(encoding='utf8'))
    manifest_path = Path('internal/game/authoreditemassets/manifest.json')
    baseline = output/manifest_path if (output/manifest_path).exists() else ROOT/manifest_path
    packs = {p['item_id']: p for p in json.loads(baseline.read_text(encoding='utf8'))}
    source_hash = helper.sha((bubble_archive or source).read_bytes()) if not square_directory else ''
    source_name = (bubble_archive or source).name if not square_directory else square_directory.name
    used_sources = {}
    def supplied_image(relative):
        path=square_directory/relative
        raw=path.read_bytes()
        used_sources[path.relative_to(square_directory).as_posix()]=helper.sha(raw)
        return helper.image(raw)

    def supplied_sequence(folder, count=6):
        return [supplied_image(folder+'/frame_%03d.png'%i) for i in range(count)]

    def square_frames(folder, size):
        # The supplied artwork is used intact: only scale to the control size.
        native=supplied_sequence(folder+'/游戏尺寸/PNG序列帧')
        high=supplied_sequence(folder+'/高清/PNG序列帧')
        return ([im if im.size==size else large.resize(size,helper.Image.Resampling.LANCZOS) for im,large in zip(native,high,strict=True)],
                [im.resize((size[0]*2,size[1]*2),helper.Image.Resampling.LANCZOS) for im in high])

    supplied={}
    if source_directory:
        for metadata in source_directory.rglob('manifest.json'):
            if '__MACOSX' in metadata.parts:
                continue
            declared=json.loads(metadata.read_text(encoding='utf8'))
            sheet=helper.Image.open(next(metadata.parent.glob('*.png'))).convert('RGBA')
            w,h=declared['size']
            supplied[declared['name']]=[sheet.crop((i*w,0,(i+1)*w,h)) for i in range(declared['frame_count'])]

    def sequence(folder, count=6):
        raw = [helper.select(files, f'{folder}/PNG序列帧/frame_{i:03d}.png') for i in range(count)]
        declared = json.loads(helper.select(files, f'{folder}/manifest.json'))
        if declared['frame_count'] != count or declared['sha256'] != [helper.sha(v) for v in raw]:
            raise ValueError(f'source sequence does not match manifest: {folder}')
        result=[helper.image(v) for v in raw]
        if source_directory:
            local=supplied[folder]
            if len(local)!=count or any(a.size!=b.size or a.tobytes()!=b.tobytes() for a,b in zip(local,result)):
                raise ValueError('source directory pixels differ from pinned original: '+folder)
            return local
        return result

    for item in catalog:
        if item['item_id'] not in ((32008,) if bubble_archive else (32007, 32008, 32009)):
            continue
        members, records = {}, {}
        category, number = item['category'], item['resource_id']

        def add(relative, frames, physical):
            if export_directory and relative.startswith('object/'):
                target=export_directory/Path(relative).stem
                target.mkdir(parents=True,exist_ok=True)
                for i,frame in enumerate(physical):
                    frame.save(target/('frame_%03d.png'%i))
                physical[0].save(target/'preview.png',save_all=True,append_images=physical[1:],duration=200,loop=0)
            data = helper.encode(frames)
            members[relative] = data
            for (key, logical), frame in zip(helper.keys(data), physical, strict=True):
                assert frame.size == (logical[0]*2, logical[1]*2)
                blob = b'QTHDPIX1'+struct.pack('<2I', *frame.size)+frame.tobytes('raw', 'BGRA')
                digest = helper.sha(blob)
                record = bytes.fromhex(key)+struct.pack('<4I', *logical, *frame.size)+bytes.fromhex(digest)
                if key in records and records[key] != record:
                    raise ValueError('conflicting HD source key')
                records[key] = record
                members[f'res/qqt-hd/pixels/{digest}.bin'] = blob

        if square_directory and category in ('bg','namecard'):
            if category=='bg':
                native,high=square_frames('内测背景',(104,104))
                add(f'object/bg/bg{number}_stand.img',native,high)
                icon_name='背景'
            else:
                for folder,action,size in [('长条','stand',(307,22)),('短条','walk',(115,18)),('展开','trigger',(133,43))]:
                    native,high=square_frames('内测名片/'+folder,size)
                    add(f'object/namecard/namecard{number}_{action}.img',native,high)
                icon_name='名片'
            icon_source=supplied_image('背包道具卡片/'+icon_name+'_图标_512.png')
        elif category == 'bg':
            originals = sequence('内测背景')
            native, high = cosmetic_layout.beta_background(originals)
            add(f'object/{category}/{category}{number}_stand.img', native, high)
            icon_source = high[0]
        elif category == 'bomb':
            if bubble_archive:
                meta=json.loads(helper.select(files,'游戏46x57/manifest.json'))
                assert meta['canvas']==[46,57] and meta['frame_count']==4 and meta['origin']==[0,0]
                native=[helper.image(helper.select(files,f'游戏46x57/frames/frame_{i:03d}.png')) for i in range(4)]
                high=[helper.image(helper.select(files,f'高清512/frames/frame_{i:03d}.png')) for i in range(4)]
                assert all(im.size==(512,512) for im in high)
                for im,declared in zip(native,meta['frames'],strict=True):
                    assert helper.sha(im.tobytes())==declared['rgba_sha256']
            elif square_directory:
                # macOS ZIP extraction left mojibake folder names; identify the
                # declared canvas, never guess a directory's character encoding.
                choices={}
                for path in (square_directory/'泡泡').glob('*/manifest.json'):
                    meta=json.loads(path.read_text('utf8'))
                    choices[tuple(meta['canvas'])]=path.parent.relative_to(square_directory).as_posix()
                native=supplied_sequence(choices[(46,57)]+'/frames',4)
                high=supplied_sequence(choices[(512,512)]+'/frames',4)
            else:
                native = [helper.image(helper.select(files, f'内测泡泡-极光漫舞/游戏尺寸/frames/frame_{i:03d}.png')) for i in range(4)]
                high = [helper.image(helper.select(files, f'内测泡泡-极光漫舞/高清512/frames/frame_{i:03d}.png')) for i in range(4)]
            physical = []
            for small, large in zip(native, high, strict=True):
                assert small.size == (46, 57) and large.size in ((472,512),(512,512))
                if bubble_archive:
                    # Source build.py: HD = game * 8 + (72,28), for body AND
                    # shadow. Remove that padding then downsample uniformly.
                    # Alpha bounds fitting would distort the four poses.
                    physical.append(large.crop((72,28,440,484)).resize((92,114),helper.Image.Resampling.LANCZOS))
                    continue
                # HD source has a much larger transparent margin. Match the
                # supplied native alpha bounds instead of shrinking it twice.
                x0, y0, x1, y1 = small.getbbox()
                frame = helper.Image.new('RGBA', (92, 114))
                part = large.crop(large.getbbox()).resize(((x1-x0)*2, (y1-y0)*2), helper.Image.Resampling.LANCZOS)
                frame.alpha_composite(part, (x0*2, y0*2))
                physical.append(frame)
            add(f'object/bomb/bomb{number}_stand.img', native, physical)
            icon_source = high[0].crop(high[0].getbbox())
        elif category == 'namecard':
            for folder, action, size in [('长条', 'stand', (307, 22)), ('短条', 'walk', (115, 30)), ('展开', 'trigger', (133, 43))]:
                originals = sequence(f'内测名片/{folder}')
                native, high = cosmetic_layout.beta_namecard(originals, size, action, sequence('内测名片/展开'))
                add(f'object/{category}/{category}{number}_{action}.img', native, high)
            icon_source = high[0]
        else:
            raise ValueError(category)
        icon, icon_high = black_icon(helper.fitted(icon_source, (50, 50)),
                                    helper.fitted(icon_source, (100, 100)), category != 'bomb',
                                    center_bubble=category == 'bomb')
        add(f'res/uiRes/icon/{category}/{category}{number}.img', [icon], [icon_high])
        members['HDIndex.bin'] = b'QQTHDIM1'+struct.pack('<I', len(records))+b''.join(records[k] for k in sorted(records))
        mapped = sorted(n for n in members if n != 'HDIndex.bin')
        ini = '[batch]\r\n'+''.join(f'src{i}={n}\r\ndst{i}={n}\r\n\r\n' for i, n in enumerate(mapped, 1))+f'count={len(mapped)}\r\n'
        archive = f'{category}/{category}{number}.zip'
        destination = output/'build-assets/resource-cache/item-zips'/archive
        destination.parent.mkdir(parents=True, exist_ok=True)
        with zipfile.ZipFile(destination, 'w', compression=zipfile.ZIP_DEFLATED, compresslevel=9) as z:
            for name, data in sorted({**members, 'FilePath.ini':ini.encode('ascii')}.items()):
                entry = zipfile.ZipInfo('payload/'+name, date_time=(2026,10,22,0,0,0))
                entry.compress_type = zipfile.ZIP_DEFLATED
                entry.external_attr = 0o100644 << 16
                z.writestr(entry, data)
        packs[item['item_id']] = {'item_id':item['item_id'], 'archive':archive, 'sha256':helper.sha(destination.read_bytes()),
            'source_archive':source_name, 'source_sha256':source_hash,
            'icon_frame': FRAME_PROVENANCE,
            'files':{n:helper.sha(v) for n,v in sorted(members.items())}}
    if square_directory:
        # Pin every image actually consumed. No generated artwork or external script is run.
        source_hash=helper.sha(json.dumps(used_sources,sort_keys=True,ensure_ascii=False).encode('utf8'))
        pin=output/'assets/cosmetic-layout/beta-square-sources.json'
        pin.parent.mkdir(parents=True,exist_ok=True)
        pin.write_text(json.dumps({'source_directory':source_name,'sha256':source_hash,'files':used_sources},ensure_ascii=False,indent=2)+'\n',encoding='utf8')
        for item_id in (32007,32008,32009): packs[item_id]['source_sha256']=source_hash
    destination = output/manifest_path
    destination.parent.mkdir(parents=True, exist_ok=True)
    destination.write_text(json.dumps([packs[i['item_id']] for i in catalog], ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print('Built 32008 bubble only; set mates preserved.' if bubble_archive else 'Built 32007 background, 32008 bubble, 32009 namecard; existing packs preserved.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-archive', type=Path)
    parser.add_argument('--square-directory', type=Path)
    parser.add_argument('--bubble-archive', type=Path, help='Update only item 32008 from the reviewed bomb49 phase archive')
    parser.add_argument('--output-root', type=Path, default=ROOT)
    parser.add_argument('--source-directory', type=Path)
    parser.add_argument('--export-directory', type=Path)
    args = parser.parse_args()
    if not args.source_archive and not args.square_directory and not args.bubble_archive: parser.error('supply --source-archive, --square-directory or --bubble-archive')
    if args.bubble_archive and (args.source_archive or args.square_directory or args.source_directory): parser.error('--bubble-archive is an independent update')
    build(args.source_archive, args.output_root, args.source_directory, args.export_directory, args.square_directory, args.bubble_archive)
