"""Prepare a private renderer source copy, preserving the installed smooth fork.

The smooth fork owns the same GFX font hook as font_sampling.h. Apply the point
sampling fix inside that hook instead of installing a competing hook. Preserve
fractional coverage filtering, map/hero/flame fixes and spectator rendering.
Unknown revisions fail closed. Neither the source nor an installed DLL is edited.
"""
from pathlib import Path
import argparse, hashlib, json, shutil

REPO=Path(__file__).resolve().parents[1]
EXPECTED='1da64253b329ac6396140028b81a1485cce027279a328a895d727033f4901aa3'

def prepare(source:Path,output:Path):
    native=source/'native/qqt-scale'
    smooth=native/'smooth_text.h'
    raw=smooth.read_bytes()
    if hashlib.sha256(raw).hexdigest()!=EXPECTED:
        raise ValueError('Unknown smooth_text.h revision; review the existing hook first')
    if output.exists():raise ValueError('Use a new output source directory')
    shutil.copytree(source,output)
    target=output/'native/qqt-scale'
    shutil.copy2(REPO/'native/qqt-scale/font_sampling.h',target/'font_sampling.h')
    text=raw.decode('utf-8')
    old='    if(!device || !fractionalScale || !fractionalScale(device))return originalDraw(font,x,y,text,color,scale,depth);'
    new='    if(!device)return originalDraw(font,x,y,text,color,scale,depth);\n    const bool fractional=fractionalScale && fractionalScale(device);'
    assert text.count(old)==1
    text=text.replace(old,new)
    old='        for(int axis=3;axis<=4;++axis) {'
    new='        if(!fractional)QqtFont::BiasPointSample(vertices);\n        else for(int axis=3;axis<=4;++axis) {'
    assert text.count(old)==1
    text='#include "font_sampling.h"\n'+text.replace(old,new)
    (target/'smooth_text.h').write_text(text,encoding='utf-8',newline='\n')
    scaler=target/'scaler.cpp';text=scaler.read_text(encoding='utf-8')
    old='        QqtText::InstallConfigured();'
    assert text.count(old)==1
    # Smooth owns the hook when enabled. The pinned default adapter probes the
    # vtable and safely declines an existing hook; otherwise it supplies the fix.
    new=old+'\n        try { QqtFont::Install(); }\n        catch(const std::bad_alloc&) { ScaleLog("font sampling unavailable; original renderer retained"); }'
    scaler.write_text(text.replace(old,new),encoding='utf-8',newline='\n')
    receipt={'source':str(source.resolve()),'smooth_source_sha256':EXPECTED,
             'font_sampling_sha256':hashlib.sha256((target/'font_sampling.h').read_bytes()).hexdigest(),
             'changed_files':['native/qqt-scale/smooth_text.h','native/qqt-scale/scaler.cpp','native/qqt-scale/font_sampling.h'],
             'fractional_coverage_filtering':'retained','source_changed':False}
    (output/'font-integration.json').write_text(json.dumps(receipt,indent=2)+'\n',encoding='utf-8')
    return receipt

if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('--renderer-source',type=Path,required=True)
    p.add_argument('--output',type=Path,required=True);args=p.parse_args()
    print(json.dumps(prepare(args.renderer_source,args.output),indent=2))
