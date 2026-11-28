"""Validate the framed source icons and the native reference border."""
import importlib.util
import json
from pathlib import Path

from PIL import Image
import shop_icon_frames as framing

ROOT = Path(__file__).resolve().parents[1]


def main():
    spec = importlib.util.spec_from_file_location('stage_shop_icons', ROOT / 'scripts/stage-shop-icons.py')
    stage = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(stage)
    files = stage.source_icons()
    manifest = json.loads(stage.CATALOG.read_text(encoding='utf8'))
    if len(files) != 3791 or sum(len(row['commodity_ids']) for row in manifest['icons']) != 3792:
        raise AssertionError('reviewed storefront icon coverage changed')
    unavailable = manifest.get('unavailable_icons', [])
    if len(unavailable) != 1 or unavailable[0]['item_ids'] != [3767]:
        raise AssertionError('the source archive with no original icon must be reported')
    template = Image.open(ROOT / 'assets/shop-icon-frame/frame.png').convert('RGBA')
    reference = files['res/uiRes/icon/mouth/mouth154.img']
    expected = framing.decode(reference)[1][0][2].copy()
    expected.paste((0, 0, 0, 0), framing.INTERIOR)
    if expected.size != framing.SIZE or expected.tobytes() != template.tobytes():
        raise AssertionError('blue border differs from the original retail icon')
    blue_poster = Image.new('RGBA', framing.SIZE, (20, 90, 150, 255))
    if framing.is_framed(blue_poster):
        raise AssertionError('a blue background was mistaken for a border')
    framed_poster, _ = framing.add_frame(framing.encode([blue_poster], 1), template)
    if not framing.is_framed(framing.decode(framed_poster)[1][0][2]):
        raise AssertionError('a blue poster did not receive the actual border')
    protected = {row['path']: row for row in manifest['icons'] if row.get('preserve_existing_frame')}
    if len(protected) != 12 or {item for row in protected.values() for item in row['item_ids']} != set(range(32990, 33000)) | {34000, 34001}:
        raise AssertionError('the supplied tiger armour frames must remain protected')
    for row in protected.values():
        if row['added'] or row['sha256'] != row['previous_sha256']:
            raise AssertionError('a supplied tiger armour frame was modified')
    for name, data in files.items():
        if name in protected:
            continue
        directions, frames = framing.decode(data)
        if directions != 1 or len(frames) != 1 or not all(framing.is_framed(frame[2]) for frame in frames):
            raise AssertionError(f'shop icon lacks the reviewed blue border: {name}')
        unchanged, hd = framing.add_frame(data, template)
        if unchanged != data or hd is not None:
            raise AssertionError(f'a second pass would add a nested frame: {name}')
    print(f'{len(files) - len(protected)} native icons have blue borders; {len(protected)} supplied tiger armour frames are unchanged; repeated conversion is verified')


if __name__ == '__main__':
    main()
