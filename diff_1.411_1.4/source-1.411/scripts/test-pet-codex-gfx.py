"""Render codex text/layout through original GFX at 1200x900, hidden and offline.

This is an engine text/layout probe, not a full Client UI screenshot: pet icons,
native widget clipping/hit testing and inherited native outlines are not rendered.
Source layout, captions, colors and the actual GBK font are used; no browser.
"""
import argparse
import ast
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import time


def legacy_scene(source, page, pending=False, verify_edges=True):
    class Label:
        textsize = 12
        textstyle = 0
        drawcolor = (255, 255, 255, 255)
    class Static: pass
    texts, shown, bars = {}, {}, []
    ns = dict(TButton=Label, TDlg=Label, TStatic=Label, TLabel=Label, Static=Static,
              dt_center=1, dt_vcenter=4, qqtPetCodexTime=time,
              Win_SetText=lambda path, value: texts.__setitem__(path, value),
              Win_SetImg=lambda *a: None, Win_ShowWidget=lambda p, v: shown.__setitem__(p, v),
              Win_Timer=lambda *a: None, Win_GetCurScreen=lambda: 'selRoom',
              ui_setCapture=lambda *a: None, SectionChat=lambda *a: None, RoomChat=lambda *a: None,
              SetWisperPlayer=lambda *a: None,
              sc_drawBar=lambda *a: bars.append(a))
    names = {'qqtMakePetCodexCard', 'qqtRequestPetCodexPage', 'qqtShowPetCodexPage',
             'qqtUpdatePetCodexMessage', 'qqtOpenPetCodex', 'qqtClosePetCodex',
             'qqtBlueColor', 'qqtRoundBox', 'qqtGlossBox'}
    nodes = []
    for node in ast.parse(source).body:
        if isinstance(node, (ast.FunctionDef, ast.ClassDef)) and (
                node.name.startswith(('qqtPetCodex', 'QQTPetCodex')) or node.name in names):
            nodes.append(node)
        elif isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id.startswith('qqtPetCodex') for t in node.targets):
            nodes.append(node)
    exec(compile(ast.Module(body=nodes, type_ignores=[]), 'codex-source-layout', 'exec'), ns)
    ns['qqtOpenPetCodex']()
    ns['qqtRequestPetCodexPage'](page)
    rows = ns['qqtPetCodexCards'][page*12:page*12+12]
    version = 3 if 'qqtPetCodexDeadline' in ns else 2
    if not pending:
        states = (0, 1, 2, 3) if version == 3 else (0, 1, 2)
        reply = '宠物图鉴|%d,%d,65,16,4550,5050,4050,910,4600|' % (version, page)
        reply += ';'.join('%d,%d' % (row[0], states[i % len(states)]) for i, row in enumerate(rows))
        assert ns['qqtUpdatePetCodexMessage'](reply) == 1
    dialog = ns['QQTPetCodexDialog']
    dialog.OnDraw()
    bounds = dialog.rect
    labels = []

    def label(widget, path, ox, oy, pw, ph):
        x, y, w, h = widget.rect
        assert x >= 0 and y >= 0 and x+w <= pw and y+h <= ph, (path, widget.rect)
        caption = texts.get(path, getattr(widget, 'caption', ''))
        if not caption: return
        size = widget.textsize
        if version == 3:
            assert size >= 16 and widget.drawflag == 32, (path, 'small caption')
            if verify_edges:
                assert widget.textEdgeType == -1, (path, 'native glyph outline still enabled')
        # The retail bitmap font advances one half-em per GBK byte. Leave
        # vertical space as well; this catches long names and dual bonuses.
        width = len(caption.encode('gbk')) * size / 2
        assert width <= w and size <= h, (path, caption, size, width, w, h)
        style = widget.textstyle
        tx = ox + x + ((w-width)/2 if style & 1 else 0)
        ty = oy + y + ((h-size)/2 if style & 4 else 0)
        r, g, b, a = widget.drawcolor
        labels.append(dict(path=path, text=caption, x=round(tx), y=round(ty), size=size,
                           color=(a<<24)|(r<<16)|(g<<8)|b, rect=[ox+x, oy+y, w, h]))

    ox, oy, width, height = bounds
    assert ox >= 0 and oy >= 0 and ox+width <= 800 and oy+height <= 600
    for name in ('title', 'summary1', 'summary2', 'rule', 'rule2', 'progress', 'refresh', 'close', 'previous', 'next'):
        widget = getattr(dialog.children, name, None)
        if widget is None: continue
        if name in ('refresh', 'close', 'previous', 'next'):
            before = len(bars)
            widget.OnDraw()
            painted = bars[before:]
            bx, by, bw, bh = widget.rect
            assert (min(b[0] for b in painted), min(b[1] for b in painted),
                    max(b[0]+b[2] for b in painted), max(b[1]+b[3] for b in painted)) == (
                        ox+bx, oy+by, ox+bx+bw, oy+by+bh), 'Button paint differs from hit rectangle'
        label(widget, 'UI.qqtPetCodex.'+name, ox, oy, width, height)
    for index in range(len(rows)):
        card = ns['qqtMakePetCodexCard'](index)
        x, y, w, h = card.rect
        assert 0 <= x and x+w <= width and 0 <= y and y+h <= height
        for name in ('label', 'rank', 'status', 'bonus1', 'bonus2'):
            label(getattr(card.children, name), 'UI.qqtPetCodex.card%d.%s' % (index, name), ox+x, oy+y, w, h)
    return dict(page=page, bounds=bounds, labels=labels, bars=bars, source_cards=ns['qqtPetCodexCards'])



