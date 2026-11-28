"""Use the supplied quality frames for authored inventory icons."""
import json
import hashlib
from pathlib import Path

from PIL import Image, ImageChops, ImageOps

ASSETS = Path(__file__).resolve().parents[1]/'assets/shop-icon-frames'
FRAME_PROVENANCE = json.loads((ASSETS/'source.json').read_text(encoding='utf8'))
ITEM_IDS = (32007, 32008, 32009, 32010, 32011, 32012)
HALLOWEEN_STYLES = {32001: 'B-yellow', 32003: 'B-yellow', 32004: 'A-red'}
REWARD_STYLES = {32002: 'S-black', 32013: 'B-yellow'}
QUALITY_STYLES = {**HALLOWEEN_STYLES, **REWARD_STYLES}
HALLOWEEN_PROVENANCE = json.loads((ASSETS/'halloween-source.json').read_text(encoding='utf8'))
for provenance in (FRAME_PROVENANCE, HALLOWEEN_PROVENANCE):
    for filename, source in provenance['files'].items():
        if hashlib.sha256((ASSETS/filename).read_bytes()).hexdigest() != source['sha256']:
            raise ValueError('quality frame source checksum mismatch: '+filename)


def quality_frame(item_id):
    style = QUALITY_STYLES[item_id]
    provenance = FRAME_PROVENANCE if style == 'S-black' else HALLOWEEN_PROVENANCE
    return {**provenance, 'style': style}


def quality_icon(native, high, item_id):
    if native.size != (50, 50) or high.size != (100, 100):
        raise ValueError('unexpected original authored icon size')
    return framed_icon(native, high, QUALITY_STYLES[item_id])


def black_icon(native, high, has_blue_frame, center_bubble=False):
    # Existing panel icons have a five-pixel blue frame on their 50px canvas.
    # Bubble icons are transparent artwork and have no old frame to remove.
    if native.size != (50, 50) or high.size != (100, 100):
        raise ValueError('unexpected original set icon size')
    if has_blue_frame:
        native = native.crop((5, 5, 45, 45))
        high = high.crop((10, 10, 90, 90))
    if center_bubble:
        # Aurora's dark ground shadow pulls the visible bubble above center.
        # Inventory art uses the colored body; scene animation keeps its shadow.
        def body(image):
            r, g, b, alpha = image.split()
            colored = ImageChops.lighter(ImageChops.lighter(r, g), b).point(
                lambda value: 255 if value > 48 else 0)
            image = image.copy()
            image.putalpha(ImageChops.multiply(alpha, colored))
            # Ignore resampling specks when measuring the visible body.
            bounds = image.getchannel('A').point(lambda value: 255 if value >= 16 else 0).getbbox()
            if bounds is None:
                raise ValueError('Aurora icon has no colored bubble body')
            return image.crop(bounds)
        native, high = body(native), body(high)
    return framed_icon(native, high, 'S-black')


def framed_icon(native, high, style):
    images = []
    for artwork, scale, file in ((native, 1, style+'-56x53.png'), (high, 2, style+'-448x424.png')):
        frame = Image.open(ASSETS/file).convert('RGBA')
        if scale == 2:
            frame = frame.resize((112, 106), Image.Resampling.LANCZOS)
        content = ImageOps.contain(artwork, (46*scale, 43*scale), Image.Resampling.LANCZOS)
        image = Image.new('RGBA', frame.size)
        image.alpha_composite(content, (5*scale+(46*scale-content.width)//2,
                                        5*scale+(43*scale-content.height)//2))
        image.alpha_composite(frame)
        images.append(image)
    return images
