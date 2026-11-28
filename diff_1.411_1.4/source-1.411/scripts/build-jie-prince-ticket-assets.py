#!/usr/bin/env python3
"""Build native Golden Armor ticket icons from the supplied transparent art."""
import argparse
import hashlib
import json
from pathlib import Path
import struct

from PIL import Image, ImageOps


ROOT = Path(__file__).resolve().parents[1] / 'assets/jie-prince-boss'
TICKETS = (
    (990, 90, '黄金甲入场券', 'golden-armor-ticket.png'),
    (991, 91, '将军令', 'general-order.png'),
)


def build(check=False):
    records = []
    outputs = {}
    for item, resource, name, filename in TICKETS:
        source = ROOT / 'source/tickets' / filename
        with Image.open(source) as original:
            art = original.convert('RGBA')
        # The supplied art has almost invisible stray pixels around the
        # canvas. Exclude them from fitting while retaining its native shadow.
        alpha = art.getchannel('A').point(lambda value: value if value >= 8 else 0)
        bounds = alpha.getbbox()
        if bounds is None:
            raise ValueError('empty ticket art: ' + str(source))
        art.putalpha(alpha)
        fitted = ImageOps.contain(art.crop(bounds), (62, 62), Image.Resampling.LANCZOS)
        icon = Image.new('RGBA', (66, 66))
        icon.alpha_composite(fitted, ((66 - fitted.width) // 2, (66 - fitted.height) // 2))
        # Same one-frame BGRA container used by the authored item pipeline.
        data = (b'QQF\x1aDIMG' + struct.pack('<8I', 65537, 24, 1, 1, 0, 0, 66, 66)
                + struct.pack('<7I', 0, 0, 0, 8, 66, 66, 264)
                + icon.tobytes('raw', 'BGRA'))
        target = ROOT / ('res/uiRes/icon/platform/platform%d.img' % resource)
        outputs[target] = data
        records.append({
            'item_id': item, 'resource_id': resource, 'name': name,
            'source': source.relative_to(ROOT).as_posix(),
            'source_sha256': hashlib.sha256(source.read_bytes()).hexdigest(),
            'crop': bounds, 'canvas': [66, 66],
            'output': target.relative_to(ROOT).as_posix(),
            'output_sha256': hashlib.sha256(data).hexdigest(),
        })
    outputs[ROOT / 'ticket-assets.json'] = (json.dumps(
        {'schema': 1, 'alpha_cutoff': 8, 'items': records},
        ensure_ascii=False, indent=2) + '\n').encode('utf-8')
    for target, data in outputs.items():
        if check:
            actual = target.read_bytes() if target.is_file() else None
            matches = actual == data or (target.suffix == '.json' and actual is not None
                                        and json.loads(actual) == json.loads(data))
            if not matches:
                raise RuntimeError('ticket asset is missing or stale: ' + str(target))
        else:
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
    return records


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    for item in build(args.check):
        print('%d: %s' % (item['item_id'], item['output']))
