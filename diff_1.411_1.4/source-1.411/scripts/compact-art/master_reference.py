"""Reference generator for all accepted native plane layouts. Intermediates stay in memory."""
import ctypes
from pathlib import Path
from PIL import Image

_native=None
def init(dll_path):
    global _native
    _native=ctypes.CDLL(str(Path(dll_path).resolve())).qqt_actor4
    _native.argtypes=[ctypes.c_uint,ctypes.c_uint,ctypes.c_uint,ctypes.c_void_p,ctypes.c_size_t,ctypes.c_void_p,ctypes.c_size_t]
    _native.restype=ctypes.c_int

def downsample_bgra(raw,w,h,W,H):
    im=Image.frombytes('RGBA',(w,h),raw,'raw','BGRA')
    return im.convert('RGBa').resize((W,H),Image.Resampling.LANCZOS).convert('RGBA').tobytes('raw','BGRA')

def _expand_plane(data,w,h,bpp,pad,wrap):
    rows=[]
    for y in range(h):
        row=data[y*w*bpp:(y+1)*w*bpp]
        if wrap:rows.append(row[-pad*bpp:]+row+row[:pad*bpp])
        else:rows.append(row[:bpp]*pad+row+row[-bpp:]*pad)
    if wrap:full=rows[-pad:]+rows+rows[:pad]
    else:full=rows[:1]*pad+rows+rows[-1:]*pad
    return b''.join(full)

def make_master(mode,w,h,packed,*,tile=False):
    bpp={1:2,3:3,8:4,16:3}[mode]
    if not (1<=w<=2048 and 1<=h<=2048 and len(packed)==w*h*bpp):raise ValueError('Invalid native plane')
    if tile and (w,h,mode)!=(40,40,3):raise ValueError('Expected opaque repeating 40px ground')
    if mode==3:opaque=packed[2*w*h:]==b'\x20'*(w*h)
    elif mode==8:opaque=packed[3::4]==b'\xff'*(w*h)
    else:opaque=True
    if tile and not opaque:raise ValueError('Repeating tile must be opaque')
    # xBRZ samples outside the input using transparency. Periodic or replicated margins keep opaque edges opaque.
    pad=6 if opaque else 0
    W,H=(3*w+1)//2,(3*h+1)//2
    if pad:
        if mode==3:
            a=_expand_plane(packed[:w*h*2],w,h,2,pad,tile)
            packed=a+_expand_plane(packed[w*h*2:],w,h,1,pad,tile)
        else:packed=_expand_plane(packed,w,h,bpp,pad,tile)
    width,height=w+2*pad,h+2*pad
    buf=ctypes.create_string_buffer(64*width*height)
    if _native is None:raise RuntimeError('Missing art decoder')
    if _native(mode,width,height,packed,len(packed),buf,len(buf)):raise ValueError('xBRZ native conversion failed')
    pixels=Image.frombytes('RGBA',(width*4,height*4),buf.raw,'raw','BGRA')
    if pad:
        box=(4*pad,4*pad,4*(pad+w),4*(pad+h))
        im=pixels.convert('RGBa').resize((W,H),Image.Resampling.LANCZOS,box=box)
    else:im=pixels.convert('RGBa').resize((W,H),Image.Resampling.LANCZOS)
    return im.convert('RGBA').tobytes('raw','BGRA')
