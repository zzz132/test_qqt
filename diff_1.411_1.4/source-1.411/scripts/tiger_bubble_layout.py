"""Apply the approved yellow-bubble phase/shadow layout after v33 sizing."""
import hashlib
import json
from pathlib import Path

from PIL import Image

ASSETS = Path(__file__).resolve().parents[1]/'assets/cosmetic-layout/tiger-retail-shadow'
PLAN = json.loads((ASSETS/'source.json').read_text(encoding='utf8'))


def align_retail_shadow(native, high):
    if len(native) != 4 or len(high) != 4:
        raise ValueError('expected four tiger bubble phases')
    if any(image.size != (46, 57) for image in native) or any(image.size != (92, 114) for image in high):
        raise ValueError('size tiger artwork before applying approved retail shadows')
    output, output_hd = [], []
    for target, source in enumerate(PLAN['source_frame_order']):
        reference = PLAN['shadow_frames'][target]
        raw = (ASSETS/reference['file']).read_bytes()
        if hashlib.sha256(raw).hexdigest() != reference['sha256']:
            raise ValueError('unreviewed retail shadow frame')
        shadow = Image.open(ASSETS/reference['file']).convert('RGBA')
        if shadow.size != (46, 57):
            raise ValueError('unexpected shadow canvas')
        for images, result, scale in ((native, output, 1), (high, output_hd, 2)):
            body = images[source].copy()
            pixels = body.load()
            # Remove the old faint ground shadow, preserving colored artwork
            # and opaque body pixels. This is the approved preview's mask.
            for y in range(43*scale, body.height):
                for x in range(body.width):
                    r, g, b, alpha = pixels[x, y]
                    if max(r, g, b)-min(r, g, b) <= 10 and max(r, g, b) <= 120 and alpha <= 220:
                        pixels[x, y] = (0, 0, 0, 0)
            canvas = shadow.copy() if scale == 1 else shadow.resize((92, 114), Image.Resampling.NEAREST)
            canvas.alpha_composite(body, (0, PLAN['body_y_shift'][target]*scale))
            result.append(canvas)
    return output, output_hd
