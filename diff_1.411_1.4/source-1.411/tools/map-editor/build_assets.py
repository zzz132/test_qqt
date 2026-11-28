"""Build a self-contained preview/catalog bundle from an explicitly chosen client."""
import argparse
import configparser
import hashlib
import io
import json
from pathlib import Path
import re
import struct
import xml.etree.ElementTree as ET
import zipfile
import zlib
from qqt_editor import assets, core


class Archive:
    def __init__(self, root):
        self.root = root
        raw = (root / 'data/object.idx').read_bytes()
        version, count, off, length = struct.unpack_from('<4I', raw)
        if version != 100 or off != 16 or off + length != len(raw) or count > 200000:
            raise ValueError('Unsupported resource index')
        self.rows = {}
        for _ in range(count):
            size, = struct.unpack_from('<H', raw, off)
            off += 2
            name = raw[off:off + size].decode('ascii').replace('\\', '/').lower()
            off += size
            self.rows[name] = struct.unpack_from('<4I', raw, off)
            off += 16
        if off != len(raw):
            raise ValueError('Resource index length mismatch')
        self.package = (root / 'data/object.pkg').read_bytes()

    def read(self, name):
        pkg, off, expanded, compressed = self.rows[name.lower()]
        if pkg != 0 or expanded > 32 * 1024 * 1024:
            raise ValueError('Unsupported resource package')
        result = zlib.decompress(self.package[off:off + compressed])
        if len(result) != expanded:
            raise ValueError('Resource length mismatch')
        return result


def build(client, output):
    client, output = Path(client), Path(output)
    arc = Archive(client)
    source = (client / 'object/mapElem/mapElem.py').read_text('utf-8-sig')
    elements = assets.native_properties((client/'object/mapElem/mapElem.prop').read_bytes(),assets.metadata(source))
    for elem in core.BUN_BASES:
        if elem in elements:
            elements[elem]['required_mode']=3
    meta = dict(format='qqt-editor-assets', version=1, elements=elements, monsters=[], maps=[],
                source_map_element_sha256=hashlib.sha256(source.encode('utf-8')).hexdigest())
    report = dict(elements=len(elements), missing=[], errors=[], monsters=0, levels=0, maps=0,
                  ground=sum(all(a==3855 for a in e['grid_attr']) for e in elements.values()),
                  native_properties_sha256=hashlib.sha256((client/'object/mapElem/mapElem.prop').read_bytes()).hexdigest(),
                  native_object_index_sha256=hashlib.sha256((client/'data/object.idx').read_bytes()).hexdigest())
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, 'w', zipfile.ZIP_DEFLATED) as bundle:
        def preview(name, destination):
            frames = assets.frames(arc.read(name))
            image = next((f for f in frames if f is not None and f.getbbox()), None)
            if image is None:
                raise ValueError('no visible frame')
            encoded = io.BytesIO()
            image.save(encoded, 'PNG')
            bundle.writestr(destination, encoded.getvalue())
            return image.size

        for elem, info in elements.items():
            name = 'object/mapelem/%s/elem%d_stand.img' % (info['theme'], elem % 1000)
            info['available'] = False
            info['resource'] = name
            if name not in arc.rows:
                report['missing'].append(elem)
                info['reason'] = '当前客户端没有此素材'
                continue
            try:
                info['preview_size'] = preview(name, 'tiles/%d.png' % elem)
                info['available'] = True
            except Exception as e:
                report['errors'].append([elem, str(e)])
                info['reason'] = '素材暂不能预览：' + str(e)
        seen, image_ids = set(), set()
        for path in sorted((client/'config').glob('battlefield_map*.dat')):
            root = core.decode_level(path.read_bytes())
            bundle.writestr('levels/' + path.stem + '.xml', core.encode_level(root))
            report['levels'] += 1
            for npc in core.roster(root):
                copy = ET.fromstring(ET.tostring(npc))
                info = copy.find('NPCInfo')
                identity = dict(info.attrib)
                identity.pop('BornRow', None)
                identity.pop('BornCol', None)
                key = json.dumps(identity, sort_keys=True) + ET.tostring(copy.find('NPCSkillInfo')).decode()
                if key in seen:
                    continue
                seen.add(key)
                image_ids.add(int(info.get('ImageID')))
                meta['monsters'].append({'name': info.get('NickName', ''), 'id':int(info.get('NPCID')),
                     'image':int(info.get('ImageID')), 'hp':int(info.get('HP')), 'boss':int(info.get('IsBoss', '0')),
                     'source':path.stem, 'xml':ET.tostring(copy, encoding='unicode')})
        report['monster_preview_missing'] = []
        for image_id in image_ids:
            cfg = configparser.ConfigParser(interpolation=None, strict=False)
            ini = client/'object/player'/('player%d.ini' % image_id)
            if not ini.exists():
                report['monster_preview_missing'].append(image_id)
                continue
            cfg.read_string(ini.read_bytes().decode('gbk'))
            parts = []
            for part in ('body','leg','foot','cloth','head','face','hair','cap','cladorn'):
                value = cfg.get('stand', part, fallback='0')
                if not value.isdigit() or int(value) <= 0:
                    continue
                name = 'object/%s/%s%s_stand.img' % (part, part, value)
                if name not in arc.rows:
                    continue
                image = next((f for f in assets.frames(arc.read(name)) if f is not None and f.getbbox()), None)
                if image is not None:
                    parts.append(image)
            if not parts:
                report['monster_preview_missing'].append(image_id)
                continue
            from PIL import Image
            w, h = max(p.width for p in parts), max(p.height for p in parts)
            combined = Image.new('RGBA', (w, h))
            for part in parts:
                combined.alpha_composite(part, ((w-part.width)//2, h-part.height))
            encoded = io.BytesIO()
            combined.save(encoded, 'PNG')
            bundle.writestr('monsters/%d.png' % image_id, encoded.getvalue())
        meta['monsters'].sort(key=lambda t: (t['boss'], t['id'], t['hp']))
        report['monsters'] = len(meta['monsters'])
        for path in sorted((client/'map').glob('*.map')):
            try:
                m = core.decode_map(path.read_bytes())
            except ValueError:
                continue
            bundle.writestr('maps/' + path.name, path.read_bytes())
            meta['maps'].append({'name':path.name, 'width':m['W'], 'height':m['H'],'mode':m['mode']})
        report['maps'] = len(meta['maps'])
        bundle.writestr('catalog.json', json.dumps(meta, ensure_ascii=False, separators=(',', ':')))
    core.atomic_write(output, buffer.getvalue())
    report['bundle_bytes'] = output.stat().st_size
    report['bundle_sha256'] = hashlib.sha256(output.read_bytes()).hexdigest()
    return report


if __name__ == '__main__':
    p = argparse.ArgumentParser()
    p.add_argument('client', type=Path)
    p.add_argument('output', type=Path)
    p.add_argument('--report', type=Path)
    args = p.parse_args()
    result = build(args.client, args.output)
    if args.report:
        args.report.write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(result, ensure_ascii=False))
