"""Check exact font detection against dithered labels and misleading inputs."""
import argparse
import importlib.util
import json
from pathlib import Path

import numpy as np
from PIL import Image


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--font',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    if args.output.exists():
        raise ValueError('Use a new fixture directory')
    args.output.mkdir(parents=True)
    spec=importlib.util.spec_from_file_location('detector',Path(__file__).with_name('detect-legacy-ui-text.py'))
    detector=importlib.util.module_from_spec(spec);spec.loader.exec_module(detector)
    lookup,keys=detector.dictionary(args.font)
    atlas=np.asarray(Image.open(args.font).convert('L'))>127
    mask=np.zeros((20,36),bool)
    for index,char in enumerate('玩家'):
        lead,trail=char.encode('gbk')
        x,y=(trail-0x40)*12,(lead-0x81+3)*12
        mask[4:16,6+index*12:18+index*12]=atlas[y:y+12,x:x+12]
    source=np.full((20,36,4),255,np.uint8)
    source[:,:,:3]=235
    colors=np.array([[82,80,82],[90,80,82],[82,85,82]],np.uint8)
    yy,xx=np.where(mask)
    source[yy,xx,:3]=colors[(xx+yy)%3]
    cases=[('dithered_exact',source.copy(),['玩家'])]
    changed=source.copy();changed[6:10,9:15,:3]=235
    cases.append(('damaged_first_glyph',changed,[]))
    single=source.copy();single[:,18:,:3]=235
    cases.append(('single_glyph_not_a_label',single,[]))
    transparent=source.copy();transparent[mask,3]=0
    cases.append(('invisible_ink',transparent,[]))
    decorative=np.full((20,36,4),255,np.uint8)
    decorative[:,:,:3]=235
    yy,xx=np.indices(decorative.shape[:2]);decorative[((xx//3+yy//3)%2)==0,:3]=[83,81,78]
    cases.append(('decorative_pattern',decorative,[]))
    results=[]
    for name,array,expected in cases:
        path=args.output/(name+'.png');Image.fromarray(array).save(path)
        found=detector.scan(path,lookup,keys)
        text=[r['text'] for r in found]
        assert text==expected,(name,text,expected)
        assert all(r['exact_font_mask'] and not r['reconstruction_approved'] for r in found)
        results.append(dict(case=name,passed=True,detected=text))
    report=dict(font_sha256=detector.sha(args.font),cases=len(results),results=results,source_art_modified=False)
    (args.output/'verification.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(report,ensure_ascii=False))


if __name__=='__main__':
    main()
