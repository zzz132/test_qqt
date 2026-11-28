"""Set project metadata on staged native game modules, preserving code/resources.

This changes VERSIONINFO CompanyName, not an Authenticode certificate publisher.
Call on a staged executable before the release builder records final hashes.
"""
import argparse
import ctypes
from ctypes import wintypes
from pathlib import Path
import os
import shutil
import struct
import sys
import tempfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'build-assets/pytools'))
import pefile

COMPANY = '堂屿旧梦玩家自制'
COPYRIGHT = COMPANY
NATIVE_NAMES = {'client.exe', 'core.dll', 'netcenter.dll', 'insttxsso.exe',
                'tenfact.dll', 'tenqqt.dll', 'vqqsdl.dll'}

def align(n):
    return (n + 3) & ~3

def parse_block(data, start=0):
    length, count, kind = struct.unpack_from('<HHH', data, start)
    end = start + length
    if length < 8 or end > len(data):
        raise ValueError('Invalid VERSIONINFO block')
    pos = start + 6
    key_end = pos
    while key_end + 2 <= end and data[key_end:key_end+2] != b'\0\0':
        key_end += 2
    if key_end + 2 > end:
        raise ValueError('Unterminated VERSIONINFO key')
    key = data[pos:key_end].decode('utf-16le')
    pos = align(key_end + 2)
    size = count * (2 if kind else 1)
    value = data[pos:pos+size]
    if len(value) != size or pos + size > end:
        raise ValueError('Invalid VERSIONINFO value')
    pos = align(pos + size)
    children = []
    while pos + 6 <= end and struct.unpack_from('<H', data, pos)[0]:
        child, child_end = parse_block(data, pos)
        children.append(child)
        pos = align(child_end)
    return {'key': key, 'kind': kind, 'value': value, 'children': children}, end

def encode_block(node):
    value = node['value']
    result = b'\0'*6 + (node['key']+'\0').encode('utf-16le')
    result += b'\0'*(align(len(result))-len(result))
    result += value
    for child in node['children']:
        result += b'\0'*(align(len(result))-len(result))
        result += encode_block(child)
    count = len(value)//2 if node['kind'] else len(value)
    return struct.pack('<HHH', len(result), count, node['kind']) + result[6:]

def set_company(node, company):
    count = 0
    for child in node['children']:
        count += set_company(child, company)
    if node['key'] == 'CompanyName':
        node['value'] = (company+'\0').encode('utf-16le')
        count += 1
    return count

def set_identity(node, company, copyright_text, client=False):
    count = set_company(node, company)
    def visit(current):
        keys = {c['key'] for c in current['children']}
        if 'CompanyName' in keys and 'LegalCopyright' not in keys:
            current['children'].append({'key':'LegalCopyright','kind':1,
                'value':(copyright_text+'\0').encode('utf-16le'),'children':[]})
        for child in current['children']:
            if child['key'] == 'LegalCopyright':
                child['value'] = (copyright_text+'\0').encode('utf-16le')
            elif child['key'] == 'LegalTrademarks':
                value = child['value'].decode('utf-16le').rstrip('\0')
                if 'tencent' in value.lower() or '腾讯' in value:
                    child['value'] = (company+'\0').encode('utf-16le')
            elif client and child['key'] in ('FileDescription', 'ProductName'):
                child['value'] = ('堂屿旧梦客户端\0').encode('utf-16le')
            elif child['key'] in ('FileDescription', 'ProductName'):
                value = child['value'].decode('utf-16le').rstrip('\0')
                if 'Tencent' in value:
                    child['value'] = (value.replace('Tencent', '堂屿旧梦')+'\0').encode('utf-16le')
            visit(child)
    visit(node)
    return count

def inspect(path, allow_signed=False):
    versions, other = {}, {}
    with pefile.PE(str(path)) as pe:
        if pe.FILE_HEADER.Machine != 0x14c:
            raise ValueError('Requires the x86 native client')
        if not allow_signed and pe.OPTIONAL_HEADER.DATA_DIRECTORY[pefile.DIRECTORY_ENTRY['IMAGE_DIRECTORY_ENTRY_SECURITY']].Size:
            raise ValueError('Signed EXE: VERSIONINFO cannot change a certificate publisher')
        code = [(s.VirtualAddress, pe.get_data(s.VirtualAddress,s.SizeOfRawData))
                for s in pe.sections if s.Characteristics & 0x20000000]
        for kind in pe.DIRECTORY_ENTRY_RESOURCE.entries:
            for name in kind.directory.entries:
                for lang in name.directory.entries:
                    entry = lang.data.struct
                    key = (kind.name or kind.id, name.name or name.id, lang.id)
                    data = pe.get_data(entry.OffsetToData,entry.Size)
                    if kind.id == 16:
                        if name.name is not None:
                            raise ValueError('Unsupported named version resource')
                        versions[(name.id,lang.id)] = data
                    else:
                        other[tuple(map(str,key))] = data
    if not versions:
        raise ValueError('Missing VERSIONINFO resource')
    return code, other, versions

