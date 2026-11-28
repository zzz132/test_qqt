"""Run the shipping GFX directly in a private window against an integrated HD master set."""
import argparse
import hashlib
import importlib.util
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tempfile
from PIL import Image

PLANES = [
    ('object/ui/bg/bg_selroom.img',0,0,0),
    ('object/ui/selroom/tab_noItem.img',1,14,17),
    ('object/ui/selroom/tab_item.img',0,78,17),
    ('object/ui/selroom/tab_honor.img',0,142,17),
    ('object/bg/bg1001_stand.img',0,240,250),
    ('object/body/body14201_stand.img',0,247,261),
    ('object/pet/pet107_stand.img',12,332,286),
    ('object/ui/room/btn_ready.img',0,409,268),
]

def scenes(art,client,pack):
    index=(pack/'index.bin').read_bytes()
    assert index[:8]==b'QQTHDIM1' and len(index)==12+80*struct.unpack_from('<I',index,8)[0]
    rows={key:(w,h,W,H,blob) for key,w,h,W,H,blob in struct.iter_unpack('<32s4I32s',index[12:])}
    archive=art.ObjectArchive(client)
    source=bytearray(struct.pack('<I',len(PLANES)))
    reference=bytearray(source)
    for name,i,x,y in PLANES:
        frame=art.parse_dimg(archive.read(name)[0])['frames'][i]
        w,h,W,H,blob=rows[bytes.fromhex(art.source_key(frame))]
        data=art.frame_plane_bytes(frame)
        orig=struct.pack('<5I',x,y,frame['mode'],w,h)+data
        source+=orig
        if '/tab_' in name:
            assert (W,H)==(2*w,2*h)
            reference+=orig
            continue
        assert (W,H)==((3*w+1)//2,(3*h+1)//2)
        pixels=(pack.parent if pack==client/'res/qqt-hd/masters' else pack)/'pixels'
        master=(pixels/(blob.hex()+'.bin')).read_bytes()
        assert master[:16]==struct.pack('<8s2I',b'QTHDPIX1',W,H) and hashlib.sha256(master).digest()==blob
        image=Image.frombytes('RGBA',(W,H),master[16:],'raw','BGRA')
        native=image.convert('RGBa').resize((w,h),Image.Resampling.LANCZOS).convert('RGBA').tobytes('raw','BGRA')
        key=hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',8,w,h)+native).digest()
        assert key not in rows, 'Oracle must be drawn without a second asset substitution'
        reference+=struct.pack('<5I',x,y,8,w,h)+native
    return source,reference

def run(client,renderer,probe,art_reader,pack):
    import _winapi
    spec=importlib.util.spec_from_file_location('qqt_test_art_reader',art_reader)
    art=importlib.util.module_from_spec(spec);spec.loader.exec_module(art)
    source,reference=scenes(art,client,pack)
    with tempfile.TemporaryDirectory(prefix='qqt-master-art-') as tmp:
        folder=Path(tmp)
        for rel in ('GFX.dll','msvcp60.dll','res/GBK12.bmp','config/GFX.ini'):
            dest=folder/rel
            dest.parent.mkdir(parents=True,exist_ok=True);shutil.copyfile(client/rel,dest)
        shutil.copyfile(renderer,folder/'d3d8.dll');shutil.copyfile(probe,folder/'probe.exe')
        (folder/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n[Renderer]\nhdEnabled=1\n','ascii')
        base=(client/'res/qqt-hd').resolve(strict=True)
        base_mount=folder/'res/qqt-hd'
        base_mount.mkdir()
        shutil.copyfile(base/'index.bin',base_mount/'index.bin')
        base_pixels=base_mount/'pixels'
        _winapi.CreateJunction(str(base/'pixels'),str(base_pixels))
        shared=pack==base/'masters'
        overlay=base_mount/'masters' if shared else folder/'res/qqt-hd-masters'
        overlay.mkdir()
        shutil.copyfile(pack/'index.bin',overlay/'index.bin')
        shutil.copyfile(pack/'base.sha256',overlay/'base.sha256')
        mount=overlay/'pixels'
        if not shared:
            _winapi.CreateJunction(str(pack/'pixels'),str(mount))
        try:
            def draw(mode,data):
                (folder/'scene.bin').write_bytes(data)
                subprocess.run([folder/'probe.exe','output',mode],check=True,cwd=folder,
                               creationflags=subprocess.CREATE_NO_WINDOW,timeout=60)
                hashes=[]
                for phase,(w,h) in enumerate(((800,600),(1200,900),(960,720),(800,600))):
                    data=(folder/f'output-{phase}.bgra').read_bytes()
                    assert len(data)==w*h*4
                    rgb=Image.frombytes('RGB',(w,h),data,'raw','BGRX')
                    assert max(hi-lo for lo,hi in rgb.getextrema())>100
                    hashes.append(hashlib.sha256(rgb.tobytes()).digest())
                assert hashes[0]==hashes[3]
                return hashes
            displayed=draw('direct',source)
            assert draw('cached',source)==displayed
            assert draw('direct-small',source)==displayed
            assert draw('cached-small',source)==displayed
            assert draw('direct',reference)[0]==displayed[0]
            (folder/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n','ascii')
            off=draw('direct',source)
            assert off[0]==displayed[0] and off[1]==displayed[1]
            assert draw('cached',source)==off
            (folder/'config/HDUI.ini').write_text('[Renderer]\nhdEnabled=0\n','ascii')
            assert draw('direct',source)==off
            (folder/'config/HDUI.ini').write_text('[Renderer]\nhdEnabled=1\n','ascii')
            (overlay/'base.sha256').write_bytes(bytes(32))
            outdated=draw('direct',source)
            (overlay/'index.bin').unlink()
            assert outdated==draw('direct',source) and outdated!=displayed
        finally:
            if base_pixels.resolve()!=base/'pixels':raise RuntimeError('Unexpected base pixel junction')
            os.rmdir(base_pixels)
            if not shared:
                if mount.resolve()!=pack/'pixels':raise RuntimeError('Unexpected master pixel junction')
                os.rmdir(mount)
    print('Retail GFX draws matching master art at 1200x900 and cached 800x600 pixels with filters on, off and unset.')

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for name in ('client','renderer','probe'):parser.add_argument('--'+name,type=Path,required=True)
    parser.add_argument('--masters',type=Path)
    parser.add_argument('--asset-reader',type=Path,default=Path(__file__).with_name('build-character-xbrz-hd.py'))
    args=parser.parse_args()
    default=args.client/'res/qqt-hd/masters'
    pack=(args.masters or (default if default.is_dir() else args.client/'res/qqt-hd-masters')).resolve(strict=True)
    run(args.client.resolve(strict=True),args.renderer.resolve(strict=True),args.probe.resolve(strict=True),args.asset_reader,pack)
