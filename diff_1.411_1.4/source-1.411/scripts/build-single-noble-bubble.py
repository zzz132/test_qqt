"""Build the approved 46x57 Singles' Day bubble for official manual grants.

Only a normalized archive, a manifest fragment and optional review PNGs are
written. Source ZIP scripts are never executed. No shop entry is created.
"""
import argparse
import importlib.util
import io
import json
from pathlib import Path
import struct
import zipfile

from PIL import Image
from set_quality_icons import quality_icon, quality_frame

ROOT = Path(__file__).resolve().parents[1]
SOURCE_SHA256 = 'dc22b37724eb13cf6a5e71ed24a4ce207d076a84628eebbbf8a5ed2ce00e7d35'
spec = importlib.util.spec_from_file_location('authored_builder', ROOT/'scripts/build-authored-items-1.3.py')
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


def build(source, output, exports=None):
    raw = source.read_bytes()
    if helper.sha(raw) != SOURCE_SHA256:
        raise ValueError('Unreviewed single-noble source archive')
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        def read(suffix):
            matches = [m for m in z.infolist() if m.filename.endswith(suffix)]
            if len(matches) != 1: raise ValueError('Ambiguous source member: '+suffix)
            return z.read(matches[0])
        native = [Image.open(io.BytesIO(read(f'/游戏尺寸/frames/frame_{i:03d}.png'))).convert('RGBA') for i in range(4)]
        hd_source = [Image.open(io.BytesIO(read(f'/高清512/frames/frame_{i:03d}.png'))).convert('RGBA') for i in range(4)]
        if any(f.size != (46,57) for f in native) or any(f.size != (512,512) for f in hd_source):
            raise ValueError('Unreviewed source frame dimensions')
        stand = helper.encode(native)
        if stand != read('/游戏尺寸/stand.img'):
            raise ValueError('Source PNGs disagree with reviewed native IMG')
    # This is the exact shared transform used by the approved comparison:
    # uniform 512-square -> 112-square; trim transparent columns only.
    high = []
    for frame in hd_source:
        scaled = frame.resize((112,112), Image.Resampling.LANCZOS)
        if scaled.crop((0,0,10,112)).getchannel('A').getbbox() or scaled.crop((102,0,112,112)).getchannel('A').getbbox():
            raise ValueError('HD transform would clip artwork')
        canvas = Image.new('RGBA',(92,114))
        canvas.alpha_composite(scaled.crop((10,0,102,112)),(0,0))
        high.append(canvas)
    if len({f.tobytes() for f in native}) != 4 or len({f.tobytes() for f in high}) != 4:
        raise ValueError('Four distinct letter phases are required')
    icon_source = hd_source[0]
    bounds = icon_source.getchannel('A').point(lambda a:255 if a>=8 else 0).getbbox()
    icon_part = helper.fitted(icon_source.crop(bounds),(92,92))
    icon = Image.new('RGBA',(100,100)); icon.alpha_composite(icon_part,(4,4))
    members, records = {}, {}
    def add(path, frames, physical):
        data = helper.encode(frames)
        members[path] = data
        for (key,logical), frame in zip(helper.keys(data),physical,strict=True):
            if frame.size != (logical[0]*2,logical[1]*2): raise ValueError('HD plane dimension mismatch')
            blob = b'QTHDPIX1'+struct.pack('<2I',*frame.size)+frame.tobytes('raw','BGRA')
            digest = helper.sha(blob)
            row = bytes.fromhex(key)+struct.pack('<4I',*logical,*frame.size)+bytes.fromhex(digest)
            if key in records and records[key] != row: raise ValueError('Conflicting HD source key')
            records[key] = row
            members['res/qqt-hd/pixels/'+digest+'.bin'] = blob
    add('object/bomb/bomb1006_stand.img',native,high)
    icon_native, icon = quality_icon(icon.resize((50,50),Image.Resampling.LANCZOS), icon, 32013)
    add('res/uiRes/icon/bomb/bomb1006.img',[icon_native],[icon])
    members['HDIndex.bin'] = b'QQTHDIM1'+struct.pack('<I',len(records))+b''.join(records[k] for k in sorted(records))
    mapped = sorted(name for name in members if name != 'HDIndex.bin')
    ini = '[batch]\r\n'+''.join(f'src{i}={name}\r\ndst{i}={name}\r\n\r\n' for i,name in enumerate(mapped,1))+f'count={len(mapped)}\r\n'
    relative = 'bomb/bomb1006.zip'
    destination = output/'build-assets/resource-cache/item-zips'/relative
    destination.parent.mkdir(parents=True,exist_ok=True)
    with zipfile.ZipFile(destination,'w',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
        for name,data in sorted({**members,'FilePath.ini':ini.encode('ascii')}.items()):
            entry = zipfile.ZipInfo('payload/'+name,date_time=(2026,10,29,0,0,0))
            entry.compress_type = zipfile.ZIP_DEFLATED
            entry.external_attr = 0o100644 << 16
            z.writestr(entry,data)
    pack = dict(item_id=32013,archive=relative,sha256=helper.sha(destination.read_bytes()),
        source_archive='泡泡/'+source.name,source_sha256=SOURCE_SHA256,icon_frame=quality_frame(32013),
        files={name:helper.sha(data) for name,data in sorted(members.items())})
    (output/'single-noble-manifest-fragment.json').write_text(json.dumps(pack,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    if exports:
        for name,frames in [('native',native),('hd',high),('icon',[icon])]:
            folder = exports/name; folder.mkdir(parents=True,exist_ok=True)
            for i,frame in enumerate(frames): frame.save(folder/f'frame_{i:03d}.png')
    print(json.dumps(dict(item_id=32013,resource='bomb1006',native=[46,57],hd=[92,114],sha256=pack['sha256'])))
    return pack


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-archive',type=Path,required=True)
    parser.add_argument('--output-root',type=Path,required=True)
    parser.add_argument('--export-directory',type=Path)
    args = parser.parse_args()
    build(args.source_archive,args.output_root,args.export_directory)
