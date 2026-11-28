"""Compare returned artwork to decoded native planes, without modifying inputs."""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw


def native_image(frame):
    w, h, mode = frame['width'], frame['height'], frame['mode']
    planes = frame['planes']
    if mode in (8, 16):
        n = 4 if mode == 8 else 3
        packed = np.frombuffer(planes['packed'], np.uint8).reshape(h, w, n)
        result = np.full((h, w, 4), 255, np.uint8)
        result[:, :, :3] = packed[:, :, [2, 1, 0]]
        if mode == 8:
            result[:, :, 3] = packed[:, :, 3]
    else:
        rgb = np.frombuffer(planes['rgb565'], '<u2').reshape(h, w)
        alpha = np.frombuffer(planes['alpha32'], np.uint8).reshape(h, w).astype(np.uint16)
        result = np.stack((((rgb >> 11)*255+15)//31,
                           (((rgb >> 5)&63)*255+31)//63,
                           ((rgb&31)*255+15)//31,
                           (alpha*255+16)//32), axis=2).astype(np.uint8)
    result[result[:, :, 3] == 0, :3] = 0
    return Image.fromarray(result)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--staging', type=Path, required=True)
    p.add_argument('--returned', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    if a.output.exists():
        raise ValueError('Use a fresh review directory')
    report = json.loads((a.staging/'verification.json').read_text('utf8'))
    returned = json.loads((a.returned/'metadata/manifest.json').read_text('utf8'))
    entries = {(r['resource'],r['frame']):r for r in returned['frames']}
    spec = importlib.util.spec_from_file_location('dimg', Path(__file__).with_name('test-client-dimg-loader.py'))
    parser = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(parser)
    a.output.mkdir(parents=True)
    cache, results, previews = {}, [], []
    conflicts = {r['source_key'] for r in report['conflicts']}
    for row in report['frames']:
        resource = row['resource']
        if resource not in cache:
            original = Path(report['original_files'][resource]['path'])
            raw = original.read_bytes()
            if hashlib.sha256(raw).hexdigest() != report['original_files'][resource]['sha256']:
                raise ValueError('Original resource changed: '+resource)
            cache[resource] = parser.parse_direct(raw)
        frame = cache[resource]['frames'][row['frame']]
        native = native_image(frame)
        entry = entries[(resource,row['frame'])]
        path = (a.returned/entry['outputs']['2x']['path']).resolve()
        if not path.is_relative_to(a.returned.resolve()):
            raise ValueError('Returned path escapes source')
        with Image.open(path) as opened:
            high = opened.convert('RGBA')
        if entry['placement'] == 'canvas':
            x, y = entry['native_x'], entry['native_y']
            w, h = native.size
            high = high.crop((x*2,y*2,(x+w)*2,(y+h)*2))
        low = high.resize(native.size, Image.Resampling.BOX)
        before, after = np.asarray(native).astype(float), np.asarray(low).astype(float)
        first, second = before[:,:,3] >= 128, after[:,:,3] >= 128
        union = int(np.count_nonzero(first | second))
        iou = float(np.count_nonzero(first & second)/union) if union else 1.0
        # Compare composited native-size views: hidden transparent RGB does not
        # affect the game, and should not inflate the difference measure.
        alpha, beta = before[:,:,3:4]/255, after[:,:,3:4]/255
        delta = np.abs(before[:,:,:3]*alpha+128*(1-alpha)-after[:,:,:3]*beta-128*(1-beta))
        result = dict(resource=resource,frame=row['frame'],number=row['return_number'],
                      processing=row['processing'],logical_size=list(native.size),
                      silhouette_iou=round(iou,6),composited_mean_error=round(float(delta.mean()),4),
                      native_alpha_mean_error=round(float(np.abs(before[:,:,3]-after[:,:,3]).mean()),4),
                      mapping_status=row['mapping_status'],source_key=row['source_key'])
        results.append(result)
        special = row['processing'] in ('moderate_redraw','functional_preserved') or row['source_key'] in conflicts or iou < .85 or delta.mean() > 20
        if special:
            cell = Image.new('RGB', (440,170), '#d9e1e7')
            for i, im in enumerate((native, low)):
                preview = im.copy()
                # Small icons remain readable during visual review, without
                # pretending this enlargement is an actual game screenshot.
                factor = min(3,200/im.width,115/im.height)
                preview = preview.resize((max(1,round(im.width*factor)),max(1,round(im.height*factor))),Image.Resampling.NEAREST)
                cell.paste(preview,(i*220+(220-preview.width)//2,25),preview)
            draw = ImageDraw.Draw(cell)
            draw.text((4,3),f'{row["return_number"]:04} original | returned, {row["processing"]}',fill='black')
            draw.text((4,145),f'{resource.split("/")[-1]} #{row["frame"]} IoU {iou:.3f} error {delta.mean():.1f}',fill='black')
            previews.append(cell)
    for start in range(0,len(previews),30):
        sheet = Image.new('RGB',(1320,1700),'white')
        for i, cell in enumerate(previews[start:start+30]):
            sheet.paste(cell,((i%3)*440,(i//3)*170))
        sheet.save(a.output/f'comparisons-{start//30:02}.jpg',quality=95)
    summary = dict(frames=len(results),comparison_cells=len(previews),
                   silhouette_outliers=[r for r in results if r['silhouette_iou'] < .85],
                   color_outliers=[r for r in results if r['composited_mean_error'] > 20],
                   functional_frames=[r for r in results if r['processing']=='functional_preserved'],
                   metrics_are_review_aids=True,results=results)
    (a.output/'review-metrics.json').write_text(json.dumps(summary,ensure_ascii=False,indent=2),encoding='utf8')
    print(json.dumps({k:(len(v) if isinstance(v,list) else v) for k,v in summary.items() if k!='results'}))


if __name__ == '__main__':
    main()
