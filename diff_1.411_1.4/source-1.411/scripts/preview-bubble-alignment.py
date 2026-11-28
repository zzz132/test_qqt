"""Verify and render native/HD packed bubble placement; never launch the game."""
import argparse, hashlib, io, json, struct, subprocess, zipfile
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
NAMES = ['剑魄鎏睿', '幻月幽灵', '水晶南瓜', '极光漫舞（未改）']

def load(number, before=None):
    path = f'build-assets/resource-cache/item-zips/bomb/bomb{number}.zip'
    raw = subprocess.check_output(['C:/Program Files/Git/cmd/git.exe', '-c', 'safe.directory='+ROOT.as_posix(), 'show', before+':'+path], cwd=ROOT) if before else (ROOT/path).read_bytes()
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        files = {n: z.read(n) for n in z.namelist()}
    data = files[f'payload/object/bomb/bomb{number}_stand.img']
    idx = files['payload/HDIndex.bin']
    records = {idx[p:p+32]: idx[p+32:p+80] for p in range(12, len(idx), 80)}
    frames, p = [], 40
    for _ in range(struct.unpack_from('<I', data, 16)[0]):
        _, x, y, mode, w, h, stride = struct.unpack_from('<Iii4I', data, p)
        assert mode == 8
        pixels = data[p+28:p+28+w*h*4]
        key = hashlib.sha256(b'QQTHDS01'+struct.pack('<3I', mode, w, h)+pixels).digest()
        record = records[key]
        lw, lh, pw, ph = struct.unpack_from('<4I', record)
        assert (lw, lh, pw, ph) == (w, h, w*2, h*2)
        hd = files['payload/res/qqt-hd/pixels/'+record[16:].hex()+'.bin']
        assert hashlib.sha256(hd).digest() == record[16:]
        frames.append(dict(offset=(x,y), native=Image.frombytes('RGBA',(w,h),pixels,'raw','BGRA'), hd=Image.frombytes('RGBA',(pw,ph),hd[16:],'raw','BGRA')))
        p += 28+w*h*4
    assert p == len(data)
    return raw, files, frames

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--before', required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args(); args.output.mkdir(parents=True, exist_ok=True)
    pairs, evidence = [], []
    for n in range(1001,1005):
        old, ofiles, oframes = load(n,args.before); new, nfiles, nframes = load(n)
        assert set(ofiles) == set(nfiles)
        scene = f'payload/object/bomb/bomb{n}_stand.img'
        for path in ofiles:
            if n == 1004 or path != scene:
                assert ofiles[path] == nfiles[path], ('unexpected changed pixels/icon/HD',path)
        if n == 1004: assert old == new, 'Aurora archive must stay byte-identical'
        expected = (-9,0) if n != 1004 else (0,0)
        rows = []
        for index,(a,b) in enumerate(zip(oframes,nframes,strict=True)):
            assert a['offset'] == (0,0) and b['offset'] == expected
            for mode in ('native','hd'):
                assert a[mode].size == b[mode].size and a[mode].tobytes() == b[mode].tobytes(), 'rescaled/cropped artwork'
            solid = b['native'].getchannel('A').point(lambda a:255 if a>=128 else 0).getbbox()
            center = (solid[0]+solid[2])/2+b['offset'][0]
            assert abs(center-23)<=0.5, (n,index,center)
            rows.append({'frame':index,'offset':expected,'center_x':center,'native_size':b['native'].size,'hd_size':b['hd'].size})
        evidence.append({'resource':n,'native_and_hd_pixels_unchanged':True,'icon_and_hd_index_unchanged':True,'frames':rows})
        pairs.append((oframes,nframes))
    def text(im, xy, value, size=23, color='#eaf4ff'):
        ImageDraw.Draw(im).text(xy,value,font=ImageFont.truetype('C:/Windows/Fonts/msyh.ttc',size),fill=color)
    def board(index, mode='hd'):
        im=Image.new('RGBA',(1440,740),'#112333'); d=ImageDraw.Draw(im)
        text(im,(26,18),'泡泡定位修复 · 原资源前后对比',32)
        text(im,(26,67),'上：修改前    下：修改后    虚线：与极光一致的横向中心    同一倍率，未缩小图片',21,'#aac9df')
        text(im,(26,105),f'{"高清资源" if mode=="hd" else "普通资源"} · 第 {index+1}/4 帧 · 离线绘制，非游戏截图',20,'#aac9df')
        for col,(before,after) in enumerate(pairs):
            x=col*355+14; cx=x+174
            text(im,(x+36,150),NAMES[col],24)
            for row,frames in enumerate((before,after)):
                top=195+row*245
                d.rectangle((x,top,x+340,top+224),fill='#213647',outline='#425a6d')
                # Identical source origin and scale in both rows. Apply the
                # actual DIMG offsets, including when substituting HD planes.
                for gx in range(cx-180,cx+181,120):
                    if x<=gx<x+340:d.line((gx,top+10,gx,top+214),fill='#314c62')
                for gy in (top+72,top+192):d.line((x+1,gy,x+339,gy),fill='#314c62')
                text(im,(x+10,top+8),'修改前' if row==0 else '修改后',18,'#ffcf90' if row==0 else '#94e9c5')
                f=frames[index]; image=f[mode]; scale=3
                image=image.resize((f['native'].width*scale,f['native'].height*scale),Image.Resampling.NEAREST if mode=='native' else Image.Resampling.LANCZOS)
                im.alpha_composite(image,(cx-23*scale+f['offset'][0]*scale,top+32+f['offset'][1]*scale))
                for gy in range(top+28,top+215,12):d.line((cx,gy,cx,gy+5),fill='#ffde76',width=1)
            text(im,(x+35,682),'原图不变 · 向左 9 px' if col<3 else '资源文件逐字节未改',20,'#b6dcdf')
        return im.convert('RGB')
    boards=[board(i) for i in range(4)]
    boards[0].save(args.output/'bubble-alignment-before-after.png')
    boards[0].save(args.output/'bubble-alignment-before-after.gif',save_all=True,append_images=boards[1:],duration=400,loop=0,disposal=2)
    board(0,'native').save(args.output/'bubble-alignment-native.png')
    (args.output/'verification.json').write_text(json.dumps({'passed':True,'before':args.before,'game_launched':False,'preview_frame_ms':400,'preview_is_actual_game_speed':False,'resources':evidence},ensure_ascii=False,indent=2),encoding='utf-8')
    print('Verified 16 native/HD frame pairs, preserved icons and Aurora; rendered PNG/GIF.')

if __name__ == '__main__': main()
