"""Execute the pinned GameUI image wrapper's real x86 drawing instructions.

No client, DLL initializer, or game account is started. Resources are synthetic
preloaded descriptors; only the image wrapper, frame lookup, and rectangle
setters run. Mock GFX calls capture arguments rather than draw pixels. This
proves the wrapper's geometry/UV rules, not VFS, GPU output, or click handling.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

GAMEUI_SHA = '7c18158c32f2cd9f6af02586493b7ae1ce157ebf9fd54f3bd7b6a55bbf0f592d'
STACK = 0x02000000
EXTERNAL = 0x03000000
OBJECT = 0x03100000
RESOURCE = OBJECT + 0x100
FRAMES = OBJECT + 0x1000
GFX = OBJECT + 0x2000
IMAGE_API = OBJECT + 0x3000
STOP = EXTERNAL + 0xff0


class Probe:
    def __init__(self, path):
        self.sha = hashlib.sha256(path.read_bytes()).hexdigest()
        if self.sha != GAMEUI_SHA:
            raise ValueError('This probe only supports the pinned gameUI.dll')
        pe = pefile.PE(str(path))
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        base = pe.OPTIONAL_HEADER.ImageBase
        if base != 0x10000000:
            raise ValueError('Unexpected preferred image base')
        self.u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage+4095) & ~4095)
        self.u.mem_write(base, pe.get_memory_mapped_image())
        self.u.mem_map(STACK, 0x100000)
        self.u.mem_map(EXTERNAL, 0x1000)
        self.u.mem_map(OBJECT, 0x10000)
        # Ensure an accidental OS/CRT/import call fails rather than pretending
        # that unknown native dependencies returned a successful result.
        for entry in pe.DIRECTORY_ENTRY_IMPORT:
            for imp in entry.imports:
                self.u.mem_write(imp.address, struct.pack('<I', EXTERNAL+0x900))
        self.u.mem_write(GFX, struct.pack('<I', GFX+0x100))
        self.u.mem_write(GFX+0x100+0x118, struct.pack('<I', EXTERNAL+0x100))
        self.u.mem_write(IMAGE_API, struct.pack('<I', IMAGE_API+0x100))
        self.u.mem_write(IMAGE_API+0x100+4, struct.pack('<I', EXTERNAL+0x110))
        self.u.mem_write(IMAGE_API+0x100+0x10, struct.pack('<I', EXTERNAL+0x120))
        self.u.mem_write(0x10048568, struct.pack('<I', GFX))
        self.u.mem_write(0x1004856c, struct.pack('<I', IMAGE_API))
        self.u.hook_add(UC_HOOK_CODE, self.hook, begin=EXTERNAL, end=EXTERNAL+0xfff)
        self.initial_context = self.u.context_save()

    def words(self, address, count):
        return struct.unpack('<'+'I'*count, self.u.mem_read(address, count*4))

    def ret(self, pop=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        target = self.words(sp, 1)[0]
        self.u.reg_write(UC_X86_REG_ESP, sp+4+pop)
        self.u.reg_write(UC_X86_REG_EAX, 0)
        self.u.reg_write(UC_X86_REG_EIP, target)

    def hook(self, uc, address, size, _):
        sp = uc.reg_read(UC_X86_REG_ESP)
        if address == STOP:
            uc.emu_stop()
        elif address == EXTERNAL+0x110:
            if self.words(sp+4, 1)[0] != RESOURCE:
                raise ValueError('Unexpected resource validity callback')
            self.ret(4)
        elif address == EXTERNAL+0x100:
            vertices, image_id, color, options = self.words(sp+4, 4)
            values = struct.unpack('<20f', uc.mem_read(vertices, 80))
            self.calls.append(dict(kind='quad', image_id=image_id, color=color, options=options,
                                   vertices=[list(values[i:i+5]) for i in range(0,20,5)]))
            self.ret(16)
        elif address == EXTERNAL+0x120:
            resource, direction, frame, x, y, z, alpha = self.words(sp+4, 7)
            self.calls.append(dict(kind='normal', resource=resource, direction=direction,
                                   frame=frame, x=x, y=y,
                                   z=struct.unpack('<f', struct.pack('<I', z))[0], alpha=alpha))
            self.ret(28)
        else:
            raise ValueError(f'Unexpected native external call 0x{address:x}')

    def run(self, address, arguments):
        self.u.context_restore(self.initial_context)
        sp = STACK+0xf0000
        self.u.mem_write(sp, struct.pack('<I', STOP)+arguments)
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.reg_write(UC_X86_REG_ECX, OBJECT)
        self.u.emu_start(address, STOP, timeout=2000000, count=100000)
        if self.u.reg_read(UC_X86_REG_EIP) != STOP:
            raise ValueError('Native wrapper exceeded bounded execution')
        return self.u.reg_read(UC_X86_REG_EAX)

    def draw(self, frames, canvas=(100,50), dest=None, source=None, frame=0, x=100, y=200,
             color=0x7faabbcc):
        self.calls = []
        self.u.mem_write(OBJECT, bytes(0x200))
        self.u.mem_write(OBJECT+8, struct.pack('<I', RESOURCE))
        self.u.mem_write(RESOURCE+0x30, struct.pack('<2I', *canvas))
        self.u.mem_write(RESOURCE+0x48, struct.pack('<2I', FRAMES, FRAMES+24*len(frames)))
        self.u.mem_write(RESOURCE+0x84, struct.pack('<I', 1))
        for i, values in enumerate(frames):
            self.u.mem_write(FRAMES+i*24, struct.pack('<6i', *values))
        if dest is not None:
            self.run(0x100130e5, struct.pack('<4f', *dest))
        if source is not None:
            self.run(0x10013108, struct.pack('<4f', *source))
        returned = self.run(0x10013238, struct.pack('<iiifI', x,y,frame,0.25,color))
        flags = self.words(OBJECT+0x1c, 1)[0]
        result = dict(calls=self.calls, returned_clamped_frame=bool(returned & 255), flags=flags)
        if len(self.calls) == 1 and self.calls[0]['kind'] == 'quad':
            v = self.calls[0]['vertices']
            # The real wrapper supplies 5-float vertices: XY, RHW, pixel UV.
            result['logical_bounds'] = [min(p[0] for p in v)+400,
                                        300-max(p[1] for p in v),
                                        max(p[0] for p in v)-min(p[0] for p in v),
                                        max(p[1] for p in v)-min(p[1] for p in v)]
            result['pixel_uv_bounds'] = [min(p[3] for p in v),min(p[4] for p in v),
                                         max(p[3] for p in v),max(p[4] for p in v)]
        return result


def close(actual, expected):
    return len(actual) == len(expected) and all(abs(a-b) < 0.0001 for a,b in zip(actual,expected))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--gameui', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if args.output.exists():
        raise ValueError('Choose a new output path; prior evidence is preserved')
    probe = Probe(args.gameui)
    regular = [(0,0,100,50,0,123)]
    hd = [(0,0,150,75,0,456)]
    cases = []

    def check(name, result, *, bounds=None, uv=None, kind=None, count=1, clamped=False):
        if len(result['calls']) != count:
            raise ValueError(f'{name}: unexpected drawing callback count')
        if result['returned_clamped_frame'] != clamped:
            raise ValueError(f'{name}: incorrect out-of-range frame clamp')
        if kind and result['calls'][0]['kind'] != kind:
            raise ValueError(f'{name}: unexpected drawing path')
        if bounds is not None and not close(result['logical_bounds'],bounds):
            raise ValueError(f'{name}: logical destination differs: {result}')
        if uv is not None and not close(result['pixel_uv_bounds'],uv):
            raise ValueError(f'{name}: source pixel range differs: {result}')
        cases.append(dict(name=name, result=result, passed=True))

    check('normal_original', probe.draw(regular), kind='normal')
    check('normal_hd_uses_normal_callback', probe.draw(hd,canvas=(150,75)), kind='normal')
    check('dest_only_original', probe.draw(regular,dest=(0,0,100,50)),
          bounds=[100,200,100,50],uv=[0,0,100.5,50.5],kind='quad')
    check('dest_only_hd_crops', probe.draw(hd,canvas=(150,75),dest=(0,0,100,50)),
          bounds=[100,200,100,50],uv=[0,0,100.5,50.5],kind='quad')
    check('dest_and_source_original', probe.draw(regular,dest=(0,0,100,50),source=(0,0,100,50)),
          bounds=[100,200,100,50],uv=[0,0,100.5,50.5],kind='quad')
    check('dest_and_source_hd_full', probe.draw(hd,canvas=(150,75),dest=(0,0,100,50),source=(0,0,150,75)),
          bounds=[100,200,100,50],uv=[0,0,150.5,75.5],kind='quad')
    check('source_only_original_crop', probe.draw(regular,source=(10,5,40,20)),
          bounds=[100,200,40,20],uv=[10,5,50.5,25.5],kind='quad')
    check('both_scaled_source_crop', probe.draw(hd,canvas=(150,75),dest=(3,4,40,20),source=(15,7.5,60,30)),
          bounds=[103,204,40,20],uv=[15,7.5,75.5,38],kind='quad')
    check('source_negative_clips', probe.draw(regular,source=(-10,-5,40,20)),
          bounds=[110,205,30,15],uv=[0,0,30.5,15.5],kind='quad')
    # Preserve observed native behavior: the combined source/destination path
    # clips negative Y upward, unlike its source-only path. A replacement must
    # not silently claim these two branches are equivalent.
    check('both_negative_source_native_y_behavior', probe.draw(hd,canvas=(150,75),dest=(0,0,40,20),source=(-15,-7.5,60,30)),
          bounds=[110,195,30,25],uv=[0,0,45.5,23],kind='quad')
    check('negative_frame_is_not_drawn', probe.draw(regular,frame=-1), count=0)
    check('frame_index_clamped', probe.draw(regular,frame=7), kind='normal',clamped=True)
    check('empty_frame_table_is_not_drawn', probe.draw([]), count=0)
    check('source_outside_frame_is_not_drawn', probe.draw(regular,source=(100,0,10,10)), count=0)
    check('zero_width_source_is_not_drawn', probe.draw(regular,source=(0,0,0,10)), count=0)
    check('canvas_offset_source_crop',probe.draw([(8,6,92,44,0,123)],source=(8,6,40,20)),
          bounds=[100,200,40,20],uv=[0,0,40.5,20.5],kind='quad')
    check('atlas_original_cell',probe.draw([(0,0,150,10,0,123)],canvas=(150,10),source=(10.5,0,10,10)),
          bounds=[100,200,10,10],uv=[10.5,0,21,10.5],kind='quad')
    check('atlas_hd_cell_with_separate_logical_destination',
          probe.draw([(0,0,225,15,0,456)],canvas=(225,15),dest=(0,0,10,10),source=(15.75,0,15,15)),
          bounds=[100,200,10,10],uv=[15.75,0,31.25,15.5],kind='quad')
    for name,canvas in [('original_getters',(100,50)),('hd_getters',(450,225))]:
        probe.draw(regular,canvas=canvas)
        width = probe.run(0x10013138,b'')
        height = probe.run(0x10013160,b'')
        if (width,height) != canvas:
            raise ValueError(f'{name}: native getters did not expose resource canvas dimensions')
        cases.append(dict(name=name,result=dict(width=width,height=height),passed=True))
    first = cases[0]['result']['calls'][0]
    if (first['frame'],first['x'],first['y'],first['alpha'],first['z']) != (0,100,200,127,0.25):
        raise ValueError('Normal callback did not preserve frame/position/alpha/depth')
    report = dict(gameui_sha256=probe.sha,passed=len(cases),failed=0,cases=cases,
                  boundaries=['preloaded synthetic resource descriptors','GFX calls captured, not rendered',
                              'no client startup, VFS, real UI tree, click region or GPU validation'],
                  conclusions=['destination rectangle alone uses destination dimensions as source pixel range',
                               'separate source and destination rectangles sample full HD pixels in original logical size',
                               'native width/height getters expose resource canvas dimensions',
                               'atlas cell coordinates and negative source clipping require separate compatibility checks'])
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_text(json.dumps(report,indent=2)+'\n',encoding='utf-8')
    print(json.dumps(dict(passed=len(cases),output=str(args.output))))


if __name__ == '__main__':
    main()
