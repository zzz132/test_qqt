#!/usr/bin/env python3
"""Build the reviewed Satan bubble/background/namecard from supplied PNGs.

Only the three new resource archives and a manifest fragment are written.
Existing packs, catalog rows, release pins and live installations are untouched.
No archive-provided code is run. Preview durations are not game timing.
"""
import argparse
import importlib.util
import io
import json
from pathlib import Path
import struct
import sys
import zipfile

from PIL import Image

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT/'scripts'))
from satan_background_effect import background_frames
from set_quality_icons import black_icon, FRAME_PROVENANCE
spec = importlib.util.spec_from_file_location('authored_builder', ROOT/'scripts/build-authored-items-1.3.py')
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)
RESAMPLE = Image.Resampling.LANCZOS


def visible_box(frame):
    return frame.getchannel('A').point(lambda a: 255 if a >= 8 else 0).getbbox()


def bubble_frames(frames):
    boxes = [visible_box(frame) for frame in frames]
    bounds = (min(b[0] for b in boxes), min(b[1] for b in boxes),
              max(b[2] for b in boxes), max(b[3] for b in boxes))
    assert bounds == (61, 103, 451, 488), 'unreviewed bubble source geometry'
    scale = min(88/(bounds[2]-bounds[0]), 108/(bounds[3]-bounds[1]))
    size = (round((bounds[2]-bounds[0])*scale), round((bounds[3]-bounds[1])*scale))
    high = []
    for frame in frames:
        canvas = Image.new('RGBA', (92, 114))
        canvas.alpha_composite(frame.crop(bounds).resize(size, RESAMPLE),
                               ((92-size[0])//2, 112-size[1]))
        high.append(canvas)
    return [frame.resize((46, 57), RESAMPLE) for frame in high], high


def build(source, output, exports=None):
    with zipfile.ZipFile(source) as z:
        entries = {}
        for member in z.infolist():
            name = member.filename
            try:
                name = name.encode('cp437').decode('utf8')
            except UnicodeError:
                pass
            if member.is_dir() or name.startswith('__MACOSX/') or '/._' in name:
                continue
            if name in entries:
                raise ValueError('duplicate source entry: '+name)
            entries[name] = member

        def read_image(path):
            return Image.open(io.BytesIO(z.read(entries[path]))).convert('RGBA')

        def sequence(folder, count, size, frames_folder='PNG序列帧'):
            declared = json.loads(z.read(entries[folder+'/manifest.json']))
            if declared['frame_count'] != count or tuple(declared['canvas']) != size:
                raise ValueError('source sequence declaration changed: '+folder)
            frames = [read_image(f'{folder}/{frames_folder}/frame_{i:03d}.png') for i in range(count)]
            if any(frame.size != size for frame in frames):
                raise ValueError('source sequence frame size changed: '+folder)
            if count > 1 and len({frame.tobytes() for frame in frames}) != count:
                raise ValueError('source animation lost distinct frames: '+folder)
            return frames

        source_bubble = sequence('高清512', 4, (512,512), 'frames')
        bubble_native, bubble_high = bubble_frames(source_bubble)
        bubble_icon = source_bubble[0].crop(visible_box(source_bubble[0]))
        scale = min(92/bubble_icon.width, 92/bubble_icon.height)
        bubble_icon = bubble_icon.resize((round(bubble_icon.width*scale), round(bubble_icon.height*scale)), RESAMPLE)
        icon = Image.new('RGBA', (100,100))
        icon.alpha_composite(bubble_icon, ((100-bubble_icon.width)//2, (100-bubble_icon.height)//2))
        definitions = [dict(item_id=32010, category='bomb', resource_id=1005,
            actions={'stand':(bubble_native, bubble_high)}, icon=icon)]

        background_source = sequence('高清六帧/background', 6, (1000,1000))
        background_native, background_high = background_frames(read_image('高清母稿/background.png'))
        definitions.append(dict(item_id=32011, category='bg', resource_id=1003,
            actions={'stand':(background_native,background_high)},
            icon=helper.fitted(read_image('高清母稿/background_icon.png'), (100,100))))

        actions = {}
        for action, source_action, high_name, size in [
            ('stand','待机','long',(307,22)),
            ('walk','移动','short',(115,18)),
            ('trigger','触发','expanded',(133,43))]:
            # Keep supplied native pixels intact. All high planes have the
            # exact same aspect ratio and are downsampled to 2x, never stretched.
            native = sequence('素材替换目录/namecard/撒旦的微笑/'+source_action, 6, size)
            originals = sequence('高清六帧/'+high_name, 6, (size[0]*10,size[1]*10))
            high = [frame.resize((size[0]*2,size[1]*2),RESAMPLE) for frame in originals]
            actions[action] = native,high
        definitions.append(dict(item_id=32012, category='namecard', resource_id=1002,
            actions=actions, icon=helper.fitted(read_image('高清母稿/namecard_icon.png'),(100,100))))

    packs = []
    for item in definitions:
        category, number = item['category'], item['resource_id']
        members, records = {}, {}

        def add(path, native, high):
            data = helper.encode(native, (0,0))
            members[path] = data
            for (key,logical), physical in zip(helper.keys(data), high, strict=True):
                assert physical.size == (logical[0]*2,logical[1]*2)
                blob = b'QTHDPIX1'+struct.pack('<2I',*physical.size)+physical.tobytes('raw','BGRA')
                digest = helper.sha(blob)
                record = bytes.fromhex(key)+struct.pack('<4I',*logical,*physical.size)+bytes.fromhex(digest)
                if key in records and records[key] != record:
                    raise ValueError('ambiguous native/HD mapping: '+path)
                records[key] = record
                members['res/qqt-hd/pixels/'+digest+'.bin'] = blob

        for action,(native,high) in item['actions'].items():
            if category in ('bg','namecard'):
                assert all(frame.getchannel('A').getextrema()==(255,255) for frame in native+high), 'full-frame panel lost opacity'
            add(f'object/{category}/{category}{number}_{action}.img', native, high)
            if exports:
                folder = exports/f'{category}{number}_{action}'
                for kind,frames in [('native',native),('hd',high)]:
                    (folder/kind).mkdir(parents=True,exist_ok=True)
                    for i,frame in enumerate(frames):frame.save(folder/kind/f'frame_{i:03d}.png')
                    frames[0].save(folder/f'{kind}-preview.png',save_all=True,append_images=frames[1:],duration=250 if category=='bomb' else 200,loop=0,disposal=0,blend=0)
        icon, icon_high = black_icon(item['icon'].resize((50,50),RESAMPLE),
                                    item['icon'], category != 'bomb')
        add(f'res/uiRes/icon/{category}/{category}{number}.img', [icon], [icon_high])
        members['HDIndex.bin'] = b'QQTHDIM1'+struct.pack('<I',len(records))+b''.join(records[k] for k in sorted(records))
        mapped = sorted(name for name in members if name != 'HDIndex.bin')
        ini = '[batch]\r\n'+''.join(f'src{i}={name}\r\ndst{i}={name}\r\n\r\n' for i,name in enumerate(mapped,1))+f'count={len(mapped)}\r\n'
        relative = f'{category}/{category}{number}.zip'
        destination = output/'build-assets/resource-cache/item-zips'/relative
        destination.parent.mkdir(parents=True,exist_ok=True)
        with zipfile.ZipFile(destination,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
            for name,data in sorted({**members,'FilePath.ini':ini.encode('ascii')}.items()):
                entry = zipfile.ZipInfo('payload/'+name,date_time=(2026,10,26,0,0,0))
                entry.compress_type = zipfile.ZIP_DEFLATED
                entry.external_attr = 0o100644 << 16
                z.writestr(entry,data)
        packs.append(dict(item_id=item['item_id'],archive=relative,sha256=helper.sha(destination.read_bytes()),
            source_archive='泡泡/'+source.name,source_sha256=helper.sha(source.read_bytes()),
            icon_frame=FRAME_PROVENANCE,
            files={name:helper.sha(data) for name,data in sorted(members.items())}))
    output.mkdir(parents=True,exist_ok=True)
    (output/'satan-manifest-fragment.json').write_text(json.dumps(packs,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    print('Built 32010 bubble, 32011 background, 32012 namecard; manifest fragment only.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-archive',type=Path,required=True)
    parser.add_argument('--output-root',type=Path,required=True)
    parser.add_argument('--export-directory',type=Path)
    args = parser.parse_args()
    build(args.source_archive,args.output_root,args.export_directory)
