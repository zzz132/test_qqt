"""Read only the bounded QQT numeric trace and current roster of one local PID.

PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_VM_READ only. No process writes,
input, remote calls, suspend, scanning, accounts or raw addresses in the output.
"""
import argparse
import ctypes as C
from ctypes import wintypes as W
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import struct
import time

class MODULEENTRY32W(C.Structure):
    _fields_=[('dwSize',W.DWORD),('th32ModuleID',W.DWORD),('th32ProcessID',W.DWORD),
              ('GlblcntUsage',W.DWORD),('ProccntUsage',W.DWORD),('modBaseAddr',C.c_void_p),
              ('modBaseSize',W.DWORD),('hModule',W.HMODULE),('szModule',W.WCHAR*256),('szExePath',W.WCHAR*260)]

FIELDS='sequence kind thread game epoch map tick npc actor stats practice infinite hp maximumRaw defense rawLow rawHigh flames after messageTick x y popup flags'.split()

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--pid',type=int,required=True)
    p.add_argument('--module',default='qqtfeatures.pyd')
    p.add_argument('--seconds',type=float,default=0)
    p.add_argument('--output',type=Path,required=True)
    args=p.parse_args()
    assert 0<=args.seconds<=30
    k=C.WinDLL('kernel32',use_last_error=True)
    k.CreateToolhelp32Snapshot.argtypes=[W.DWORD,W.DWORD];k.CreateToolhelp32Snapshot.restype=W.HANDLE
    k.Module32FirstW.argtypes=[W.HANDLE,C.POINTER(MODULEENTRY32W)];k.Module32FirstW.restype=W.BOOL
    k.Module32NextW.argtypes=k.Module32FirstW.argtypes;k.Module32NextW.restype=W.BOOL
    k.OpenProcess.argtypes=[W.DWORD,W.BOOL,W.DWORD];k.OpenProcess.restype=W.HANDLE
    k.ReadProcessMemory.argtypes=[W.HANDLE,C.c_void_p,C.c_void_p,C.c_size_t,C.POINTER(C.c_size_t)];k.ReadProcessMemory.restype=W.BOOL
    k.CloseHandle.argtypes=[W.HANDLE];k.CloseHandle.restype=W.BOOL
    h=k.OpenProcess(0x1000|0x10,False,args.pid)
    if not h:raise C.WinError(C.get_last_error())
    def read(address,size):
        b=C.create_string_buffer(size);done=C.c_size_t()
        if not k.ReadProcessMemory(h,address,b,size,C.byref(done)) or done.value!=size:raise C.WinError(C.get_last_error())
        return b.raw
    def u32(address):return struct.unpack('<I',read(address,4))[0]
    def module():
        snap=k.CreateToolhelp32Snapshot(0x18,args.pid)
        if snap==C.c_void_p(-1).value:raise C.WinError(C.get_last_error())
        try:
            row=MODULEENTRY32W();row.dwSize=C.sizeof(row)
            ok=k.Module32FirstW(snap,C.byref(row))
            while ok:
                if row.szModule.lower()==args.module.lower():return row.modBaseAddr,Path(row.szExePath)
                ok=k.Module32NextW(snap,C.byref(row))
        finally:k.CloseHandle(snap)
        raise RuntimeError('Requested module is not loaded by this PID')
    snapshots=[];records={};state={};seen=None
    try:
        base,path=module()
        # Parse only this loaded module's PE export directory, not arbitrary
        # regions of the process. Dependencies are the existing local tools.
        try:import pefile
        except ImportError:raise RuntimeError('Use the established pefile tool environment') from None
        pe=pefile.PE(str(path))
        exports=getattr(pe,'DIRECTORY_ENTRY_EXPORT',None)
        rva=next((v.address for v in exports.symbols if v.name==b'QQT_NPCDamageTraceV1'),None) if exports else None
        state=dict(available=rva is not None,module_sha256=hashlib.sha256(path.read_bytes()).hexdigest())
        def trace():
            if rva is None:return
            address=base+rva
            for _ in range(12):
                a=read(address,32)
                assert a[:8]==b'QQTDMG1\0'
                schema,size,capacity,version,last,overwritten=struct.unpack('<6I',a[8:])
                assert (schema,size,capacity)==(1,96,128)
                if version&1:continue
                data=read(address+32,size*capacity)
                if u32(address+20)!=version:continue
                state.pop('snapshot_busy',None)
                state.update(last_sequence=last,overwritten=overwritten,version=version)
                for values in struct.iter_unpack('<24I',data):
                    row=dict(zip(FIELDS,values))
                    if not row['sequence']:continue
                    # Raw process/object pointers are needed only for scoped
                    # collection. Keep anonymous per-process tokens outside it.
                    for field in ('game','actor','stats'):
                        row[field+'_token']=hashlib.sha256((str(args.pid)+':'+field+':'+str(row.pop(field))).encode()).hexdigest()[:12]
                    row['raw_damage_sum']=(row.pop('rawHigh')<<32)|row.pop('rawLow')
                    row['hp_signed']=row['hp'] if row['hp']<0x80000000 else row['hp']-0x100000000
                    records[row['sequence']]=row
                if len(records)>4096:
                    retired=sorted(records)[:-4096]
                    state['collector_retired']=state.get('collector_retired',0)+len(retired)
                    for sequence in retired:del records[sequence]
                return
            state['snapshot_busy']=True
        def roster():
            nonlocal seen
            try:
                game=u32(0x806a78+0x7d4)
                if not game:return
                epoch=u32(game+0x10);begin,end=u32(game+0x264c),u32(game+0x2650)
                if not begin or end<begin or (end-begin)%4 or end-begin>256*4:return
                rows=[]
                for (actor,) in struct.iter_unpack('<I',read(begin,end-begin)):
                    if not actor:continue
                    payload=read(actor,0x6f0);get=lambda o:struct.unpack_from('<I',payload,o)[0]
                    ident=struct.unpack_from('<H',payload,0x328)[0];stats=get(0x400)
                    if not stats or (ident>=20000 and not 30300<=ident<30556):continue
                    s=read(stats,0x300)
                    rows.append(dict(id=ident,health=struct.unpack_from('<I',s,0xe0)[0]^0x1234,
                        maximumRaw=struct.unpack_from('<I',s,0x2fc)[0],attack=struct.unpack_from('<I',s,0x2f0)[0],
                        defense=u32(actor+0x938) if ident>=30300 else None,popup=get(0x6ec),popup_active=payload[0x6e8]))
                if game!=u32(0x806a78+0x7d4) or epoch!=u32(game+0x10):return
                stamp=json.dumps([epoch,rows],sort_keys=True)
                if stamp!=seen:
                    snapshots.append(dict(at=time.monotonic(),epoch=epoch,scene_tick=u32(game+0x4b48),
                        practice=read(0x85d97c,1)[0],actors=rows));seen=stamp
            except OSError:pass # A scene may be destroyed during a read-only sample.
        deadline=time.monotonic()+args.seconds
        while True:
            trace()
            if args.module.lower()=='qqtfeatures.pyd':roster()
            if time.monotonic()>=deadline:break
            time.sleep(min(0.05,max(0,deadline-time.monotonic())))
        result=dict(created_utc=datetime.now(timezone.utc).isoformat(),access='QUERY_LIMITED_INFORMATION | VM_READ',
                    trace=state,records=[records[k] for k in sorted(records)],snapshots=snapshots,
                    process_modified=False,desktop_input=False)
        args.output.parent.mkdir(parents=True,exist_ok=True)
        args.output.write_text(json.dumps(result,ensure_ascii=False,indent=2)+'\n','utf-8')
        print(json.dumps(dict(trace=state,records=len(records),snapshots=len(snapshots),output=str(args.output)),ensure_ascii=False))
    finally:k.CloseHandle(h)

if __name__=='__main__':main()
