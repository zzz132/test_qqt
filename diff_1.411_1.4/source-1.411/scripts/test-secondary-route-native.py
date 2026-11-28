"""Execute pinned Client secondary instructions and the compiled x86 bridges.

Win32 self-read/page queries, sprite setters, finder allocation/free are owned
sinks. Native queue selection, advance/align arithmetic and compiled tick/draw
logic execute unchanged. This is instruction/ABI evidence, not gameplay.
"""
from pathlib import Path
import argparse, collections, hashlib, json, struct, subprocess, sys

p=argparse.ArgumentParser(description=__doc__)
for name in ('client','crt','candidate','baseline','nm','deps','output'):
    p.add_argument('--'+name,type=Path,required=name!='baseline')
a=p.parse_args();sys.path.insert(0,str(a.deps))
import pefile
from unicorn import Uc,UC_ARCH_X86,UC_MODE_32,UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX,UC_X86_REG_EBP,UC_X86_REG_EBX,
    UC_X86_REG_ECX,UC_X86_REG_EDI,UC_X86_REG_EIP,UC_X86_REG_ESI,
    UC_X86_REG_ESP,UC_X86_REG_FPCW,UC_X86_REG_FPSW)

PIN='dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
assert hashlib.sha256(a.client.read_bytes()).hexdigest()==PIN
client=pefile.PE(str(a.client));crt=pefile.PE(str(a.crt))
ftol=[s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name==b'_ftol'][0]

def native_directions():
    # Execute the actual native point-to-world-heading function. This keeps
    # the finder sink independent of the production caller's coordinate order.
    u=Uc(UC_ARCH_X86,UC_MODE_32);data=client.get_memory_mapped_image()
    u.mem_map(0x400000,(len(data)+4095)&~4095);u.mem_write(0x400000,data)
    u.mem_map(0x30000000,0x2000);out=[]
    for dc,dr in ((1,0),(0,-1),(-1,0),(0,1)):
        u.mem_write(0x30001000,struct.pack('<III',0x30000100,0x30000200,0x30000210))
        u.mem_write(0x30000200,bytes((7,3,0)));u.mem_write(0x30000210,bytes((7+dc,3+dr,0)))
        u.reg_write(UC_X86_REG_ESP,0x30001000)
        u.emu_start(0x5f1643,0x30000100,count=100)
        assert u.reg_read(UC_X86_REG_ESP)==0x3000100c
        out.append(u.reg_read(UC_X86_REG_EAX)&255)
    assert out==[0,1,2,3],out
    return out
directions=native_directions()

def symbols(path):
    output=subprocess.check_output([str(a.nm),'--defined-only','--demangle',str(path)],text=True)
    rows=[line.split(maxsplit=2) for line in output.splitlines() if len(line.split(maxsplit=2))==3]
    def one(part):
        found=[int(v,16) for v,kind,name in rows if part in name]
        assert len(found)==1,(part,found)
        return found[0]
    return dict(tick=one('realSecondaryTick'),receive=one('realSecondaryReceiveTurn'),
        advance=one('realSecondaryPlainAdvance'),
        align=one('realSecondaryAlignment') if any('realSecondaryAlignment' in n for _,_,n in rows) else None,
        state=one('real_turn::localState'),draw=one('real_turn::displayTurn('),
        unified=any('real_turn::trajectoryDiagnostics' in n for _,_,n in rows),
        autonomy=one('real_turn::autonomyDiagnostics') if any('real_turn::autonomyDiagnostics' in n for _,_,n in rows) else None,
        endpoint_repair=any('real_turn::endpointRepairDiagnostics' in n for _,_,n in rows))

