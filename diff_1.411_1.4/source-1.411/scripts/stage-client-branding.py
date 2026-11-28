"""Stage project links/account labels and remove retired studio/version logos.

Run on a disposable assembled client after UI/HD staging, before final hashes.
Never substitutes authentication, game endpoints or the item-resource CDN.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import re
import struct
import sys
import zlib
import retired_login_art as retired

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT/'build-assets/pytools'))
from xdis.load import load_module
import pefile

SITE = b'https://hjqt.com'
WEB = re.compile(rb'https?://(?:(?:new|app\.)?qqtang\.qq\.com|jade\.qq\.com|ptlogin\.qq\.com/jump)(?:[^\x00\s<>\"\']*)', re.I)
ENCODED_WEB = re.compile(rb'https?%3a%2f%2f(?:newqqtang|app\.qqtang|qqtang|jade)\.qq\.com[^\x00\s<>\"\']*', re.I)
BARE_WEB = re.compile(rb'(?<![a-z0-9_.-])(?:(?:new|app\.)?qqtang\.qq\.com|jade\.qq\.com)(?![a-z0-9_.-])', re.I)
SHORTCUT = '堂屿旧梦官网.url'
# The hidden section billboard still carries this obsolete launch teaser in
# the retail Python constants. Remove it from assembled clients as well.
SECTION_TEASER = 'QQ堂， 即将推出!'

def helper(name):
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'), ROOT/'scripts'/(name+'.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module

def replace_text(value):
    value = WEB.sub(SITE, value)
    value = ENCODED_WEB.sub(b'https%3A%2F%2Fhjqt.com', value)
    value = BARE_WEB.sub(b'hjqt.com', value)
    for encoding in ('gbk', 'utf-8'):
        for old, new in [('QQ号码', '账号'), ('QQ密码', '密码'), ('QQ号', '账号')]:
            value = value.replace(old.encode(encoding), new.encode(encoding))
    return value

def write(path, data):
    temporary = path.with_name(path.name+'.branding-tmp')
    temporary.write_bytes(data)
    os.replace(temporary, path)

def code_shape(code):
    # xdis exposes empty Python 2 byte strings as str and GBK strings as
    # bytes. Both retain their original marshal tag when edited below.
    return (code.co_code, code.co_names, code.co_varnames,
            tuple(code_shape(c) if hasattr(c, 'co_consts') else
                  'text' if isinstance(c, (str, bytes)) else type(c).__name__
                  for c in code.co_consts))

def pyc(path, check=False):
    original = path.read_bytes()
    version, _, _, before, *_ = load_module(str(path))
    if version != (2, 3): raise ValueError('Requires Python 2.3: '+str(path))
    scanner = helper('patch-python23-item-registry').Marshal23Scanner(original)
    edits = []
    def walk(offset, constants=False):
        start = offset; tag = chr(original[offset]); offset += 1
        if tag in ('s', 't', 'u'):
            length = scanner.int32(offset); offset += 4
            value = original[offset:offset+length]
            if constants:
                new = retired.replace_resource(replace_text(value))
                if path.name.lower() == 'uiselsect.pyc':
                    for encoding in ('gbk', 'utf-8'):
                        if new.strip() == SECTION_TEASER.encode(encoding):
                            new = b''
                if new != value:
                    edits.append((start, offset+length, tag.encode()+struct.pack('<i',len(new))+new))
            return offset+length
        if tag in ('(', '['):
            count = scanner.int32(offset); offset += 4
            for _ in range(count): offset = walk(offset, constants)
            return offset
        if tag == 'c':
            offset += 16
            for field in range(8): offset = walk(offset, field==1)
            return walk(offset+4, False)
        return scanner.skip(start)
    if walk(8) != len(original): raise ValueError('Trailing Python marshal data')
    if check and edits: raise ValueError('Stale project link/account/retired text: '+str(path))
    if not edits: return 0
    output = original
    for start,end,value in reversed(edits): output = output[:start]+value+output[end:]
    temporary = path.with_name(path.name+'.branding-tmp')
    temporary.write_bytes(output)
    try:
        ver,_,_,after,*_=load_module(str(temporary))
        if ver!=(2,3) or code_shape(after)!=code_shape(before):
            raise ValueError('Branding changed Python code or constant indexes')
        os.replace(temporary,path)
    finally:
        temporary.unlink(missing_ok=True)
    return len(edits)

def native_text(path, check=False):
    raw = path.read_bytes(); patched = bytearray(raw); changed = 0
    with pefile.PE(data=raw) as pe:
        for section in pe.sections:
            # UI literals belong to read-only data. Never patch instructions,
            # VERSIONINFO, TLS, certificates, or arbitrary binary blobs here.
            if section.Characteristics & 0x20000000 or section.Name.rstrip(b'\0') == b'.rsrc': continue
            start = section.PointerToRawData; data = raw[start:start+section.SizeOfRawData]
            for match in re.finditer(rb'[\x09\x0a\x0d\x20-\xff]{5,}\x00',data):
                old = match.group()[:-1]; new = replace_text(old)
                if old == new: continue
                if len(new)>len(old): raise ValueError('Native branding text cannot grow')
                if check: raise ValueError('Stale native project link/account text: '+str(path))
                at=start+match.start()
                patched[at:at+len(old)]=new+b'\0'*(len(old)-len(new))
                changed+=1
        for section in pe.sections:
            if section.Characteristics & 0x20000000:
                a=section.PointerToRawData;b=a+section.SizeOfRawData
                if raw[a:b]!=patched[a:b]: raise ValueError('Executable code changed')
    if changed: write(path,patched)
    return changed

def archive_rows(root):
    data=(root/'data/object.idx').read_bytes()
    version,count,offset,size=struct.unpack_from('<4I',data)
    if version!=100 or offset!=16 or len(data)!=offset+size: raise ValueError('Unknown object index')
    rows=[]
    for _ in range(count):
        n=struct.unpack_from('<H',data,offset)[0];offset+=2
        name=data[offset:offset+n];offset+=n
        number,start,expanded,compressed=struct.unpack_from('<4I',data,offset);offset+=16
        if number!=0: raise ValueError('Unsupported object package number')
        rows.append((name,start,expanded,compressed))
    if offset!=len(data): raise ValueError('Trailing object index data')
    return rows

def remove_logo(root, check=False):
    rows=archive_rows(root)
    removed=[r for r in rows if retired.is_retired(r[0].decode('ascii'))]
    keys=set(retired.SOURCE_KEYS)
    package_path=root/'data/object.pkg';index_path=root/'data/object.idx'
    package=package_path.read_bytes()
    for _,start,expanded,size in removed:
        blob=zlib.decompress(package[start:start+size])
        _,frames=helper('stage-hd-ui').native_frames(blob)
        if len(blob)!=expanded: raise ValueError('Invalid logo resource')
        keys.update(bytes.fromhex(f['source_key']) for f in frames if f)
    if check and removed: raise ValueError('Retired login art remains indexed')
    if removed:
        kept=[r for r in rows if r not in removed];out=bytearray();records=bytearray();ranges={}
        for name,start,expanded,size in kept:
            compressed=package[start:start+size]
            if len(compressed)!=size: raise ValueError('Invalid compressed resource bounds')
            span=(start,size)
            if span not in ranges:
                ranges[span]=len(out);out.extend(compressed)
            records.extend(struct.pack('<H',len(name))+name+struct.pack('<4I',0,ranges[span],expanded,size))
        new_index=struct.pack('<4I',100,len(kept),16,len(records))+records
        # Every retained compressed image stays byte-identical at its new offset.
        for _,start,_,size in kept:
            at=ranges[start,size]
            if out[at:at+size]!=package[start:start+size]: raise ValueError('Other art changed')
        write(package_path,out);write(index_path,new_index)
    for relative in retired.RETIRED:
        loose=root/relative
        if loose.exists():
            if check: raise ValueError('Retired login art remains loose: '+relative)
            loose.unlink()
    live=set()
    obsolete_pixels=set(retired.PIXEL_HASHES)
    hd=root/'res/qqt-hd/index.bin'
    if hd.is_file():
        data=hd.read_bytes()
        if data[:8]!=b'QQTHDIM1' or len(data)!=12+struct.unpack_from('<I',data,8)[0]*80:
            raise ValueError('Unknown HD index')
        records=[data[i:i+80] for i in range(12,len(data),80)]
        deleted=[r for r in records if r[:32] in keys]
        kept=[r for r in records if r[:32] not in keys]
        if check and deleted: raise ValueError('Retired login art remains in HD index')
        if deleted:
            write(hd,b'QQTHDIM1'+struct.pack('<I',len(kept))+b''.join(kept))
        live={r[48:80] for r in kept}
        obsolete_pixels.update(r[48:80] for r in deleted)
    for digest in obsolete_pixels-live:
        pixel=root/'res/qqt-hd/pixels'/(digest.hex()+'.bin')
        if pixel.exists():
            if check: raise ValueError('Retired login HD pixels remain')
            pixel.unlink()
    retired.check_absent(root)
    return len(removed)

def stage(root, check=False):
    counts={'python_strings':0,'native_strings':0}
    for path in sorted((root/'res/uiRes').rglob('*.pyc')): counts['python_strings']+=pyc(path,check)
    # Only the game EXE and native game browser modules own these UI literals.
    for name in ('Client.exe','QQTSection.dll','QQTModules.dll','QQTLiveUpdate.exe','QQTTempDll.dll'):
        if (root/name).is_file(): counts['native_strings']+=native_text(root/name,check)
    desired=b'[InternetShortcut]\r\nURL='+SITE+b'/\r\n'
    shortcut=root/SHORTCUT
    if check:
        if not shortcut.is_file() or shortcut.read_bytes()!=desired: raise ValueError('Missing project shortcut')
    else: write(shortcut,desired)
    for old in ('琳琅天上官网.url',):
        if (root/old).exists():
            if check: raise ValueError('Old studio shortcut remains')
            (root/old).unlink()
    counts['logo_resources_removed']=remove_logo(root,check)
    return counts

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',required=True,type=Path)
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args()
    print('PASS:',stage(args.client_root.resolve(),args.check))
