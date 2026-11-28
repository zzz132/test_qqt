"""Compare original GBK12 strokes with actual hidden-window GPU font output.

No source images, desktop mode, running client, or account data are changed.
Build both original-sampling and corrected-sampling diagnostic renderers.
"""
from pathlib import Path
import argparse, hashlib, json, math, shutil, subprocess
import numpy as np
from PIL import Image

REPO=Path(__file__).resolve().parents[1]
TEXT='在线频道自由小区男生勇气积分经验宠物资料'
SIZES=((800,600),(1200,900),(1600,1200),(973,730),(1920,1080))
SHA='a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'
def digest(path):return hashlib.sha256(path.read_bytes()).hexdigest()

def compare(folder,atlas):
    records=[]
    for width,height in SIZES:
        image=np.asarray(Image.open(folder/f'font-{width}x{height}.png').convert('RGB'))
        assert image.shape[:2]==(height,width)
        w,h=width,height
        if width*600>height*800:w=height*800//600
        else:h=width*600//800
        ox,oy=(width-w)//2,(height-h)//2
        sx,sy=w/800,h/600
        failures=0;tested=0;edge_failures=0
        for row in range(4):
            for index,char in enumerate(TEXT):
                lead,trail=char.encode('gbk')
                source=atlas[(lead-0x81+3)*12:(lead-0x81+4)*12,(trail-0x40)*12:(trail-0x40+1)*12]
                left=ox+(20+row+0.5+index*12)*sx
                top=oy+(140+row*20-0.5)*sy
                xs=np.arange(math.ceil(left-1e-5),math.ceil(left+12*sx-1e-5))
                ys=np.arange(math.ceil(top-1e-5),math.ceil(top+12*sy-1e-5))
                tx=np.floor((xs-left)/sx+1/4096).astype(int).clip(0,11)
                ty=np.floor((ys-top)/sy+1/4096).astype(int).clip(0,11)
                expected=source[ty[:,None],tx[None,:]]
                actual=image[ys[:,None],xs[None,:],0]>150
                mismatch=expected!=actual
                failures+=int(mismatch.sum());tested+=int(mismatch.size)
                edge_failures+=int(mismatch[(ty[:,None]==0)|(tx[None,:]==0)].sum())
        records.append(dict(width=width,height=height,pixels=tested,mismatches=failures,first_row_column_mismatches=edge_failures))
    return records

