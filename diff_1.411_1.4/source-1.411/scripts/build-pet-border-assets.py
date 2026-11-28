#!/usr/bin/env python3
"""Extract the stock item bevel and generate its pet collection colors."""
import colorsys
from pathlib import Path

from PIL import Image

from importlib.util import module_from_spec, spec_from_file_location


ROOT = Path(__file__).resolve().parents[1]
spec = spec_from_file_location('pet_icons', ROOT / 'scripts/preview-pet-front-icons.py')
icons = module_from_spec(spec)
spec.loader.exec_module(icons)


def recolor(frame, hue):
    result = Image.new('RGBA', frame.size)
    pixels = []
    for red, green, blue, alpha in frame.getdata():
        _, saturation, value = colorsys.rgb_to_hsv(red / 255, green / 255, blue / 255)
        if hue is None:
            # Keep the narrow neutral bevel highlight visible on dark slots.
            shade = round(value * (144 if saturation < 0.15 else 55))
            pixels.append((shade, shade, shade, alpha))
        else:
            channels = colorsys.hsv_to_rgb(hue, saturation, value)
            pixels.append(tuple(round(channel * 255) for channel in channels) + (alpha,))
    result.putdata(pixels)
    return result


def main():
    source, _ = icons.zip_resource('item-zips/cap/cap1.zip', 'cap1.img')
    blue, canvas, origin, _ = icons.decode(source)
    if blue.size != (56, 53) or canvas != blue.size or origin != (0, 0):
        raise ValueError('unexpected retail item icon geometry')
    # The stock bevel is six pixels wide. Clear the enclosed item artwork.
    blue.paste((0, 0, 0, 0), (6, 6, 50, 47))
    frames = {'blue': blue, 'black': recolor(blue, None),
              'orange': recolor(blue, 0.075), 'red': recolor(blue, 0.995)}
    output = ROOT / 'assets/client-ui/object/ui/pet'
    output.mkdir(parents=True, exist_ok=True)
    for color, image in frames.items():
        (output / f'qqt_pet_border_{color}.img').write_bytes(icons.encode_icon(image))


if __name__ == '__main__':
    main()
