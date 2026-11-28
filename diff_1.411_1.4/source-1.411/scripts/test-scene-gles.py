"""Replay original-GFX fixtures with the APK's exact ES2 shaders on desktop EGL.

This is GPU/protocol interoperability evidence, not an Android device test.
"""
import argparse, ctypes as C, json, os, pathlib, re, struct, zlib
import numpy as np
from PIL import Image

ROOT=pathlib.Path(__file__).resolve().parents[1]

def main():
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--fixture',type=pathlib.Path,required=True);p.add_argument('--gles',type=pathlib.Path,required=True);p.add_argument('--output',type=pathlib.Path,required=True)
    a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
    handle=os.add_dll_directory(str(a.gles));egl=C.WinDLL(str(a.gles/'libEGL.dll'));gl=C.WinDLL(str(a.gles/'libGLESv2.dll'))
    def function(lib,name,ret,*types):
        f=getattr(lib,name);f.restype=ret;f.argtypes=types;return f
    I=C.c_int;U=C.c_uint;F=C.c_float;P=C.c_void_p;B=C.c_ubyte
    getDisplay=function(egl,'eglGetDisplay',P,P);initialize=function(egl,'eglInitialize',U,P,C.POINTER(I),C.POINTER(I));choose=function(egl,'eglChooseConfig',U,P,C.POINTER(I),C.POINTER(P),I,C.POINTER(I));bind=function(egl,'eglBindAPI',U,U)
    surface=function(egl,'eglCreatePbufferSurface',P,P,P,C.POINTER(I));context=function(egl,'eglCreateContext',P,P,P,P,C.POINTER(I));current=function(egl,'eglMakeCurrent',U,P,P,P,P)
    display=getDisplay(None);major=I();minor=I()
    if not initialize(display,C.byref(major),C.byref(minor)): raise RuntimeError('EGL initialize failed')
    attrs=(I*17)(0x3033,1,0x3040,4,0x3024,8,0x3023,8,0x3022,8,0x3021,8,0x3025,16,0x3038,0,0);config=P();n=I()
    if not choose(display,attrs,C.byref(config),1,C.byref(n)) or n.value!=1: raise RuntimeError('EGL config')
    bind(0x30A0);w,h=1200,900;s=surface(display,config,(I*5)(0x3057,w,0x3056,h,0x3038));ctx=context(display,config,None,(I*3)(0x3098,2,0x3038))
    if not s or not ctx or not current(display,s,s,ctx): raise RuntimeError('EGL context')
    definitions={
        'glGetString':(C.c_char_p,U),'glCreateShader':(U,U),'glShaderSource':(None,U,I,C.POINTER(C.c_char_p),C.POINTER(I)),'glCompileShader':(None,U),'glGetShaderiv':(None,U,U,C.POINTER(I)),
        'glGetShaderInfoLog':(None,U,I,C.POINTER(I),P),'glCreateProgram':(U,),'glAttachShader':(None,U,U),'glLinkProgram':(None,U),'glGetProgramiv':(None,U,U,C.POINTER(I)),'glUseProgram':(None,U),
        'glGetUniformLocation':(I,U,C.c_char_p),'glGetAttribLocation':(I,U,C.c_char_p),'glUniform1i':(None,I,I),'glUniform1f':(None,I,F),'glUniform2f':(None,I,F,F),'glUniform4f':(None,I,F,F,F,F),
        'glGenTextures':(None,I,C.POINTER(U)),'glBindTexture':(None,U,U),'glTexImage2D':(None,U,I,I,I,I,I,U,U,P),'glTexParameteri':(None,U,U,I),'glPixelStorei':(None,U,I),
        'glViewport':(None,I,I,I,I),'glScissor':(None,I,I,I,I),'glEnable':(None,U),'glDisable':(None,U),'glClearColor':(None,F,F,F,F),'glClearDepthf':(None,F),'glClear':(None,U),'glDepthMask':(None,B),
        'glBlendFunc':(None,U,U),'glDepthFunc':(None,U),'glFrontFace':(None,U),'glCullFace':(None,U),'glEnableVertexAttribArray':(None,U),'glVertexAttribPointer':(None,U,I,U,B,I,P),'glDrawArrays':(None,U,I,I),
        'glReadPixels':(None,I,I,I,I,U,U,P),'glFinish':(None,),'glGetError':(U,)
    }
    funcs={name:function(gl,name,*spec) for name,spec in definitions.items()}
    def call(name,*args):return funcs['gl'+name](*args)
    source=(ROOT/'android/spectator/src/dev/qqtang/spectator/SceneView.java').read_text(encoding='utf-8')
    shaders={name:json.loads(re.search(r'private static final String '+name+r'=("(?:[^"\\]|\\.)*");',source).group(1)) for name in ('VERTEX','FRAGMENT')}
    program=call('CreateProgram')
    for name,kind in [('VERTEX',0x8B31),('FRAGMENT',0x8B30)]:
        shader=call('CreateShader',kind);text=shaders[name].encode();ptr=C.c_char_p(text);call('ShaderSource',shader,1,C.byref(ptr),None);call('CompileShader',shader);status=I();call('GetShaderiv',shader,0x8B81,C.byref(status))
        if not status.value:
            log=C.create_string_buffer(8192);call('GetShaderInfoLog',shader,8192,None,log);raise RuntimeError(log.value.decode())
        call('AttachShader',program,shader)
    call('LinkProgram',program);status=I();call('GetProgramiv',program,0x8B82,C.byref(status))
    if not status.value: raise RuntimeError('Link failed')
    call('UseProgram',program)
    def uniform(name,value):
        location=call('GetUniformLocation',program,name.encode());values=value if isinstance(value,tuple) else (value,);call('Uniform'+str(len(values))+'f',location,*values)
    call('Uniform1i',call('GetUniformLocation',program,b'uTexture'),0);uniform('uCanvas',(800,600));call('PixelStorei',0xCF5,1)
    textures={};dimensions={}
    def texture(key,width,height,raw):
        id=U();call('GenTextures',1,C.byref(id));call('BindTexture',0xDE1,id.value);pixels=C.create_string_buffer(raw);call('TexImage2D',0xDE1,0,0x1908,width,height,0,0x1908,0x1401,pixels);textures[key]=id.value;dimensions[key]=(width,height)
    texture('',1,1,b'\xff'*4)
    for path in (a.fixture/'scene-assets').glob('*.z'):
        raw=zlib.decompress(path.read_bytes());tw,th=struct.unpack_from('<HH',raw,36);texture(raw[4:36].hex(),tw,th,raw[44:])
    locations=[call('GetAttribLocation',program,name) for name in (b'aPos',b'aUV',b'aColor')]
    blends=[0,0,1,0x300,0x301,0x302,0x303,0x304,0x305,0x306,0x307,0x308];compares=[0,0x200,0x201,0x202,0x203,0x204,0x205,0x206,0x207];modes=[0,0,1,3,4,5,6];rows=[]
    for index,path in enumerate(sorted(a.fixture.glob('scene-*.z'))):
        raw=zlib.decompress(path.read_bytes());count=struct.unpack_from('<H',raw,12)[0];at=20
        call('Viewport',0,0,w,h);call('Enable',0xC11)
        for _ in range(count):
            cmd=raw[at:at+66];kind,primitive,flags=struct.unpack_from('<BBH',cmd);state=cmd[4:16];factor=struct.unpack_from('<I',cmd,16)[0];x,y,cw,ch=struct.unpack_from('<HHHH',cmd,20);depth=struct.unpack_from('<f',cmd,28)[0];key=cmd[32:64].hex();n=struct.unpack_from('<H',cmd,64)[0];at+=66
            call('Scissor',round(x*1.5),h-round((y+ch)*1.5),round((x+cw)*1.5)-round(x*1.5),round((y+ch)*1.5)-round(y*1.5))
            if kind==0:
                bits=0;call('DepthMask',1)
                if flags&16:call('ClearColor',((factor>>16)&255)/255,((factor>>8)&255)/255,(factor&255)/255,(factor>>24)/255);bits|=0x4000
                if flags&32:call('ClearDepthf',depth);bits|=0x100
                call('Clear',bits);continue
            if key=='0'*64:key=''
            call('BindTexture',0xDE1,textures[key]);filter=0x2601 if state[5]&1 else 0x2600
            for param in (0x2800,0x2801):call('TexParameteri',0xDE1,param,filter)
            for param in (0x2802,0x2803):call('TexParameteri',0xDE1,param,0x812F)
            uniform('uAddress',((state[5]>>2)&7,state[5]>>5));uniform('uTexSize',dimensions[key]);uniform('uFilter',state[5]&1)
            cull=flags>>4
            if cull==1:call('Disable',0xB44)
            else:call('Enable',0xB44);call('CullFace',0x405);call('FrontFace',0x900 if cull==3 else 0x901)
            if flags&1:call('Enable',0xBE2);call('BlendFunc',blends[state[0]],blends[state[1]])
            else:call('Disable',0xBE2)
            if flags&4:call('Enable',0xB71);call('DepthFunc',compares[state[3]])
            else:call('Disable',0xB71)
            call('DepthMask',1 if flags&8 else 0);uniform('uFactor',(((factor>>16)&255)/255,((factor>>8)&255)/255,(factor&255)/255,(factor>>24)/255))
            for name,value in zip(('uColorOp','uColorA1','uColorA2','uAlphaOp','uAlphaA1','uAlphaA2'),state[6:]):uniform(name,value)
            uniform('uAlphaTest',1 if flags&2 else 0);uniform('uAlphaRef',state[4]);uniform('uAlphaFunc',state[2])
            vertices=[]
            for v in range(n):
                entry=struct.unpack_from('<5fI',raw,at+v*24);color=entry[5];vertices.extend(entry[:5]);vertices.extend((((color>>16)&255)/255,((color>>8)&255)/255,(color&255)/255,(color>>24)/255))
            buffer=(F*len(vertices))(*vertices)
            for loc,size,offset in zip(locations,(3,2,4),(0,3,5)):call('EnableVertexAttribArray',loc);call('VertexAttribPointer',loc,size,0x1406,0,36,C.cast(C.byref(buffer,offset*4),P))
            call('DrawArrays',modes[primitive],0,n);at+=n*24
        call('Finish');error=call('GetError')
        if error:raise RuntimeError(f'GLES error {error:#x}')
        result=np.empty((h,w,4),np.uint8);call('ReadPixels',0,0,w,h,0x1908,0x1401,C.c_void_p(result.ctypes.data));result=result[::-1].copy();Image.fromarray(result).save(a.output/f'reconstructed-{index}.png')
        reference=np.asarray(Image.open(a.fixture/f'captures/reference-{index}.png').convert('RGBA'));delta=np.abs(result[:,:,:3].astype(int)-reference[:,:,:3].astype(int));mask=delta.max(2)>2
        rows.append({'frame':index,'pixels':w*h,'mismatch_over_2':int(mask.sum()),'mean_channel_error':float(delta.mean()),'right_panel_pixels':int((~mask[:,938:1177]).sum())})
    report={'renderer':call('GetString',0x1F01).decode(),'android_device_tested':False,'frames':rows};(a.output/'gles-receipt.json').write_text(json.dumps(report,indent=2),encoding='utf-8');print(json.dumps(report,indent=2))
    handle.close()
    if any(r['mismatch_over_2']>w*h*.01 for r in rows):raise SystemExit(1)

if __name__=='__main__':main()
