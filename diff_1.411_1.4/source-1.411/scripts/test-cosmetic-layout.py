"""Check packed cosmetics: animation, borders, HD mappings and visible sizes."""
from pathlib import Path
import hashlib,json,struct,zipfile
from PIL import Image
ROOT=Path(__file__).resolve().parents[1]

def frames(data, expected_offset=(0,0)):
    assert data[:8]==b'QQF\x1aDIMG'
    count=struct.unpack_from('<I',data,16)[0];offset=40;out=[]
    for _ in range(count):
        _,x,y,mode,w,h,stride=struct.unpack_from('<Iii4I',data,offset)
        assert (x,y)==expected_offset and mode==8
        plane=data[offset+28:offset+28+w*h*4]
        out.append((Image.frombytes('RGBA',(w,h),plane,'raw','BGRA'),hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',mode,w,h)+plane).digest()))
        offset+=28+w*h*4
    assert offset==len(data)
    return out

def main():
    pins=json.loads((ROOT/'assets/cosmetic-layout/sources.json').read_text('utf8'))
    for name,digest in pins['files'].items():assert hashlib.sha256((ROOT/'assets/cosmetic-layout'/name).read_bytes()).hexdigest()==digest
    report={}
    release_pins={row['path']:row for row in json.loads((ROOT/'configs/build-inputs-manifest.json').read_text('utf8'))['files']}
    for category,number,count in [('bg',1002,6),('namecard',1001,6),('bomb',1001,4),('bomb',1002,4),('bomb',1003,4),('bomb',1004,4),('bomb',1005,4),('bg',1003,6),('namecard',1002,6)]:
        path=f'build-assets/resource-cache/item-zips/{category}/{category}{number}.zip'
        packed=(ROOT/path).read_bytes()
        assert release_pins[path]['bytes']==len(packed) and release_pins[path]['sha256']==hashlib.sha256(packed).hexdigest(),(path,'release input pin is stale')
        with zipfile.ZipFile(ROOT/path) as z:
            idx=z.read('payload/HDIndex.bin');records={idx[o:o+32]:idx[o+32:o+80] for o in range(12,len(idx),80)}
            for path in z.namelist():
                if '/object/' not in path or not path.endswith('.img'):continue
                origin=(-9,0) if category=='bomb' and number==1002 else (0,0)
                data=z.read(path)
                assert struct.unpack_from('<2i',data,24)==origin
                sequence=frames(data,origin);assert len(sequence)==count
                assert len({im.tobytes() for im,_ in sequence})==count,(path,'lost animation')
                bounds=[];high_sequence=[]
                for im,key in sequence:
                    alpha=im.getchannel('A');bounds.append(alpha.point(lambda a:255 if a>=128 else 0).getbbox())
                    if category in ('bg','namecard'):
                        assert alpha.getextrema()==(255,255),(path,'corner gap')
                    if category=='bomb' and number!=1004:
                        assert im.size==((64,57) if number==1002 else (46,57))
                        solid=alpha.point(lambda a:255 if a>=128 else 0).getbbox()
                        assert solid[0]>0 and solid[1]>0 and solid[2]<im.width and solid[3]<57,(path,solid,'clipped solid art')
                        assert (solid[2]-solid[0])*(solid[3]-solid[1])>=(1400 if number==1002 else 1000),(path,solid,'undersized body')
                        assert abs((solid[0]+solid[2])/2+origin[0]-23)<=0.5,(path,solid,'scene center drift')
                    record=records[key];lw,lh,pw,ph=struct.unpack_from('<4I',record)
                    assert (lw,lh)==im.size and (pw,ph)==(lw*2,lh*2)
                    blob=z.read('payload/res/qqt-hd/pixels/'+record[16:].hex()+'.bin')
                    assert hashlib.sha256(blob).digest()==record[16:]
                    assert len(blob)==16+pw*ph*4
                    high_sequence.append(Image.frombytes('RGBA',(pw,ph),blob[16:],'raw','BGRA'))
                if category=='bg' and number==1003:
                    # Regression: the original smoke animation warped the stage.
                    # Both planes freeze the fog core and skull, while metal stars pulse.
                    for plane in ([im for im,_ in sequence],high_sequence):
                        w,h=plane[0].size
                        for label,box in [('static fog',(round(w*.28),round(h*.56),round(w*.72),round(h*.72))),
                                          ('static skull',(round(w*.41),0,round(w*.59),round(h*.18)))]:
                            assert len({im.crop(box).tobytes() for im in plane})==1,(path,label)
                        assert len({im.crop((0,0,w,round(h*.36))).tobytes() for im in plane})==count,(path,'missing metal sweep')
                        for cx,cy in ((.303,.058),(.697,.058),(.151,.425),(.846,.355),(.50,.86)):
                            box=(round((cx-.025)*w),round((cy-.025)*h),round((cx+.025)*w),round((cy+.025)*h))
                            assert len({im.crop(box).tobytes() for im in plane})>1,(path,'missing star pulse',cx,cy)
                if category=='bomb' and number==1004:
                    expected=((2,18,42,55),(1,22,45,55),(2,19,42,55),(5,15,41,55))
                    for (im,_),bounds64 in zip(sequence,expected):
                        assert im.size==(46,57)
                        assert im.getchannel('A').point(lambda a:255 if a>64 else 0).getbbox()==bounds64
                    # Retain pearlescent translucency, not an opaque RGB sprite.
                    assert any(0<a<255 for a in sequence[0][0].getchannel('A').getdata())
                report[path]={'frames':count,'size':sequence[0][0].size,'solid_bounds':bounds,'scene_offset':origin}
    print(json.dumps({'passed':True,'assets':report},indent=2))
if __name__=='__main__':main()