def scene(source, page, pending=False, verify_edges=True):
    if 'class QQTPetCodexHelpDialog' not in source:
        return legacy_scene(source,page,pending,verify_edges)
    spec=importlib.util.spec_from_file_location('codex_fixture',Path(__file__).with_name('test-pet-codex-ui.py'))
    fixture=importlib.util.module_from_spec(spec);spec.loader.exec_module(fixture)
    ns,_,_=fixture.load_callbacks(source)
    ns['qqtOpenPetCodex']()
    if not pending:
        states={c[0]:i%4 for i,c in enumerate(ns['qqtPetCodexCards'])}
        fixture.complete(ns,states=states)
        for i in range(page):ns['qqtPetCodexTurnPage'](1)
    model=ns['_layout'];labels=[]
    for path,widget in model.widgets.items():
        if not model.shown(path):continue
        caption=model.texts.get(path,getattr(widget,'caption',''))
        if not caption:continue
        x,y,w,h=model.rects[path];size=widget.textsize
        width=len(caption.encode('gbk'))*size/2
        assert width<=w and size<=h,(path,caption,width,w)
        if verify_edges:assert widget.textEdgeType==-1
        style=widget.textstyle
        tx=x+((w-width)/2 if style&ns['dt_center'] else 0)
        ty=y+((h-size)/2 if style&ns['dt_vcenter'] else 0)
        r,g,b,a=model.colors.get(path,widget.drawcolor)
        labels.append(dict(path=path,text=caption,x=round(tx),y=round(ty),size=size,
                           color=(a<<24)|(r<<16)|(g<<8)|b,rect=[x,y,w,h]))
    return dict(page=page,bounds=ns['QQTPetCodexDialog'].rect,labels=labels,
                bars=[(40,26,720,548,0xffe6f3f8)],source_cards=ns['qqtPetCodexCards'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--baseline-source', type=Path)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    native = root/'native/qqt-scale'
    client, out = args.client.resolve(), args.output.resolve()
    if out.exists() or out.is_relative_to(client) or client.is_relative_to(out):
        raise ValueError('Use fresh output outside client')
    out.mkdir(parents=True)
    source = (root/'scripts/feature-ui/uiMain.py').read_text(encoding='utf-8')
    scenes = [('page-%d' % (page+1), scene(source, page)) for page in range(6)]
    scenes.append(('loading', scene(source, 0, True)))
    if args.baseline_source:
        baseline = scene(args.baseline_source.read_text(encoding='utf-8'), 0, verify_edges=False)
        assert baseline['source_cards'] == scenes[0][1]['source_cards'], 'Reward data changed'
        scenes.insert(0, ('before-page-1', baseline))
    inputs = ('GFX.dll', 'msvcp60.dll', 'res/GBK12.bmp', 'config/GFX.ini')
    hashes = {p: hashlib.sha256((client/p).read_bytes()).hexdigest() for p in inputs}
    if hashes['GFX.dll'] != 'a05e88b2c814287fd16f6965e885841acd4f469d81e60e7b0f6d4d67569ef386':
        raise ValueError('Unknown engine')
    for p in inputs:
        (out/p).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(client/p, out/p)
    (out/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n', encoding='ascii')
    calls = []
    for name, data in scenes:
        calls.append('{ std::vector<DWORD> background(800*600,0xff24303a);')
        for x, y, w, h, color in data['bars']:
            calls.append('for(int y=%d;y<%d;++y)for(int x=%d;x<%d;++x)background[y*800+x]=0x%08xu;' % (y, y+h, x, x+w, color & 0xffffffff))
        calls.append('DWORD desc[7]={8,800,600,3200,0,0,DWORD(reinterpret_cast<uintptr_t>(background.data()))};')
        calls.append('DWORD img=Method<Upload>(api,56)(api,desc); Check(img!=0,"background");')
        calls.append('Check(SUCCEEDED(Method<Begin>(api,54)(api)),"begin");Method<Draw>(api,58)(api,img,0,0,0,255);')
        for row in data['labels']:
            text = ''.join('\\%03o' % c for c in row['text'].encode('gbk'))
            calls.append('Method<Text>(api,60)(api,%d,%d,"%s",0x%08xu,%d);' % (row['x'], row['y'], text, row['color'], row['size']))
        calls.append('Check(SUCCEEDED(Method<End>(api,55)(api)),"end");')
        calls.append('auto* device=*reinterpret_cast<IDirect3DDevice8**>(static_cast<char*>(api)+0x24);')
        calls.append('Check(SUCCEEDED(capture(device,L"%s.png")),"capture");}' % name)
    cpp = (native/'gfx_font_test.cpp').read_text(encoding='utf-8')
    start, end = cpp.index('    std::vector<DWORD> background'), cpp.index('    Method<Destroy>')
    setup = '''SetWindowLongPtrW(hwnd,GWLP_WNDPROC,LONG_PTR(Window));
    Check(SetWindowPos(hwnd,nullptr,0,0,1200+frame.right-frame.left,900+frame.bottom-frame.top,SWP_NOMOVE|SWP_NOZORDER|SWP_NOACTIVATE),"1200 resize");
    RECT clientRect{};GetClientRect(hwnd,&clientRect);Check(clientRect.right==1200 && clientRect.bottom==900,"1200x900");
'''
    (out/'codex-gfx.cpp').write_text(cpp[:start]+setup+'\n'.join(calls)+'\n'+cpp[end:], encoding='utf-8')
    common = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE', '-I', str(native)]
    subprocess.run(common+['-shared', str(native/'gfx_asset_capture_test.cpp'), str(native/'window.cpp'), str(native/'qqt-scale-mingw.def'), '-Wl,--kill-at', '-luser32', '-lole32', '-luuid', '-lbcrypt', '-lwindowscodecs', '-lgdi32', '-o', str(out/'d3d8.dll')], check=True)
    subprocess.run(common+[str(out/'codex-gfx.cpp'), '-luser32', '-lole32', '-luuid', '-o', str(out/'codex-gfx.exe')], check=True)
    result = subprocess.run([str(out/'codex-gfx.exe')], cwd=out, capture_output=True, text=True, timeout=30)
    (out/'render.log').write_text(result.stdout+result.stderr, encoding='utf-8')
    result.check_returncode()
    assert hashes == {p: hashlib.sha256((client/p).read_bytes()).hexdigest() for p in inputs}
    (out/'layout.json').write_text(json.dumps(dict(input_hashes=hashes, scenes=scenes, limitation=__doc__), ensure_ascii=False, indent=2), encoding='utf-8')
    print('PASS: original GFX 1200x900 text/layout, six pages, longest names, status and dual bonuses; live inputs unchanged')


if __name__ == '__main__':
    main()
