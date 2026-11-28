"""Read-only comparison of native region counts; NPCBounds remain independent."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import xml.etree.ElementTree as ET
import zlib

ROOT = Path(__file__).resolve().parents[1]


def verify(client):
    source = (ROOT / 'internal/game/mapdata/adventure_regions.go').read_text(encoding='utf-8')
    counts = {}
    for ids, count in re.findall(r'case ([0-9, ]+):\s*return ([0-9]+)', source):
        for map_id in ids.split(','):
            counts[int(map_id.strip())] = int(count)
    assert counts
    rows = []
    for map_id, count in sorted(counts.items()):
        path = client / 'config' / ('battlefield_map%d.dat' % map_id)
        raw = path.read_bytes()
        decoded = bytearray(raw)
        decoded[-1] = raw[-1] ^ raw[0]
        for i in range(len(decoded)-2, -1, -1):
            decoded[i] = raw[i] ^ decoded[i+1]
        tree = ET.fromstring(zlib.decompress(decoded).decode('gbk'))
        fields = tree.find('map/BattleFields')
        assert len(fields) == int(fields.attrib['BattleNum']) == count, map_id
        row = {'map_id': map_id, 'regions': count, 'source_sha256': hashlib.sha256(raw).hexdigest()}
        if map_id == 1650:
            field = {k: int(v) for k, v in fields[0].attrib.items()}
            bounds = [{k: int(v) for k, v in npc.find('NPCBounds').attrib.items()}
                      for npc in tree.findall('map/NPCs/*')]
            # NPC EndCol is inclusive. The region rectangle is half-open.
            assert count == 1 and field == {'ox': 4, 'oy': 1, 'w': 12, 'h': 11}
            assert bounds and all(b['EndCol'] == 16 for b in bounds)
            assert all(b['EndCol'] >= field['ox'] + field['w'] for b in bounds)
            row.update(field=field, npc_bounds=bounds, npc_range_extends_past_region=True)
        rows.append(row)
    return {'status': 'PASS', 'maps': len(rows), 'resources': rows,
            'writes': False, 'native_gameplay_acceptance': False}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', required=True, type=Path)
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    report = verify(args.client)
    if args.output:
        if args.output.exists():
            raise SystemExit('Refusing to overwrite an existing report')
        args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    print(json.dumps({'status': report['status'], 'maps': report['maps'], 'map1650_npc_bounds_preserved': True}))