def update(path, versions):
    api = ctypes.WinDLL('kernel32',use_last_error=True)
    api.BeginUpdateResourceW.argtypes=[wintypes.LPCWSTR,wintypes.BOOL]
    api.BeginUpdateResourceW.restype=wintypes.HANDLE
    api.UpdateResourceW.argtypes=[wintypes.HANDLE,ctypes.c_void_p,ctypes.c_void_p,wintypes.WORD,ctypes.c_void_p,wintypes.DWORD]
    api.UpdateResourceW.restype=wintypes.BOOL
    api.EndUpdateResourceW.argtypes=[wintypes.HANDLE,wintypes.BOOL]
    api.EndUpdateResourceW.restype=wintypes.BOOL
    handle = api.BeginUpdateResourceW(str(path),False)
    if not handle:
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        for (name,language),data in versions.items():
            buffer = ctypes.create_string_buffer(data)
            if not api.UpdateResourceW(handle,16,name,language,buffer,len(data)):
                raise ctypes.WinError(ctypes.get_last_error())
    except Exception:
        api.EndUpdateResourceW(handle,True)
        raise
    if not api.EndUpdateResourceW(handle,False):
        raise ctypes.WinError(ctypes.get_last_error())

def clear_obsolete_signature(path):
    raw = bytearray(path.read_bytes())
    with pefile.PE(data=raw) as pe:
        security = pe.OPTIONAL_HEADER.DATA_DIRECTORY[4]
        start, size = security.VirtualAddress, security.Size
        if not size: return
        if pe.OPTIONAL_HEADER.DllCharacteristics & 0x80:
            raise ValueError('Cannot alter a FORCE_INTEGRITY module')
        if start < pe.OPTIONAL_HEADER.SizeOfHeaders or start+size > len(raw):
            raise ValueError('Invalid certificate table')
        for section in pe.sections:
            if start < section.PointerToRawData+section.SizeOfRawData and start+size > section.PointerToRawData:
                raise ValueError('Certificate table overlaps a PE section')
        struct.pack_into('<2I', raw, security.get_file_offset(), 0, 0)
        raw[start:start+size] = b'\0'*size
    path.write_bytes(raw)

def native_paths(root):
    paths = []
    for path in sorted(root.iterdir()):
        if path.suffix.lower() not in ('.exe', '.dll', '.pyd'): continue
        with pefile.PE(str(path)) as pe:
            strings = {}
            for group in getattr(pe, 'FileInfo', []):
                for info in group:
                    if info.Key == b'StringFileInfo':
                        for table in info.StringTable: strings.update(table.entries)
            if b'CompanyName' not in strings: continue
            values = b' '.join(strings.values()).lower()
            known = path.name.lower() in NATIVE_NAMES or path.name.lower().startswith('qqt')
            if known or b'tencent' in values or '腾讯'.encode('utf-8') in values or COMPANY.encode('utf-8') in values:
                paths.append(path)
    return paths

def patch(path,company=COMPANY,check=False,copyright_text=COPYRIGHT,strip_signature=False):
    code, other, versions = inspect(path, allow_signed=strip_signature and not check)
    expected = {}
    for key,data in versions.items():
        node,_ = parse_block(data)
        if not set_identity(node,company,copyright_text,path.name.lower()=='client.exe'):
            raise ValueError('Missing CompanyName string')
        expected[key] = encode_block(node)
    if check:
        for key,data in versions.items():
            node,_ = parse_block(data)
            if encode_block(node) != expected[key]:
                raise ValueError('Client CompanyName does not match')
        return
    if all(encode_block(parse_block(data)[0]) == expected[key] for key,data in versions.items()):
        # Check mode also requires the old signing identity to be absent.
        try:
            inspect(path)
            return
        except ValueError:
            if not strip_signature: raise
    # Prepare and verify a complete copy before replacing the caller's file.
    # In-use executables fail replacement; no running game is terminated.
    with tempfile.TemporaryDirectory(prefix='qqt-publisher-',dir=path.parent) as temp:
        staged=Path(temp)/path.name
        shutil.copy2(path,staged)
        if strip_signature: clear_obsolete_signature(staged)
        update(staged,expected)
        after_code,after_other,after_versions=inspect(staged)
        if after_code != code or after_other != other or after_versions != expected:
            raise ValueError('Publisher update altered code or unrelated resources')
        patch(staged,company,check=True,copyright_text=copyright_text)
        os.replace(staged,path)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    targets=parser.add_mutually_exclusive_group(required=True)
    targets.add_argument('--client',type=Path)
    targets.add_argument('--client-root',type=Path)
    parser.add_argument('--company',default=COMPANY)
    parser.add_argument('--copyright',default=COPYRIGHT)
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args()
    paths = native_paths(args.client_root.resolve()) if args.client_root else [args.client.resolve()]
    if not paths: raise ValueError('No native project VERSIONINFO resources found')
    for path in paths:
        patch(path,args.company,args.check,args.copyright,strip_signature=bool(args.client_root))
        print('verified' if args.check else 'updated',path.name)
    print('PASS: CompanyName/LegalCopyright='+args.company+'; executable code and unrelated resources preserved')