def main():
    p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True)
    p.add_argument('--compiler',type=Path,required=True);p.add_argument('--output',type=Path,required=True)
    p.add_argument('--renderer-source',type=Path,help='Optional audited installed smooth-renderer source')
    args=p.parse_args();assert not args.output.exists(),'Use a new QA output directory'
    assert digest(args.client_root/'GFX.dll')==SHA,'Unknown GFX engine'
    native=REPO/'native/qqt-scale'
    common=[str(args.compiler),'-std=c++17','-O2','-Wall','-Wextra','-Werror','-static']
    reports={}
    for mode in ('baseline','candidate'):
        build_native=native
        if args.renderer_source:
            source=args.output/f'{mode}-source'
            if mode=='candidate':
                import importlib.util
                spec=importlib.util.spec_from_file_location('font_integration',REPO/'scripts/integrate-font-sampling-smooth.py')
                integration=importlib.util.module_from_spec(spec);spec.loader.exec_module(integration)
                integration.prepare(args.renderer_source,source)
            else:shutil.copytree(args.renderer_source,source)
            build_native=source/'native/qqt-scale'
            for name in ('gfx_asset_capture_test.cpp','gfx_geometry_trace.h'):
                shutil.copy2(native/name,build_native/name)
            scaler=build_native/'scaler.cpp'
            text=scaler.read_text(encoding='utf-8')
            marker='    IDirect3DSurface8* TestNativeTarget() { return frame_.Target(); }'
            assert text.count(marker)==1
            scaler.write_text(text.replace(marker,marker+'\n    HWND TestWindow() const { return window_.hwnd; }'),encoding='utf-8')
        folder=args.output/mode;(folder/'res').mkdir(parents=True);(folder/'config').mkdir()
        for name in ('GFX.dll','msvcp60.dll','res/GBK12.bmp'):shutil.copy2(args.client_root/name,folder/name)
        shutil.copy2(REPO/'assets/client-config/GFX.ini',folder/'config/GFX.ini')
        if args.renderer_source:(folder/'config/HDUI.ini').write_text('[HDUI]\nenabled=0\n[Text]\nsmooth=1\n',encoding='ascii')
        command=common+['-shared','-DUNICODE','-D_UNICODE','-DQQT_SCALE_GEOMETRY_TRACE']
        if mode=='baseline' and not args.renderer_source:command+=['-DQQT_FONT_SAMPLING_BASELINE']
        command+=['-I',str(build_native/'third_party'),str(build_native/'gfx_asset_capture_test.cpp'),str(build_native/'window.cpp'),
                  '-luser32','-lole32','-luuid','-lbcrypt','-lwindowscodecs',str(build_native/'qqt-scale-mingw.def'),
                  '-Wl,--kill-at','-o',str(folder/'d3d8.dll')]
        subprocess.run(command,check=True,cwd=REPO)
        executable=folder/'gfx-font-test.exe'
        subprocess.run(common+['-I',str(native/'third_party'),str(native/'gfx_font_test.cpp'),'-luser32','-lole32','-o',str(executable)],check=True)
        with (folder/'test.log').open('w',encoding='utf-8') as log:
            subprocess.run([str(executable.resolve())],cwd=folder,stdout=log,stderr=subprocess.STDOUT,check=True,timeout=60)
        atlas=np.asarray(Image.open(folder/'res/GBK12.bmp').convert('L'))>127
        reports[mode]=compare(folder,atlas)
    assert next(r for r in reports['baseline'] if r['width']==1600)['mismatches']>100,'Original defect must reproduce'
    if args.renderer_source:
        assert all(r['mismatches']==0 for r in reports['candidate'] if r['width'] in (800,1600)),reports
        for width,height in SIZES:
            if width not in (800,1600):
                old=np.asarray(Image.open(args.output/'baseline'/f'font-{width}x{height}.png'))
                new=np.asarray(Image.open(args.output/'candidate'/f'font-{width}x{height}.png'))
                assert np.array_equal(old,new),'Existing fractional smoothing changed'
                for mode in ('baseline','candidate'):
                    record=next(r for r in reports[mode] if r['width']==width)
                    record['point_reference_not_applicable_due_to_preserved_linear_coverage']=True
                    record['baseline_frame_pixel_differences']=0
    else:assert all(r['mismatches']==0 for r in reports['candidate']),reports
    # Only glyph UVs move; backgrounds, geometry, filters and alpha remain native.
    baseline=[json.loads(line) for line in (args.output/'baseline/gfx-geometry-trace.jsonl').read_text().splitlines()]
    candidate=[json.loads(line) for line in (args.output/'candidate/gfx-geometry-trace.jsonl').read_text().splitlines()]
    assert len(baseline)==len(candidate)
    import struct
    for old,new in zip(baseline,candidate):
        assert old.keys()==new.keys()
        for key in old.keys()-{'vertices_hex'}:assert old[key]==new[key],key
        for a,b in zip(old['vertices_hex'],new['vertices_hex']):
            va=struct.unpack('<5f',bytes.fromhex(a));vb=struct.unpack('<5f',bytes.fromhex(b))
            assert va[:3]==vb[:3],'Glyph placement changed'
            if old['type']!=6:assert va==vb,'Non-font image changed'
    report=dict(status='passed',gfx_sha256=SHA,font_sha256=digest(args.client_root/'res/GBK12.bmp'),
                compiler_sha256=digest(args.compiler),comparisons=reports,source_images_changed=False,
                glyph_quads=sum(r['type']==6 for r in candidate),native_geometry_and_render_states_retained=True,
                installed_smooth_fork_tested=bool(args.renderer_source),fractional_smoothing_retained=bool(args.renderer_source))
    (args.output/'summary.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(report,ensure_ascii=False))

if __name__=='__main__':main()