def case(module_path,fps,aligning,refresh_direction=None,refresh_tail=False,conflicting_heading=False):
    dll=pefile.PE(str(module_path));sym=symbols(module_path)
    u=Uc(UC_ARCH_X86,UC_MODE_32)
    for address,pe in ((0x400000,client),(0x50000000,crt),(dll.OPTIONAL_HEADER.ImageBase,dll)):
        data=pe.get_memory_mapped_image()
        u.mem_map(address,(max(len(data),pe.OPTIONAL_HEADER.SizeOfImage)+4095)&~4095)
        u.mem_write(address,data)
    for address,size in ((0x20000000,0x20000),(0x30000000,0x40000),(0x40000000,0x10000)):
        u.mem_map(address,size)
    def put(address,fmt,*v):u.mem_write(address,struct.pack(fmt,*v))
    def get(address,fmt='<I'):return struct.unpack(fmt,u.mem_read(address,struct.calcsize(fmt)))[0]
    crt_exports={s.name:s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
    for entry in client.DIRECTORY_ENTRY_IMPORT:
        if entry.dll.lower()==b'msvcrt.dll':
            for imp in entry.imports:
                if imp.name in (b'_ftol',b'abs'):
                    put(imp.address,'<I',0x50000000+crt_exports[imp.name])
    def ret(clean=0,result=None):
        sp=u.reg_read(UC_X86_REG_ESP);ip=get(sp)
        if result is not None:u.reg_write(UC_X86_REG_EAX,result)
        u.reg_write(UC_X86_REG_ESP,sp+4+clean);u.reg_write(UC_X86_REG_EIP,ip)
    imports={};next_api=0x40001000
    for entry in dll.DIRECTORY_ENTRY_IMPORT:
        for imp in entry.imports:
            imports[next_api]=imp.name.decode() if imp.name else str(imp.ordinal)
            put(imp.address,'<I',next_api);next_api+=16
    game=0x30000000;entity=0x30010000;sprite=0x30011000;ctl=0x30012000
    player=0x30013000;stats=0x30014000;finder=0x30015000;head=0x30016000
    node=0x30016100;event=0x30016200;roster=0x30016300;vt=0x30016400
    pathmem=0x30020000;stack=0x20018000;stop=0x400000f0;xout=0x30017000;yout=xout+4
    put(0x862198,'<I',0x50000000+ftol)
    put(0x80724c,'<I',game);put(0x806a89,'<B',0);put(0x85d97c,'<B',0)
    put(game+0x264c,'<II',roster,roster+4);put(roster,'<I',entity)
    put(game+0x4b34,'<I',player);put(player+0x338,'<ff',1400,100)
    put(entity,'<I',0x7a1f54);put(entity+0x328,'<H',30302)
    put(entity+0x31c,'<I',sprite);put(entity+0x338,'<ff',100,100)
    put(entity+0x3b0,'<f',4);put(entity+0x400,'<I',stats);put(stats+0xe0,'<i',100^0x1234)
    put(entity+0x8f8,'<I',finder);put(finder,'<I',vt);put(vt+4,'<I',0x5f10d3)
    # Native finder ctor retains an empty polygon on a secondary. Its proven
    # owner is the game's embedded map; real AI prepares entity+91c first.
    put(finder+0x24,'<I',game+0x1310)
    region=0x30016600;prepared_region=0x30016700
    polygon=bytes((0,0,0,39,0,0,39,39,0,0,39,0))
    u.mem_write(region,polygon);put(entity+0x91c,'<4I',0,region,region+12,region+12)
    put(sprite+0x260,'<ii',100,100)
    put(ctl+4,'<I',entity);put(ctl+0x10,'<II',head,1)
    put(ctl+0x1c,'<i',1);put(ctl+0x20,'<B',0);put(ctl+0x24,'<iiii',1400,100,1400,100)
    put(ctl+0x34,'<i',-1);put(ctl+0x38,'<II',1000,0)
    put(head,'<II',node,node);put(node,'<III',head,head,event)
    put(event,'<IIii',1000,0,1,0);put(event+0x10,'<BB',0,4)
    # 5d0ad1 explicitly warps when retained endpoint error reaches80px.
    # Keep this case inside that native domain; exercise no-commit continuity.
    put(event+0x14,'<iiiiiiii',100,100,120,100,1400,100,0,0)
    if conflicting_heading:
        # Real retained native path travels up while the verified local
        # finder target is right. Both stay inside30px throughout this case.
        put(ctl+0x20,'<B',1);put(ctl+0x24,'<iiii',100,60,100,20)
        put(event+0x10,'<BB',1,4);put(event+0x14,'<8i',100,100,100,60,100,20,0,0)
    if aligning:
        put(ctl+0x44,'<I',2);put(ctl+0x64,'<fffB',140,100,4,0)
    hooks=[(0x5abfb7,sym['tick']),(0x5d0a54,sym['receive']),(0x5d0a5b,sym['advance'])]
    if sym['align']:hooks.append((0x5d09ed,sym['align']))
    for call,target in hooks:u.mem_write(call,b'\xe8'+struct.pack('<I',(target-call-5)&0xffffffff))
    seen={};allocations=0;trace=collections.deque(maxlen=16)
    def hook(uc,at,size,_):
        nonlocal allocations
        trace.append(hex(at))
        sp=uc.reg_read(UC_X86_REG_ESP)
        if at in (0x5d13c2,0x5d0f2b):seen[hex(at)]=seen.get(hex(at),0)+1
        if at in imports:
            name=imports[at]
            if name=='GetCurrentProcess':ret(result=0xffffffff)
            elif name=='VirtualQuery':
                address,out,length=struct.unpack('<III',uc.mem_read(sp+4,12))
                base=address&~4095
                executable=0x400000<=address<0x900000 or dll.OPTIONAL_HEADER.ImageBase<=address<dll.OPTIONAL_HEADER.ImageBase+dll.OPTIONAL_HEADER.SizeOfImage
                uc.mem_write(out,struct.pack('<7I',base,base,0x40,4096,0x1000,0x40 if executable else 4,0x20000))
                ret(12,28)
            elif name=='ReadProcessMemory':
                process,address,out,length,copied=struct.unpack('<5I',uc.mem_read(sp+4,20))
                uc.mem_write(out,bytes(uc.mem_read(address,length)))
                if copied:put(copied,'<I',length)
                ret(20,1)
            elif name in ('memcpy','memmove'):
                out,source,length=struct.unpack('<III',uc.mem_read(sp+4,12))
                uc.mem_write(out,bytes(uc.mem_read(source,length)));ret(result=out)
            elif name=='memset':
                out,value,length=struct.unpack('<III',uc.mem_read(sp+4,12))
                uc.mem_write(out,bytes([value&255])*length);ret(result=out)
            else:raise AssertionError('Unmodeled executed Win32/CRT import '+name)
        elif at==0x5ad322:
            x,y=struct.unpack('<ff',uc.mem_read(sp+4,8));owner=uc.reg_read(UC_X86_REG_ECX)
            put(owner+0x338,'<ff',x,y)
            put(get(owner+0x31c)+0x260,'<ii',int(x),int(y));ret(8)
        elif at==0x5f10d3:
            source,target,out=struct.unpack('<III',uc.mem_read(sp+4,12))
            fc,fr=struct.unpack('<BB',uc.mem_read(source,2));tc,tr=struct.unpack('<BB',uc.mem_read(target,2))
            direction=directions[0] if fc<tc else directions[2] if fc>tc else directions[1] if fr>tr else directions[3]
            alloc=pathmem+(allocations%256)*16;allocations+=1
            put(alloc,'<BBB',fc,fr,direction);put(out+4,'<III',alloc,alloc+3,alloc+3);ret(12,1)
        elif at==0x5f0c8a:
            # Thiscall RET4 contract is separately instruction-tested by
            # test-secondary-finder-native.py; copy only its owned polygon.
            source=get(sp+4);begin,end,capacity=struct.unpack('<III',uc.mem_read(source+4,12))
            assert begin and begin<=end<=capacity and end-begin<=1600*3 and (end-begin)%3==0
            uc.mem_write(prepared_region,bytes(uc.mem_read(begin,end-begin)))
            owner=uc.reg_read(UC_X86_REG_ECX)
            put(owner+0x18,'<III',prepared_region,prepared_region+end-begin,prepared_region+end-begin)
            ret(4)
        elif at==0x61fe7f:ret()
    u.hook_add(UC_HOOK_CODE,hook)
    saved={UC_X86_REG_EBX:0x13579bdf,UC_X86_REG_ESI:0x31415926,UC_X86_REG_EDI:0x27182818,UC_X86_REG_EBP:0x20002000}
    def execute(entry,end,sp,expected_sp):
        for r,value in saved.items():u.reg_write(r,value)
        u.reg_write(UC_X86_REG_FPCW,0x37f);u.reg_write(UC_X86_REG_ESP,sp)
        try:u.emu_start(entry,end,count=200000)
        except Exception as e:raise RuntimeError((str(e),hex(u.reg_read(UC_X86_REG_EIP)),list(trace))) from e
        assert u.reg_read(UC_X86_REG_EIP)==end and u.reg_read(UC_X86_REG_ESP)==expected_sp
        assert all(u.reg_read(r)==v for r,v in saved.items()),'Nonvolatile register changed'
        assert u.reg_read(UC_X86_REG_FPCW)==0x37f
        assert not (u.reg_read(UC_X86_REG_FPSW)&0x3800),'x87 stack depth changed'
    if refresh_direction is not None:
        point=(340,340)
        old_corner={0:(180,340),1:(340,500),2:(500,340),3:(340,180)}[refresh_direction]
        endpoint=(340,180) if refresh_direction%2==0 else (500,340)
        if refresh_tail:
            endpoint={0:(360,328),1:(352,320),2:(320,328),3:(352,360)}[refresh_direction]
        refresh_event=0x30016500
        put(entity+0x338,'<ff',*point);put(sprite+0x260,'<ii',*point)
        put(ctl+0x18,'<I',1000);put(ctl+0x20,'<B',refresh_direction)
        put(ctl+0x24,'<iiii',*old_corner,*point);put(ctl+0x34,'<i',1)
        put(event,'<IIiiBBH8i',1000,0,1,0,refresh_direction,4,0,*old_corner,*point,*old_corner,*point)
        put(refresh_event,'<IIiiBBH8i',1001,0,1,0,refresh_direction,4,0,*point,*point,*point,*endpoint)
        put(stack,'<II',stop,refresh_event);u.reg_write(UC_X86_REG_ECX,ctl)
        execute(0x5d0945,stop,stack,stack+8)
        assert get(ctl+0x34,'<i')==1,'Native enqueue unexpectedly rearmed the completed leg'
        assert struct.unpack('<4i',u.mem_read(ctl+0x24,16))==(*point,*endpoint)
    rows=[];previous=0
    for frame in range(0,max(2,fps//10)+1):
        clock=frame*1000//fps;dt=clock-previous;previous=clock
        put(game+0x4b48,'<I',1000+clock)
        put(stack,'<I',dt);u.reg_write(UC_X86_REG_ECX,ctl)
        execute(0x5abfb7,0x5abfbc,stack,stack+4)
        native=(get(entity+0x338,'<f'),get(entity+0x33c,'<f'))
        put(xout,'<i',get(sprite+0x260,'<i'));put(yout,'<i',get(sprite+0x264,'<i'))
        put(stack,'<IIII',stop,sprite,xout,yout)
        execute(sym['draw'],stop,stack,stack+4)
        # Track slot is a bounded256-entry native array; no hand-filled flags.
        tracks=[sym['state']+40+i*240 for i in range(256)]
        found=[t for t in tracks if get(t+4)==entity];assert len(found)==1
        t=found[0]
        rows.append(dict(clock=clock,native=native,visible=(get(xout,'<i'),get(yout,'<i')),
            predicting=get(t+109,'<B'),unknown=get(t+121,'<B'),native_adjusting=get(t+116,'<B'),
            native44=get(ctl+0x44),serial=get(ctl+0x3c),queue_count=get(ctl+0x14)))
        if sym['autonomy']:
            sequence=get(sym['autonomy']);assert sequence>0
            record=struct.unpack('<24I',u.mem_read(sym['autonomy']+32+(sequence-1)%512*96,96))
            assert record[0]==sequence and record[1]==1 and record[2]==30302
            rows[-1]['private']=dict(x=record[11]/1024,y=record[12]/1024,mode=record[15],reason=record[16],extra_speed=record[19]/1024,finder_calls=record[22])
        assert native==(get(entity+0x338,'<f'),get(entity+0x33c,'<f')),'Draw changed native coordinates'
        assert get(ctl+0x14)==1 and get(ctl+0x3c)==0 and get(event+4)==0,'Queue/serial changed'
    fixed=bool(sym['align'])
    expected='0x5d0f2b' if aligning else '0x5d13c2'
    assert seen.get(expected)==len(rows),(seen,len(rows))
    assert sum(seen.values())==len(rows),'Native step was duplicated or suppressed'
    if conflicting_heading:
        assert all(r['native'][0]==100 for r in rows) and rows[-1]['native'][1]<100,'Native conflicting route did not execute'
        autonomous=all(r['visible'][1]==100 for r in rows) and rows[-1]['visible'][0]>100
        assert autonomous==bool(sym['autonomy']),'C4 negative/C5 positive independence oracle failed'
        if sym['autonomy']:
            assert all(r['private']['mode']==0 for r in rows),'Conflicting test left the30px region'
            assert allocations>0,'Independent route never called verified finder'
    elif refresh_direction is not None:
        changed_axis=1 if refresh_direction%2==0 else 0
        if sym['endpoint_repair']:
            assert rows[-1]['native'][changed_axis]!=340,'Same-serial new middle leg still stalls'
            if refresh_tail:
                assert abs(rows[-1]['native'][changed_axis]-340)==12,'New middle leg was skipped'
                assert rows[-1]['native'][1-changed_axis]!=340,'Final longitudinal leg never resumed'
                assert all(r['native'][1-changed_axis]==340 or abs(r['native'][changed_axis]-340)==12 for r in rows), 'Native move skipped the authenticated two-leg route'
            else:
                assert all(r['native'][1-changed_axis]==340 for r in rows),'New leg left its authenticated axis'
                assert abs(rows[-1]['native'][changed_axis]-340)>=12,'New leg did not advance at native speed'
        else:
            assert all(r['native'][changed_axis]==340 for r in rows),'Pinned baseline no longer skips new middle leg'
            if not refresh_tail:assert all(r['native']==(340,340) for r in rows),'Pinned baseline no longer reproduces endpoint stall'
        if not sym['autonomy']:assert allocations==0
    elif sym['autonomy']:
        assert all(not r['predicting'] and not r['unknown'] and not r['native_adjusting'] for r in rows),rows
        assert allocations>0,'Private locomotion owner did not invoke verified finder'
        assert rows[-1]['visible'][0]>rows[0]['visible'][0] and all(r['visible'][1]==100 for r in rows),rows
    elif sym['unified']:
        assert all(not r['predicting'] and not r['unknown'] and not r['native_adjusting'] for r in rows),rows
        assert allocations==0,'Unified presenter invoked autonomous finder'
        assert rows[-1]['visible'][0]>rows[0]['visible'][0] and all(r['visible'][1]==100 for r in rows),rows
        assert all(abs(r['visible'][0]-r['native'][0])<=6 for r in rows),('Excessive native/display separation',rows)
    elif fixed:
        assert all(r['predicting'] and not r['unknown'] and not r['native_adjusting'] for r in rows),rows
        assert rows[-1]['visible'][0]>rows[0]['visible'][0] and all(r['visible'][1]==100 for r in rows),('Transposed native route heading',rows)
    elif aligning:assert all(r['native_adjusting'] and not r['predicting'] for r in rows),rows
    else:assert all(r['unknown'] and not r['predicting'] for r in rows),rows
    return dict(module_sha256=hashlib.sha256(module_path.read_bytes()).hexdigest(),fps=fps,
        endpoint_refresh_direction=refresh_direction,endpoint_final_leg=refresh_tail,endpoint_repair=sym['endpoint_repair'],
        strict_autonomy=bool(sym['autonomy']),conflicting_heading=conflicting_heading,
        native_alignment=aligning,fixed=fixed,unified_trajectory=sym['unified'],finder_calls=allocations,frames=rows,native_calls=seen,
        stack_registers_x87_preserved=True)

cases=[]
for path in ([a.baseline] if a.baseline else [])+[a.candidate]:
    for fps in (64,128,256):
        for align in (False,True):cases.append(case(path,fps,align))
        cases.append(case(path,fps,False,conflicting_heading=True))
        for direction in range(4):
            for tail in (False,True):cases.append(case(path,fps,False,direction,tail))
report=dict(scope=__doc__,native_xy_directions=directions,client_sha256=PIN,crt_sha256=hashlib.sha256(a.crt.read_bytes()).hexdigest(),candidate_sha256=hashlib.sha256(a.candidate.read_bytes()).hexdigest(),cases=cases,gameplay_tested=False)
a.output.write_text(json.dumps(report,indent=2),encoding='utf-8')
print(json.dumps(dict(passed=True,cases=len(cases),output=str(a.output),gameplay_tested=False)))
