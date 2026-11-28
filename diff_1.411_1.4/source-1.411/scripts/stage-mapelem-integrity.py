#!/usr/bin/env python3
"""Bind the reviewed QQTSection mapElem digest to the staged mapElem.prop.

QQTSection's startup check loads ``object/mapElem/mapElem.prop``, computes its
MD5 and compares it with the 32-byte ASCII constant addressed by the pointer at
VA 0x1005ECFC.  The 1.4 Golden Armor opacity stage appends four reviewed map
element records, so the shipped prop no longer matches the constant compiled
into the reviewed QQTSection.dll.  The game then shows the exact failure text
"文件损坏，无法开始游戏，请重新下载安装客户端" at VA 0x1000C22A.

This tool only rewrites the reviewed 32-byte digest constant in an exact,
independently reviewed QQTSection.dll.  It refuses unknown DLLs and props,
never signs arbitrary bytes, never changes the prop, pointer, call site or any
other byte, and verifies the complete input before writing.  ``--check`` is
strictly read-only.  The original retail pairing (no Golden Armor opacity) is
accepted only through the explicit ``--check --legacy-baseline`` mode.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import struct

DLL_PATH = 'QQTSection.dll'
PROP_PATH = 'object/mapElem/mapElem.prop'
RECEIPT_SCHEMA = 'qqt-mapelem-integrity/v1'

MACHINE_I386 = 0x14c
PE32_MAGIC = 0x10b
IMAGE_BASE = 0x10000000

# Independently reviewed inputs. The source DLL is the reviewed pre-patch
# module pinned by the previous release catalog; the product prop is the
# deterministic output of stage-golden-map-opacity.py.
SOURCE_DLL_SIZE = 483328
SOURCE_DLL_SHA256 = '5ff7f673ff20845e28d08c9086855feb4ae5a652de6fe053c6011720384c2a3a'
PRODUCT_DLL_SIZE = 483328
PRODUCT_DLL_SHA256 = 'fb03607526e7d7dd32207b1bb63ee16f2d3e8fe9fc15c241745506994b7b95c3'
# The second pair is the reviewed output of the staff-title stage, which
# runs before digest synchronisation in the 1.4 release build.
REVIEWED_DLL_PAIRS = {
    SOURCE_DLL_SHA256: PRODUCT_DLL_SHA256,
    '38ddf762b739238a29752a1de27aed825bb9a11526227507ea6bdb0d7c246506':
        'e621786eaed689fe7927c9ff38c09369ac95ad89934295b5de399acea7f09f82',
}
PRODUCT_PROP = {
    'size': 27776,
    'sha256': 'b182cb03338bb8c66acf849760f77372648058759c239654b297cb5641c283d7',
    'md5': '7FAF2504BDCE8C62C403372FABDFFD1E',
}
LEGACY_PROP = {
    'size': 27664,
    'sha256': '9b27eb66494c74770e9242ba4df34d7c03db7dd44b130a02440abff95a284a64',
    'md5': 'BB1B60B8AAD457C646226DB35B43AA36',
}

DIGEST_POINTER_VA = 0x1005ECFC
DIGEST_VA = 0x1005ED00
DIGEST_LENGTH = 32
# push dword ptr [0x1005ECFC]; mov ecx, esi; push [ebp-0x14];
# call 0x10002676; test eax, eax; jne success; push 1; mov ecx, esi;
# call 0x100024A0; push 0x1005F128 (the corruption message)
CALL_VA = 0x1000C20D
CALL_SIGNATURE = bytes.fromhex(
    'ff35fcec05108bceff75ece85964ffff85c075446a018bcee87662ffff6828f10510')
MD5_THUNK_VA = 0x10002676
MD5_THUNK_TARGET = 0x1000A2E4
MD5_THUNK_SIGNATURE = bytes.fromhex('e9697c0000')
FAILURE_MESSAGE_VA = 0x1005F128
# 文件损坏，无法开始游戏，请重新下载安装客户端 (GBK, NUL-terminated)
FAILURE_MESSAGE = bytes.fromhex(
    'cec4bcfecbf0bbb5a3accedeb7a8bfaacabcd3cecfb7a3acc7ebd6d8d0c2cfc2d4d8b0b2d7b0bfcdbba7b6cb')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def md5_upper(data):
    return hashlib.md5(data).hexdigest().upper()


def read_file(path):
    try:
        return path.read_bytes()
    except OSError as exc:
        raise ValueError('Cannot read required mapElem integrity input: %s (%s)' % (path, exc)) from exc


def pe_layout(data):
    """Parse the pinned PE32/x86 layout and return section mappings."""
    require(len(data) >= 0x40 and data[:2] == b'MZ', 'QQTSection.dll is not an MZ image')
    pe = struct.unpack_from('<I', data, 0x3c)[0]
    require(0x40 <= pe <= len(data) - 24 and data[pe:pe + 4] == b'PE\0\0',
            'QQTSection.dll has an invalid PE header')
    machine, section_count = struct.unpack_from('<HH', data, pe + 4)
    require(machine == MACHINE_I386, 'QQTSection.dll is not an i386 PE32 image')
    optional_size = struct.unpack_from('<H', data, pe + 20)[0]
    require(0x60 <= optional_size and pe + 24 + optional_size <= len(data),
            'QQTSection.dll has an invalid optional header size')
    optional = pe + 24
    require(struct.unpack_from('<H', data, optional)[0] == PE32_MAGIC,
            'QQTSection.dll is not a PE32 image')
    image_base = struct.unpack_from('<I', data, optional + 28)[0]
    require(image_base == IMAGE_BASE,
            'QQTSection.dll image base is not the reviewed 0x10000000')
    require(struct.unpack_from('<I', data, optional + 32)[0] == 0x1000,
            'QQTSection.dll section alignment is not 0x1000')
    table = optional + optional_size
    require(0 < section_count <= 96 and table + section_count * 40 <= len(data),
            'QQTSection.dll has an invalid section table')
    sections = []
    for index in range(section_count):
        offset = table + index * 40
        name = data[offset:offset + 8].rstrip(b'\0').decode('ascii', 'replace')
        virtual_size, virtual_address, raw_size, raw_pointer = struct.unpack_from(
            '<4I', data, offset + 8)
        require(raw_pointer + raw_size <= len(data),
                'QQTSection.dll section exceeds the file: ' + name)
        sections.append({
            'name': name,
            'header_offset': offset,
            'virtual_size': virtual_size,
            'virtual_address': virtual_address,
            'raw_size': raw_size,
            'raw_pointer': raw_pointer,
        })
    return {'image_base': image_base, 'sections': sections, 'size': len(data)}


def va_offset(data, layout, va, length, label):
    rva = va - layout['image_base']
    require(rva >= 0, 'Invalid virtual address for %s' % label)
    for section in layout['sections']:
        span = max(section['virtual_size'], section['raw_size'])
        if section['virtual_address'] <= rva < section['virtual_address'] + span:
            delta = rva - section['virtual_address']
            require(delta + length <= section['raw_size'],
                    '%s is not backed by section raw data' % label)
            offset = section['raw_pointer'] + delta
            require(offset + length <= len(data),
                    '%s exceeds QQTSection.dll' % label)
            return offset
    raise ValueError('%s is outside all PE sections' % label)


def verify_layout(data):
    """Verify the exact digest pointer, constant, NUL and failure branch."""
    layout = pe_layout(data)
    pointer_offset = va_offset(data, layout, DIGEST_POINTER_VA, 4, 'digest pointer')
    digest_offset = va_offset(data, layout, DIGEST_VA, DIGEST_LENGTH + 1, 'digest constant')
    require(struct.unpack_from('<I', data, pointer_offset)[0] == DIGEST_VA,
            'QQTSection.dll digest pointer does not address 0x1005ED00')
    require(digest_offset == pointer_offset + 4,
            'QQTSection.dll digest constant is not immediately after its pointer')
    constant = data[digest_offset:digest_offset + DIGEST_LENGTH]
    require(re.fullmatch(rb'[0-9A-F]{32}', constant) is not None,
            'QQTSection.dll digest constant is not 32 uppercase hex bytes')
    require(data[digest_offset + DIGEST_LENGTH] == 0,
            'QQTSection.dll digest constant is not NUL-terminated')
    call_offset = va_offset(data, layout, CALL_VA, len(CALL_SIGNATURE), 'startup call')
    require(data[call_offset:call_offset + len(CALL_SIGNATURE)] == CALL_SIGNATURE,
            'QQTSection.dll startup digest call/failure branch signature changed')
    thunk_offset = va_offset(data, layout, MD5_THUNK_VA, len(MD5_THUNK_SIGNATURE), 'MD5 thunk')
    require(data[thunk_offset:thunk_offset + len(MD5_THUNK_SIGNATURE)] == MD5_THUNK_SIGNATURE,
            'QQTSection.dll MD5 thunk changed')
    target = MD5_THUNK_VA + 5 + struct.unpack_from('<i', data, thunk_offset + 1)[0]
    require(target == MD5_THUNK_TARGET,
            'QQTSection.dll MD5 thunk does not reach 0x1000A2E4')
    message_offset = va_offset(data, layout, FAILURE_MESSAGE_VA,
                               len(FAILURE_MESSAGE) + 1, 'failure message')
    require(data[message_offset:message_offset + len(FAILURE_MESSAGE) + 1] ==
            FAILURE_MESSAGE + b'\0',
            'QQTSection.dll startup failure message changed')
    return dict(layout, digest_offset=digest_offset, pointer_offset=pointer_offset,
                digest=constant.decode('ascii'))


def prop_identity(data, expected, label):
    actual = {'size': len(data), 'sha256': sha256(data), 'md5': md5_upper(data)}
    require(actual == expected,
            '%s is not the reviewed exact artifact (size/SHA256/MD5 mismatch)' % label)
    return actual


def dll_identity(data):
    return {'size': len(data), 'sha256': sha256(data)}


def verify(client, legacy_baseline=False):
    """Read-only verification of the actual prop/DLL pairing."""
    dll = read_file(client / DLL_PATH)
    prop = read_file(client / PROP_PATH)
    layout = verify_layout(dll)
    identity = dll_identity(dll)
    if legacy_baseline:
        require(identity == {'size': SOURCE_DLL_SIZE, 'sha256': SOURCE_DLL_SHA256},
                'Legacy baseline requires the exact reviewed source QQTSection.dll')
        prop_identity(prop, LEGACY_PROP, 'Legacy baseline mapElem.prop')
        require(layout['digest'] == LEGACY_PROP['md5'],
                'Legacy baseline QQTSection.dll digest constant does not match its prop')
        return {'pairing': 'legacy_baseline', 'dll_sha256': identity['sha256'],
                'prop_sha256': LEGACY_PROP['sha256'], 'prop_md5': LEGACY_PROP['md5'],
                'digest_offset': '0x%X' % layout['digest_offset'], 'writes': 0}
    prop_identity(prop, PRODUCT_PROP, 'Product mapElem.prop')
    dll_sha = identity['sha256']
    require(identity['size'] == PRODUCT_DLL_SIZE and
            (dll_sha in REVIEWED_DLL_PAIRS or dll_sha in REVIEWED_DLL_PAIRS.values()),
            'Unreviewed QQTSection.dll in the final client tree')
    require(dll_sha in REVIEWED_DLL_PAIRS.values(),
            'QQTSection.dll digest constant was not synchronised with the approved product mapElem.prop')
    require(layout['digest'] == PRODUCT_PROP['md5'],
            'QQTSection.dll digest constant does not match the approved product mapElem.prop')
    return {'pairing': 'product', 'dll_sha256': identity['sha256'],
            'prop_sha256': PRODUCT_PROP['sha256'], 'prop_md5': PRODUCT_PROP['md5'],
            'digest_offset': '0x%X' % layout['digest_offset'], 'writes': 0}


def atomic_write(path, data):
    temporary = path.with_name(path.name + '.mapelem-integrity.tmp')
    temporary.write_bytes(data)
    temporary.replace(path)


def receipt_bytes(receipt):
    return (json.dumps(receipt, ensure_ascii=False, indent=2) + '\n').encode('utf-8')


def stage(client, receipt_path=None):
    """Validate every input, then rewrite only the 32-byte digest constant."""
    dll_path = client / DLL_PATH
    dll = read_file(dll_path)
    prop = read_file(client / PROP_PATH)
    layout = verify_layout(dll)
    prop_identity(prop, PRODUCT_PROP, 'Product mapElem.prop')
    identity = dll_identity(dll)
    input_sha = identity['sha256']
    source_sha = next((source for source, product in REVIEWED_DLL_PAIRS.items()
                       if product == input_sha), None)
    if identity['size'] == PRODUCT_DLL_SIZE and source_sha is not None:
        require(layout['digest'] == PRODUCT_PROP['md5'],
                'Already synchronised QQTSection.dll has the wrong digest constant')
        patched = dll
        changed = False
    else:
        require(identity['size'] == SOURCE_DLL_SIZE and input_sha in REVIEWED_DLL_PAIRS,
                'Unreviewed QQTSection.dll; refusing to sign an unknown module')
        source_sha = input_sha
        require(layout['digest'] == LEGACY_PROP['md5'],
                'Reviewed source QQTSection.dll does not contain the legacy digest constant')
        patched = bytearray(dll)
        start = layout['digest_offset']
        patched[start:start + DIGEST_LENGTH] = PRODUCT_PROP['md5'].encode('ascii')
        patched = bytes(patched)
        difference = [offset for offset in range(len(dll)) if dll[offset] != patched[offset]]
        require(difference and min(difference) >= start and
                max(difference) < start + DIGEST_LENGTH,
                'Digest synchronisation changed bytes outside the 32-byte constant')
        patched_layout = verify_layout(patched)
        require(patched_layout['digest'] == PRODUCT_PROP['md5'],
                'Synchronised QQTSection.dll does not contain the product prop MD5')
        require(dll_identity(patched) == {'size': PRODUCT_DLL_SIZE, 'sha256': REVIEWED_DLL_PAIRS[source_sha]},
                'Synchronised QQTSection.dll differs from the reviewed product pin')
        changed = True
    receipt = {
        'schema': RECEIPT_SCHEMA,
        'pairing': 'product',
        'dll_path': DLL_PATH,
        'prop_path': PROP_PATH,
        'input_dll_sha256': input_sha,
        'source_dll_sha256': source_sha,
        'product_dll_sha256': REVIEWED_DLL_PAIRS[source_sha],
        'prop_size': PRODUCT_PROP['size'],
        'prop_sha256': PRODUCT_PROP['sha256'],
        'prop_md5': PRODUCT_PROP['md5'],
        'digest_offset': '0x%X' % layout['digest_offset'],
        'digest_bytes': DIGEST_LENGTH,
        'dll_written': changed,
    }
    if changed:
        atomic_write(dll_path, patched)
    if receipt_path is not None:
        receipt_path.parent.mkdir(parents=True, exist_ok=True)
        atomic_write(receipt_path, receipt_bytes(receipt))
    return receipt


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True,
                        help='runtime/client-patched directory of the build or install')
    parser.add_argument('--check', action='store_true',
                        help='verify only; never write any file')
    parser.add_argument('--legacy-baseline', action='store_true',
                        help='with --check only: accept exactly the original prop and source DLL')
    parser.add_argument('--receipt', type=Path,
                        help='optional JSON receipt while staging (rejected with --check)')
    args = parser.parse_args(argv)
    client = args.client_root.resolve()
    if args.legacy_baseline and not args.check:
        parser.error('--legacy-baseline is only valid together with --check')
    if args.check:
        if args.receipt is not None:
            parser.error('--receipt is only valid while staging')
        result = verify(client, legacy_baseline=args.legacy_baseline)
        print('Verified mapElem integrity pairing (%s, digest at %s)' %
              (result['pairing'], result['digest_offset']))
        return 0
    result = stage(client, args.receipt)
    print('Staged mapElem integrity digest constant (dll written: %s)' %
          ('yes' if result['dll_written'] else 'no'))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
