"""Capture original GFX skill backgrounds/fonts at 1200x900 in an offline hidden window.

Consumes geometry from test-pet-skill-layout-python23.py. Uses actual DIMG planes
and GBK glyphs, not a browser; native widget input/clipping is a separate live check.
"""
import argparse
import ast
import configparser
import hashlib
import json
from pathlib import Path
import shutil
import struct
import subprocess


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client', type=Path, required=True)
    p.add_argument('--geometry', type=Path, required=True)
    p.add_argument('--compiler', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    root = Path(__file__).resolve().parents[1]
    native = root/'native/qqt-scale'
    client, out = a.client.resolve(), a.output.resolve()
    if out.exists() or out.is_relative_to(client) or client.is_relative_to(out):
        raise ValueError('Use fresh output outside client')
    geometry = ast.literal_eval(a.geometry.read_text(encoding='ascii'))
    cfg = configparser.ConfigParser(interpolation=None)
    cfg.read_string((client/'config/PetCfg.ini').read_bytes().decode('gbk'))
    longest = max(cfg['SkillName'].values(), key=lambda v: len(v.encode('gbk')))
    assert len(longest.encode('gbk'))*6 <= 73, 'Retail name exceeds three-row caption'
    raw = (client/'object/ui/pet/dlg_baseskill.img').read_bytes()
    marker, dx, dy, mode, w, h, stride = struct.unpack_from('<Iii4I', raw, 40)
    assert (marker, dx, dy, mode, w, h, stride) == (0, 2, 0, 3, 104, 98, 208)
    out.mkdir(parents=True)
    # GFX's public upload entry takes a packed pixel descriptor; DIMG mode3
    # contains separate RGB565/alpha32 planes, not that upload structure.
    # Decode only for the probe, preserving the native plane size/offset.
    plane = bytearray()
    for i in range(w*h):
        rgb = struct.unpack_from('<H', raw, 68+i*2)[0]
        alpha = raw[68+w*h*2+i]
        plane.extend(((rgb&31)*255//31, ((rgb>>5)&63)*255//63,
                      (rgb>>11)*255//31, min(255, (alpha*255+16)//32)))
    (out/'panel.bin').write_bytes(plane)
    inputs = ('GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp', 'config/GFX.ini', 'object/ui/pet/dlg_baseskill.img')
    hashes = {p: hashlib.sha256((client/p).read_bytes()).hexdigest() for p in inputs}
    assert hashes['GFX.dll'] == 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386'
    for file in inputs[:4]:
        (out/file).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(client/file, out/file)
    (out/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n', encoding='ascii')
    def text(x, y, value, size=12):
        encoded = ''.join('\\%03o' % c for c in value.encode('gbk'))
        return 'Method<Text>(api,60)(api,%d,%d,"%s",0xffffffffu,%d);' % (x, y, encoded, size)
    names = ['亲密闪耀10%', '材料闪耀10%', '积分闪耀10%', longest]
    body = ['std::vector<DWORD> bg(800*600,0xff24303a);']
    # Four frames are the exact OnDraw primitives recorded by real Python2.3.
    for x, y, bw, bh, color in geometry[1][2]:
        x, y = x-324+470, y-98+150
        body.append('for(int y=%d;y<%d;++y)for(int x=%d;x<%d;++x)bg[y*800+x]=0x%08xu;' % (y, y+bh, x, x+bw, color & 0xffffffff))
    body += ['DWORD bd[7]={8,800,600,3200,0,0,DWORD(reinterpret_cast<uintptr_t>(bg.data()))};',
             'DWORD background=Method<Upload>(api,56)(api,bd);Check(background!=0,"bg");',
             'std::vector<unsigned char> plane(104*98*4);FILE* f=fopen("panel.bin","rb");Check(f!=nullptr,"panel");Check(fread(plane.data(),1,plane.size(),f)==plane.size(),"pixels");fclose(f);',
             'DWORD pd[7]={8,104,98,416,0,0,DWORD(reinterpret_cast<uintptr_t>(plane.data()))};',
             'DWORD panel=Method<Upload>(api,56)(api,pd);Check(panel!=0,"original slot texture");',
             'Check(SUCCEEDED(Method<Begin>(api,54)(api)),"begin");Method<Draw>(api,58)(api,background,0,0,0,255);',
             'Method<Draw>(api,58)(api,panel,52,150,0,255);Method<Draw>(api,58)(api,panel,262,150,0,255);']
    body += [text(50,110,'旧版三技能'), text(260,110,'修复后三技能'), text(470,110,'修复后四技能')]
    for index in range(3):
        name = names[index]
        body.append(text(round(50+14+(88-len(name.encode('gbk'))*6)/2), 150+18+index*20+3, name))
    for gi, px in ((0,260),(1,470)):
        for index, (x,y,bw,bh) in enumerate(geometry[gi][1]):
            name = names[index]
            text_width = len(name.encode('gbk'))*6
            assert text_width <= bw and 12 <= bh
            if gi==1:
                # Caption lies strictly inside its corresponding drawn frame.
                assert 332 <= x and x+bw <= 424 and y>=108+index*22 and y+bh<=128+index*22
            body.append(text(round(x-324+px+(bw-text_width)/2), round(y-98+150+(bh-12)/2), name))
    body += [text(50,290,'原版GFX · 1200x900 · 实际字体与槽位底图'),
             text(50,320,'四技能示例包含当前配置最长技能名：'+longest),
             'Check(SUCCEEDED(Method<End>(api,55)(api)),"end");',
             'auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);',
             'Check(SUCCEEDED(capture(device,L"skill-slots-1200x900.png")),"capture");']
    cpp = (native/'gfx_font_test.cpp').read_text(encoding='utf-8')
    start, end = cpp.index('    std::vector<DWORD> background'), cpp.index('    Method<Destroy>')
    setup = '''SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(Window));
Check(SetWindowPos(hwnd,nullptr,0,0,1200+frame.right-frame.left,900+frame.bottom-frame.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE),"resize");
RECT cr{};GetClientRect(hwnd,&cr);Check(cr.right==1200 && cr.bottom==900,"1200x900");
'''
    (out/'skills.cpp').write_text(cpp[:start]+setup+'\n'.join(body)+'\n'+cpp[end:], encoding='utf-8')
    common = [str(a.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE', '-I', str(native)]
    subprocess.run(common+['-shared', str(native/'gfx_asset_capture_test.cpp'), str(native/'window.cpp'), str(native/'qqt-scale-mingw.def'), '-Wl,--kill-at', '-luser32', '-lole32', '-luuid', '-lbcrypt', '-lwindowscodecs', '-o', str(out/'d3d8.dll')], check=True)
    subprocess.run(common+[str(out/'skills.cpp'), '-luser32', '-lole32', '-luuid', '-o', str(out/'skills.exe')], check=True)
    run = subprocess.run([str(out/'skills.exe')], cwd=out, capture_output=True, text=True, timeout=30)
    (out/'render.log').write_text(run.stdout+run.stderr, encoding='utf-8')
    run.check_returncode()
    assert hashes == {p: hashlib.sha256((client/p).read_bytes()).hexdigest() for p in inputs}
    (out/'receipt.json').write_text(json.dumps(dict(input_hashes=hashes, geometry=geometry, longest_skill=longest, limits=__doc__), indent=2, ensure_ascii=False), encoding='utf-8')
    print('PASS: original GFX 1200x900 three/four slot capture and current longest skill; inputs unchanged')


if __name__ == '__main__':
    main()
