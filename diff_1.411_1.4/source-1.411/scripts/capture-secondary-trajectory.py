"""Read the bounded scalar trajectory diagnostics from an authorized QA client.

No input, injection, process writes, packets, account fields or arbitrary memory
dump. Caller must pin both the client directory and compiled module digest.
"""
from pathlib import Path
import argparse,hashlib,importlib.util,json,struct,subprocess,time
from contextlib import ExitStack

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--pid',type=int,required=True)
    p.add_argument('--client-root',type=Path,required=True)
    p.add_argument('--sha256',required=True)
    p.add_argument('--nm',type=Path,required=True)
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--seconds',type=int,default=10)
    a=p.parse_args();assert 1<=a.seconds<=60
    spec=importlib.util.spec_from_file_location('readonly_client',Path(__file__).with_name('diagnose-client-sync.py'))
    diag=importlib.util.module_from_spec(spec);spec.loader.exec_module(diag)
    root=a.client_root.resolve();module=root/'qqtfeatures.pyd'
    assert hashlib.sha256(module.read_bytes()).hexdigest()==a.sha256
    process=diag.WindowsProcess(a.pid)
    try:
        assert process.path==root/'Client.exe'
        modules=[(path,base,size) for path,base,size in process.modules() if path==module]
        assert len(modules)==1
        symbols=subprocess.check_output([str(a.nm),'--defined-only','--demangle',str(module)],text=True)
        addresses=[int(line.split()[0],16) for line in symbols.splitlines() if line.endswith('real_turn::trajectoryDiagnostics')]
        assert len(addresses)==1
        import pefile
        pe=pefile.PE(str(module));address=modules[0][1]+addresses[0]-pe.OPTIONAL_HEADER.ImageBase
        repair_symbols=[int(line.split()[0],16) for line in symbols.splitlines() if line.endswith('real_turn::endpointRepairDiagnostics')]
        assert len(repair_symbols)<=1
        repair_address=modules[0][1]+repair_symbols[0]-pe.OPTIONAL_HEADER.ImageBase if repair_symbols else None
        # Corresponds to the x86 all-uint32 TrajectoryRecord; compile-time
        # assertions in the production-entry regression guard these sizes.
        header=32;size=76;capacity=1024;last=0;lost=0;written=0;start=time.monotonic()
        names=('sequence','kind','id','serial','game','entity','sprite','controller','tick',
               'native_x','native_y','draw_x','draw_y','source','delay_ms','age_ms','queued','cut','flags')
        a.output.parent.mkdir(parents=True,exist_ok=True)
        repairs_written=0;repairs_lost=0;repair_last=0
        repair_output=a.output.with_suffix('.endpoints.jsonl')
        with ExitStack() as stack:
            out=stack.enter_context(a.output.open('x',encoding='utf-8'))
            repair_out=stack.enter_context(repair_output.open('x',encoding='utf-8')) if repair_address else None
            while time.monotonic()-start<a.seconds:
                before=process.read(address,header)
                if before is None:raise RuntimeError('Diagnostic read failed')
                first=struct.unpack_from('<I',before)[0]
                block=process.read(address+header,size*capacity)
                after=process.read(address,header)
                if block is None or after is None:raise RuntimeError('Diagnostic snapshot failed')
                current=struct.unpack_from('<I',after)[0]
                if current<last:raise RuntimeError('Diagnostic sequence reset; restart capture')
                lower=max(last+1,current-capacity+1)
                if last and lower>last+1:lost+=lower-last-1
                for sequence in range(lower,first+1):
                    row=struct.unpack_from('<19I',block,((sequence-1)%capacity)*size)
                    if row[0]!=sequence:continue
                    record=dict(zip(names,row));record['capture_s']=round(time.monotonic()-start,6)
                    out.write(json.dumps(record,separators=(',',':'))+'\n');written+=1
                last=first
                if repair_address:
                    block=process.read(repair_address,4100)
                    if block is None:raise RuntimeError('Endpoint repair snapshot failed')
                    published=struct.unpack_from('<I',block)[0]
                    if published<repair_last:raise RuntimeError('Endpoint repair sequence reset')
                    lower=max(repair_last+1,published-63)
                    if repair_last and lower>repair_last+1:repairs_lost+=lower-repair_last-1
                    keys=('sequence','game','entity','controller','id','tick','serial','direction',
                          'x','y','corner_x','corner_y','end_x','end_y','phase_before','phase_reset')
                    for sequence in range(lower,published+1):
                        row=struct.unpack_from('<14I2i',block,4+((sequence-1)%64)*64)
                        if row[0]!=sequence:continue
                        record=dict(zip(keys,row));record['capture_s']=round(time.monotonic()-start,6)
                        repair_out.write(json.dumps(record,separators=(',',':'))+'\n');repairs_written+=1
                    repair_last=published
                time.sleep(.02)
        result={'pid':a.pid,'sha256':a.sha256,'records':written,'overwritten':lost,
                'endpoint_repairs':repairs_written,'endpoint_overwritten':repairs_lost,
                'seconds':round(time.monotonic()-start,3),'output':str(a.output)}
        print(json.dumps(result,ensure_ascii=False))
    finally:process.close()

if __name__=='__main__':main()
