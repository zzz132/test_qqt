"""Bundle verified original-GFX textures; exclude synthetic test patterns."""
import argparse,hashlib,json,pathlib,shutil,struct,zlib
def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--fixtures',type=pathlib.Path,nargs='+',required=True);p.add_argument('--output',type=pathlib.Path,required=True);a=p.parse_args()
    if a.output.exists():raise ValueError('Preserve existing material pack; use a new output')
    a.output.mkdir(parents=True);assets={};pixels=0;inventory=[]
    for fixture in a.fixtures:
        receipt=json.loads((fixture/'capture-receipt.json').read_text(encoding='utf-8'))
        if receipt['exit_code']!=0 or receipt['frames']<1:raise ValueError('Incomplete GFX fixture')
        inventory.extend(json.loads((fixture/'inputs.json').read_text(encoding='utf-8')))
        for file in sorted((fixture/'scene-assets').glob('*.z')):
            encoded=file.read_bytes();raw=zlib.decompress(encoded);w,h=struct.unpack_from('<HH',raw,36);key=hashlib.sha256(raw[36:]).hexdigest()
            if raw[:4]!=b'QSA2' or raw[40:44]!=b'RGBA' or raw[4:36].hex()!=key or len(raw)!=44+w*h*4:raise ValueError('Texture digest mismatch')
            # GFX tiles and pads the two synthetic fixture backgrounds. Ignore
            # transparent padding when identifying them; keep white glyphs.
            probes={bytes((27,47,66,255)),bytes((24,140,199,255))}
            first=next((raw[at:at+4] for at in range(44,len(raw),4) if raw[at+3]),None)
            if first in probes and all(raw[at+3]==0 or raw[at:at+4]==first for at in range(44,len(raw),4)):continue
            if key not in assets:
                if len(assets)>=128 or pixels+w*h*4>32*1024*1024:raise ValueError('APK material budget exceeded')
                assets[key]=encoded;pixels+=w*h*4
    if not assets:raise ValueError('No real game materials')
    for key,data in assets.items():(a.output/(key+'.z')).write_bytes(data)
    (a.output/'index.txt').write_bytes((''.join(k+'\n' for k in sorted(assets))).encode('ascii'))
    report={'format':'QSA2/zlib','textures':len(assets),'decoded_rgba_bytes':pixels,'compressed_bytes':sum(map(len,assets.values())),'resources':inventory,'source':'version-pinned GFX texture output; source client read-only'}
    (a.output/'material-receipt.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8');print(json.dumps({k:v for k,v in report.items() if k!='resources'},ensure_ascii=False))
if __name__=='__main__':main()
