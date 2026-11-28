"""Offline execution of the pinned client's actual DIMG loader in Unicorn.

No PE entry point or DLL initializer is executed. Only the original loader
instructions run; virtual-file I/O and CRT allocation/memset are test boundaries.
Requires pefile and unicorn==2.1.4. This proves decoding, not OS/VFS resolution,
GPU drawing, widget layout, click regions, atlas coordinates, or visual fidelity.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import struct
import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

CLIENT_SHA = '7b813b21322b7c4294ae703ad128b913257b23aae199431b94720e779735fc8b'
TP_FREE_CLIENT_SHA = 'c9a8fa4f39963b59932f9832c529602cd458f80ef1271bed61d6bf8ab0af82ef'
RELEASE_CLIENT_SHA = '96288c8a45d4f8e95251b72e5d18e6e0eb3c1745cbb6c0a6b321b5b374467e38'
STACK = 0x02000000
EXTERNAL = 0x03000000
OBJECT = 0x03100000
HEAP = 0x20000000
HEAP_SIZE = 0x04000000
STOP = EXTERNAL + 0xfff0


class Loader:
    def __init__(self, client, crt):
        self.client_sha = hashlib.sha256(client.read_bytes()).hexdigest()
        if self.client_sha not in (CLIENT_SHA, RELEASE_CLIENT_SHA, TP_FREE_CLIENT_SHA):
            raise ValueError('This probe is only valid for the pinned Client.exe')
        self.crt_sha = hashlib.sha256(crt.read_bytes()).hexdigest()
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(0, 0x1000)
        for path in (client, crt):
            pe = pefile.PE(str(path))
            base = pe.OPTIONAL_HEADER.ImageBase
            self.u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
            self.u.mem_write(base, pe.get_memory_mapped_image())
            if path == client:
                self.pe = pe
            else:
                self.eh = base + next(e.address for e in pe.DIRECTORY_ENTRY_EXPORT.symbols if e.name == b'_EH_prolog')
        self.u.mem_map(STACK, 0x100000)
        self.u.mem_map(EXTERNAL, 0x10000)
        self.u.mem_map(OBJECT, 0x10000)
        self.u.mem_map(HEAP, HEAP_SIZE)
        self.external = {}
        index = 0
        for entry in self.pe.DIRECTORY_ENTRY_IMPORT:
            for imp in entry.imports:
                name = imp.name.decode() if imp.name else f'ordinal:{imp.ordinal}'
                if entry.dll.lower() == b'msvcrt.dll' and name == '_EH_prolog':
                    addr = self.eh
                else:
                    addr = EXTERNAL + 0x1000 + index*16
                    index += 1
                    self.external[addr] = (entry.dll.decode(), name)
                self.u.mem_write(imp.address, struct.pack('<I', addr))
        self.u.mem_write(OBJECT + 0x1000, struct.pack('<I', OBJECT + 0x1100))
        self.u.mem_write(OBJECT + 0x1100, struct.pack('<4I', EXTERNAL+0x100, EXTERNAL+0x110, EXTERNAL+0x120, EXTERNAL+0x130))
        self.u.hook_add(UC_HOOK_CODE, self.hook, begin=EXTERNAL, end=EXTERNAL+0xffff)
        self.u.hook_add(UC_HOOK_CODE, self.open_file, begin=0x61e2c3, end=0x61e2c3)

    def words(self, address, count=1):
        return struct.unpack('<'+'I'*count, self.u.mem_read(address, count*4))

    def ret(self, result=0, pop=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        target = self.words(sp)[0]
        self.u.reg_write(UC_X86_REG_ESP, sp+4+pop)
        self.u.reg_write(UC_X86_REG_EAX, result)
        self.u.reg_write(UC_X86_REG_EIP, target)

    def alloc(self, size):
        if not 0 < size < HEAP_SIZE or self.next_alloc+size > HEAP+HEAP_SIZE:
            raise ValueError('Allocation exceeds bounded test heap')
        addr = self.next_alloc
        self.next_alloc = (addr+size+15) & ~15
        self.allocations[addr] = size
        self.u.mem_write(addr, bytes(size))
        return addr

    def open_file(self, uc, address, size, _):
        self.position = 0
        self.opens += 1
        self.ret(OBJECT+0x1000)

    def hook(self, uc, address, size, _):
        sp = uc.reg_read(UC_X86_REG_ESP)
        if address == EXTERNAL+0x100:
            self.closes += 1
            self.ret()
        elif address == EXTERNAL+0x110:
            dest, count = self.words(sp+4, 2)
            if count > len(self.data)-self.position:
                raise ValueError('Native loader attempted a truncated stream read')
            uc.mem_write(dest, self.data[self.position:self.position+count])
            self.position += count
            self.reads += 1
            self.ret(count, 8)
        elif address == EXTERNAL+0x130:
            offset, origin = self.words(sp+4, 2)
            if origin != 5 or offset > len(self.data):
                raise ValueError(f'Unrecognized VFile seek {offset}/{origin}')
            self.position = offset
            self.ret(offset, 8)
        elif address == STOP:
            uc.emu_stop()
        else:
            dll, name = self.external.get(address, ('?', '?'))
            if dll.lower() != 'msvcrt.dll':
                raise ValueError(f'Unexpected native external call {dll}!{name}')
            if name == '??2@YAPAXI@Z':
                self.ret(self.alloc(self.words(sp+4)[0]))
            elif name == 'memset':
                dest, value, count = self.words(sp+4, 3)
                uc.mem_write(dest, bytes([value & 255])*count)
                self.ret(dest)
            elif name == 'free':
                if self.words(sp+4)[0] not in self.allocations:
                    raise ValueError('Unexpected native free')
                self.ret()
            else:
                raise ValueError(f'Unexpected native external call {dll}!{name}')

    def decode(self, data):
        # Independent validation bounds input dimensions and allocations before
        # running an old parser without modern malformed-file hardening.
        if data[:8] == b'QQF\x1aDIMG':
            parse_direct(data)
        self.data, self.position = data, 0
        self.next_alloc, self.allocations = HEAP, {}
        self.opens = self.reads = self.closes = 0
        self.u.mem_write(OBJECT, bytes(0x130))
        self.u.mem_write(OBJECT+12, b'test.img\0')
        self.u.mem_write(0, struct.pack('<I', 0xffffffff))
        sp = STACK + 0xf0000
        self.u.mem_write(sp, struct.pack('<I', STOP))
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.reg_write(UC_X86_REG_ECX, OBJECT)
        self.u.emu_start(0x61e0bb, STOP, timeout=10000000, count=2000000)
        if self.u.reg_read(UC_X86_REG_EIP) != STOP:
            raise ValueError('Native loader did not finish within instruction/time limit')
        result = self.u.reg_read(UC_X86_REG_EAX)
        if not result:
            return dict(accepted=False, bytes_consumed=self.position)
        if self.opens != 1 or self.closes != 1:
            raise ValueError('Unexpected native stream lifetime')
        count, directions, per_direction, table = self.words(OBJECT+0x110, 4)
        canvas = self.words(OBJECT+0x120, 4)
        frames = []
        for index in range(count):
            marker, x, y, ptr = self.words(table+index*16, 4)
            mode, width, height, stride, rgb, alpha, rgba = self.words(ptr, 7)
            planes = {}
            for name, base, row_bytes, row_stride in [('rgb565', rgb, width*2, stride),
                                                     ('alpha32', alpha, width, stride//2),
                                                     ('packed', rgba, width*(4 if mode&8 else 3), stride)]:
                if base:
                    planes[name] = b''.join(bytes(self.u.mem_read(base+row*row_stride, row_bytes)) for row in range(height))
            frames.append(dict(marker=marker, x=x, y=y, mode=mode, width=width, height=height,
                               native_stride=stride, planes=planes))
        return dict(accepted=True, count=count, directions=directions, per_direction=per_direction,
                    canvas=canvas, frames=frames, bytes_consumed=self.position, reads=self.reads)


def parse_direct(data):
    """Decode only the file envelope/plane ranges, independently of native code."""
    if len(data) < 40 or data[:8] != b'QQF\x1aDIMG':
        raise ValueError('Not DIMG')
    version, header_size, count, directions = struct.unpack_from('<4I', data, 8)
    if version not in (0x10000, 0x10001) or header_size != 24 or not 1 <= count <= 1024 or not 1 <= directions <= count or count % directions:
        raise ValueError('Unsupported DIMG header')
    canvas = struct.unpack_from('<4I', data, 24)
    cursor, frames = 40, []
    for index in range(count):
        if cursor+16 > len(data):
            raise ValueError('Truncated frame header')
        marker, x, y, mode = struct.unpack_from('<4I', data, cursor)
        cursor += 16
        if not mode:
            raise ValueError('Null frames are outside this test corpus')
        if cursor+12 > len(data):
            raise ValueError('Truncated image descriptor')
        width, height, file_stride = struct.unpack_from('<3I', data, cursor)
        cursor += 12
        if not 1 <= width <= 16384 or not 1 <= height <= 16384 or width*height > 16000000:
            raise ValueError('Dimensions outside bounded test range')
        planes = {}
        if version == 0x10000:
            if mode not in (1, 2, 3) or file_stride < width*2:
                raise ValueError('Unsupported RGB565/alpha descriptor')
            plane_sizes = [('rgb565', width*height*2)] if mode & 1 else []
            if mode & 2:
                plane_sizes.append(('alpha32', width*height))
            native_stride = (width*2+7) & ~7
        else:
            # The actual loader reads this field but recomputes its own stride;
            # it never uses file_stride to seek between tightly stored rows.
            if mode not in (8, 16) or not file_stride:
                raise ValueError('Unsupported packed descriptor')
            plane_sizes = [('packed', width*height*(4 if mode == 8 else 3))]
            native_stride = (width*(4 if mode == 8 else 3)+7) & ~7
        for name, size in plane_sizes:
            if cursor+size > len(data):
                raise ValueError('Truncated pixel plane')
            planes[name] = data[cursor:cursor+size]
            cursor += size
        frames.append(dict(marker=marker, x=x, y=y, mode=mode, width=width, height=height,
                           native_stride=native_stride, planes=planes))
    if cursor != len(data):
        raise ValueError('Trailing DIMG data')
    return dict(count=count, directions=directions, per_direction=count//directions,
                canvas=canvas, frames=frames, bytes_consumed=cursor)


def fixture(version, mode, width=5, height=3, count=1, directions=1):
    header = b'QQF\x1aDIMG'+struct.pack('<8I', version, 24, count, directions, 0, 0, width+9, height+7)
    result = bytearray(header)
    for index in range(count):
        components = 4 if mode == 8 else 3 if mode == 16 else 2
        result += struct.pack('<7I', 0, index, index+1, mode, width, height, width*components)
        if version == 0x10000:
            if mode & 1:
                result += bytes((i*31+index) % 256 for i in range(width*height*2))
            if mode & 2:
                result += bytes(i % 33 for i in range(width*height))
        else:
            result += bytes((i*17+index) % 256 for i in range(width*height*components))
    return bytes(result)


def verify(loader, data, label):
    direct = parse_direct(data)
    actual = loader.decode(data)
    if not actual.get('accepted'):
        raise ValueError(f'Native loader rejected {label}')
    for key, expected in direct.items():
        if actual[key] != expected:
            raise ValueError(f'Native {key} differs from direct file planes/metadata: {label}')
    return dict(resource=label, sha256=hashlib.sha256(data).hexdigest(),
                count=actual['count'], directions=actual['directions'], canvas=actual['canvas'],
                bytes_consumed=actual['bytes_consumed'], reads=actual['reads'],
                frames=[{**{k:v for k,v in frame.items() if k != 'planes'},
                         'planes':{k:dict(length=len(v), sha256=hashlib.sha256(v).hexdigest()) for k,v in frame['planes'].items()}}
                        for frame in actual['frames']], passed=True)


def main():
    p = argparse.ArgumentParser()
    p.add_argument('--client', type=Path, required=True)
    p.add_argument('--crt', type=Path, default=Path(os.environ.get('WINDIR', r'C:\Windows'))/'SysWOW64/msvcrt.dll')
    p.add_argument('--root', type=Path, action='append', default=[])
    p.add_argument('--img', type=Path, action='append', default=[])
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args()
    if a.output.exists():
        raise ValueError('Use a new output directory, retaining earlier results')
    a.output = a.output.resolve()
    for root in [a.client.resolve().parent, *[r.resolve() for r in a.root]]:
        if root == a.output or root in a.output.parents or a.output in root.parents:
            raise ValueError('Output must be outside all inputs and player client')
    a.output.mkdir(parents=True)
    loader = Loader(a.client, a.crt)
    cases = [(0x10000, 3, 5, 3, 1, 1), (0x10001, 8, 7, 5, 1, 1),
             (0x10001, 16, 5, 7, 1, 1), (0x10000, 3, 7, 5, 6, 2),
             (0x10000, 3, 1, 1, 1, 1), (0x10001, 8, 2318, 3, 1, 1)]
    fixture_dir = a.output/'fixtures'
    fixture_dir.mkdir()
    results, skipped, errors = [], [], []
    for index, case in enumerate(cases):
        data = fixture(*case)
        label = f'fixture-{index}'
        (fixture_dir/(label+'.img')).write_bytes(data)
        results.append(verify(loader, data, label))
    # Exercise the production encoder with explicit channel/alpha expectations,
    # then feed those bytes through the real client decoder instructions.
    from PIL import Image
    spec = importlib.util.spec_from_file_location('dimg_encoder', Path(__file__).with_name('build-hd-ui-overrides.py'))
    encoder = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(encoder)
    spec = importlib.util.spec_from_file_location('patch_geometry', Path(__file__).with_name('build-faithful-ui-patch.py'))
    geometry = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(geometry)
    for mode in (3, 8, 16):
        colors = [(7, 203, 81, 255), (251, 41, 19, 128), (0, 0, 0, 0),
                  (18, 113, 241, 64), (255, 255, 255, 255)]*3
        image = Image.new('RGBA', (5, 3))
        image.putdata(colors)
        if mode == 16:
            expected = bytes(c for r,g,b,a in colors for c in (b,g,r))
        elif mode == 8:
            expected = bytes(c for r,g,b,a in colors for c in (b,g,r,a))
        else:
            expected = b''.join(struct.pack('<H', ((r>>3)<<11)|((g>>2)<<5)|(b>>3)) for r,g,b,a in colors)
            expected += bytes((a*32+127)//255 for r,g,b,a in colors)
        encoded = encoder.encode_pixels(image, mode)
        if encoded != expected:
            raise ValueError('Production encoder channel/alpha order differs from fixture')
        version = 0x10000 if mode == 3 else 0x10001
        components = 4 if mode == 8 else 3 if mode == 16 else 2
        data = b'QQF\x1aDIMG'+struct.pack('<8I', version, 24, 1, 1, 0, 0, 5, 3)
        data += struct.pack('<7I', 0, 0, 0, mode, 5, 3, 5*components)+encoded
        encoder.validate_resource(data, 1)
        if len(geometry.frames(data)[1]) != 1:
            raise ValueError('Production patch parser lost a packed-format frame')
        label = f'fixture-encoder-{mode}'
        (fixture_dir/(label+'.img')).write_bytes(data)
        results.append(verify(loader, data, label))
    directional = fixture(*cases[3])
    encoder.validate_resource(directional, 6)
    if len(geometry.frames(directional)[1]) != 6:
        raise ValueError('Direction count multiplied an already total frame count')
    fixture_count = len(results)
    negatives = []
    for index, magic in enumerate([b'BAD!\x1aDIMG', b'QQF\x1aFAIL']):
        data = magic+fixture(0x10000, 3)[8:]
        (fixture_dir/f'bad-magic-{index}.img').write_bytes(data)
        result = loader.decode(data)
        if result.get('accepted'):
            raise ValueError('Native decoder accepted invalid QQF/DIMG magic')
        negatives.append(dict(test=f'bad-magic-{index}', native_rejected=True))
    for index, root in enumerate(a.root):
        files = sorted(root.rglob('*.img'))
        for path in files:
            data = path.read_bytes()
            label = f'root-{index}/'+path.relative_to(root).as_posix()
            if data[:8] != b'QQF\x1aDIMG':
                skipped.append(dict(resource=label, reason='not DIMG', sha256=hashlib.sha256(data).hexdigest()))
                continue
            try:
                results.append(verify(loader, data, label))
            except Exception as exc:
                errors.append(dict(resource=label, error=str(exc)))
        print(json.dumps(dict(root=index, files=len(files), errors=len(errors))), flush=True)
    for path in a.img:
        results.append(verify(loader, path.read_bytes(), path.name))
    report = dict(schema=1, client_sha256=loader.client_sha, crt_sha256=loader.crt_sha,
                  unicorn_version='2.1.4', loader_entry='0x0061e0bb',
                  code_boundaries=['virtual-file open/read/seek/close', 'CRT operator new/free/memset'],
                  executed_crt_helper='_EH_prolog', resources=len(results)-fixture_count,
                  frames=sum(r['count'] for r in results if not r['resource'].startswith('fixture-')),
                  fixtures=fixture_count, negatives=negatives, passed=len(results), failed=len(errors),
                  errors=errors, skipped=skipped, results=results,
                  limitations=['emulated loader instructions, not native Windows game startup',
                               'VFS/loose-file selection mocked; account/game/network are not started',
                               'no widget layout, click/hotspot, atlas, animation, GPU or visual-quality assertion'])
    (a.output/'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps({k:report[k] for k in ['resources','frames','fixtures','passed','failed','skipped']}, ensure_ascii=False))
    if errors:
        raise SystemExit(1)

if __name__ == '__main__':
    main()
