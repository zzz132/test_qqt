"""Install reviewed 40px grass tiles into the native indexed object archive."""
from pathlib import Path
import argparse, hashlib, importlib.util, json, struct
from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT/'assets/hero-grass-smooth'
spec = importlib.util.spec_from_file_location('balance_assets', Path(__file__).with_name('build-client-balance-assets.py'))
archive = importlib.util.module_from_spec(spec)
spec.loader.exec_module(archive)

def payload(path, *, legacy_bgra=False):
    with Image.open(path) as image:
        image = image.convert('RGBA')
        if image.size != (40, 40) or image.getextrema()[3] != (255, 255):
            raise ValueError('grass must remain an opaque 40x40 tile')
        # Map tiles must retain the original RGB565 + separate alpha plane.
        # BGRA is accepted by the generic decoder, but not the map blitter.
        if not legacy_bgra:
            return archive.encode_dimg(image)
        # Recognize only our exact previous output so installed bad tiles can
        # be repaired without accepting unrelated resource modifications.
        return (b'QQF\x1aDIMG' + struct.pack('<8I', 65536,24,1,1,0,0,40,40)
                + struct.pack('<7I',0,0,0,8,40,40,160)
                + image.tobytes('raw','BGRA'))

def stage(client, check=False, restore=False):
    manifest = json.loads((ASSETS/'manifest.json').read_text(encoding='utf-8'))
    prepared = []
    for entry in manifest['tiles']:
        png = ASSETS/entry['image']
        original = (ASSETS/entry['original']).read_bytes()
        if hashlib.sha256(png.read_bytes()).hexdigest() != entry['sha256']:
            raise ValueError('reviewed grass asset hash changed')
        optimized = payload(png)
        current = archive.read_archive_resource(client, entry['resource'])
        if current not in (original, optimized, payload(png, legacy_bgra=True)):
            raise ValueError('unexpected existing resource: '+entry['resource'])
        wanted = original if restore else optimized
        if check and current != wanted:
            raise ValueError('grass resource not installed: '+entry['resource'])
        prepared.append((entry['resource'], current, wanted))
    for resource, current, wanted in prepared:
        if not check and current != wanted:
            archive.replace_archive_resource(client, resource, wanted)
        if archive.read_archive_resource(client, resource) != wanted:
            raise ValueError('indexed grass resource verification failed')
    print('Verified two native grass tiles; grid retained; restore='+str(restore))

if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--check', action='store_true')
    parser.add_argument('--restore', action='store_true')
    args = parser.parse_args()
    stage(args.client_root, args.check, args.restore)
