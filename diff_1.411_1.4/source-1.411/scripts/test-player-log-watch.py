"""Windows isolated diagnostic fixture checks. Never launches a real game."""
import argparse,ctypes,hashlib,json,os,shutil,subprocess,time,uuid,zipfile
from ctypes import wintypes
from pathlib import Path

def main():
    p=argparse.ArgumentParser()
    for key in ('exporter','fixture','launcher','work'):p.add_argument('--'+key,required=True,type=Path)
    a=p.parse_args();a.work.mkdir(parents=True,exist_ok=False)
    k=ctypes.WinDLL('kernel32',use_last_error=True)
    k.CreateEventW.argtypes=[ctypes.c_void_p,wintypes.BOOL,wintypes.BOOL,wintypes.LPCWSTR];k.CreateEventW.restype=wintypes.HANDLE
    k.WaitForSingleObject.argtypes=[wintypes.HANDLE,wintypes.DWORD];k.WaitForSingleObject.restype=wintypes.DWORD
    k.CloseHandle.argtypes=[wintypes.HANDLE]
    k.GetProcessTimes.argtypes=[wintypes.HANDLE]+[ctypes.POINTER(wintypes.FILETIME)]*4
    k.TerminateProcess.argtypes=[wintypes.HANDLE,wintypes.UINT]
    k.OpenProcess.argtypes=[wintypes.DWORD,wintypes.BOOL,wintypes.DWORD];k.OpenProcess.restype=wintypes.HANDLE
    created=[];results={}
    def launch(args,**kw):
        proc=subprocess.Popen(list(map(str,args)),creationflags=subprocess.CREATE_NO_WINDOW,**kw);created.append(proc);return proc
    def setup(name,mode):
        root=a.work/name;native=root/'runtime/client-patched';native.mkdir(parents=True)
        exe=native/'Client.exe';shutil.copyfile(a.fixture,exe)
        proc=launch([exe,mode],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        until=time.monotonic()+5
        while not (native/'fixture.ready').exists() and time.monotonic()<until:
            assert proc.poll() is None,(name,proc.returncode);time.sleep(.01)
        assert (native/'fixture.ready').is_file(),name
        stamps=[wintypes.FILETIME() for _ in range(4)]
        assert k.GetProcessTimes(int(proc._handle),*[ctypes.byref(v) for v in stamps])
        birth=stamps[0].dwHighDateTime<<32|stamps[0].dwLowDateTime
        return root,proc,birth
    def observe(root,proc,birth,wait=True):
        name='Local\\QQTangPlayerLogs-fixture-'+uuid.uuid4().hex
        event=k.CreateEventW(None,True,False,name);assert event
        cmd=[a.exporter,'-root',root,'-output-dir',root/'output','-watch-pid',proc.pid,'-watch-created',birth,'-watch-ready-event',name,'-no-ui']
        watcher=launch(cmd,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        if wait:assert k.WaitForSingleObject(event,3000)==0,'hook not ready'
        k.CloseHandle(event)
        return watcher
    def finish(watcher,root,want_archive,reason=None):
        out,err=watcher.communicate(timeout=20)
        assert watcher.returncode==0,err.decode(errors='replace')
        files=list((root/'output').glob('*.zip'))
        assert len(files)==int(want_archive),(root,files,out,err)
        assert not list((root/'output').glob('*.partial'))
        if want_archive:
            result=json.loads(out);assert Path(result['Archive'])==files[0]
            with zipfile.ZipFile(files[0]) as z:
                assert z.testzip() is None
                data={n:z.read(n) for n in z.namelist()}
                assert all(b'CANARY-NOT-TO-EXPORT' not in d for d in data.values())
                trigger=json.loads(data['automatic-trigger.json']);assert trigger['reason']==reason
                if reason=='exception_dialog':
                    assert result['CrashReports']>=1
                    assert result['Processes']==1
                    assert any(b'0x0303010F' in d for n,d in data.items() if n.startswith('current-crash-dialog-'))
                if reason=='fatal_process_exit':assert trigger['exit_code']=='0xC0000005'
            return dict(archive=files[0].name,files=result['Files'],reports=result['CrashReports'])
        assert not out
        return dict(silent=True)
    try:
        for name,mode,reason in [('initial','', 'exception_dialog'),('event','--error-after','exception_dialog'),('fatal','--abnormal-exit','fatal_process_exit'),('normal','--clean-exit',None)]:
            root,proc,birth=setup(name,mode)
            if name=='event':
                native=root/'runtime/client-patched';(native/'fixture.ready').unlink()
                second_game=launch([native/'Client.exe','--idle'],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
                until=time.monotonic()+3
                while not (native/'fixture.ready').exists() and time.monotonic()<until:time.sleep(.01)
                assert (native/'fixture.ready').exists()
            watcher=observe(root,proc,birth)
            results[name]=finish(watcher,root,reason is not None,reason)
            if proc.poll() is None:k.TerminateProcess(int(proc._handle),0);proc.wait(timeout=3)
        root,proc,birth=setup('duplicate','--idle');first=observe(root,proc,birth)
        second=observe(root,proc,birth,False)
        results['duplicate']=finish(second,root,False)
        assert first.poll() is None
        k.TerminateProcess(int(proc._handle),0);proc.wait(timeout=3)
        finish(first,root,False)
        root,proc,birth=setup('wrong-birth','--idle');watcher=observe(root,proc,birth+1,False)
        out,err=watcher.communicate(timeout=5)
        assert watcher.returncode!=0 and b'creation time mismatch' in err
        assert not list((root/'output').glob('*.zip'));results['wrong_birth']=dict(rejected=True)
        k.TerminateProcess(int(proc._handle),0);proc.wait(timeout=3)
        root,proc,birth=setup('wrong-root','--idle')
        other=a.work/'other';(other/'runtime/client-patched').mkdir(parents=True);shutil.copyfile(a.fixture,other/'runtime/client-patched/Client.exe')
        watcher=observe(other,proc,birth,False);out,err=watcher.communicate(timeout=5)
        assert watcher.returncode!=0 and b'not this installation' in err
        results['wrong_root']=dict(rejected=True)
        k.TerminateProcess(int(proc._handle),0);proc.wait(timeout=3)
        # The actual packaged launch executable attaches before ResumeThread.
        root=a.work/'normal-launch';native=root/'runtime/client-patched';native.mkdir(parents=True)
        shutil.copyfile(a.fixture,native/'Client.exe');binary=root/'runtime/bin';binary.mkdir()
        shutil.copyfile(a.exporter,binary/'qqt-player-log-export.exe');shutil.copyfile(a.launcher,binary/'qqt-launch-local.exe')
        cmd=launch([binary/'qqt-launch-local.exe','-exe',native/'Client.exe','-cwd',native,'-wait','100ms','-out',root/'launch.json','--','--clean-exit'],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        out,err=cmd.communicate(timeout=15)
        assert cmd.returncode==0,err.decode(errors='replace')
        assert b'player diagnostics ready for pid ' in err,err
        result=json.loads((root/'launch.json').read_bytes());assert result['pid']>0
        results['normal_launcher']=dict(ready_before_resume=True,pid=result['pid'])
        # Tampered helper is refused; ordinary launch still proceeds.
        handle=k.OpenProcess(0x100000,False,result['pid'])
        if handle:
            assert k.WaitForSingleObject(handle,5000)==0
            k.CloseHandle(handle)
        until=time.monotonic()+5
        while True:
            try:(binary/'qqt-player-log-export.exe').write_bytes(b'MZ altered helper');break
            except PermissionError:
                if time.monotonic()>until:raise
                time.sleep(.05)
        (native/'fixture.ready').unlink()
        cmd=launch([binary/'qqt-launch-local.exe','-exe',native/'Client.exe','-cwd',native,'-wait','100ms','-out',root/'tampered.json','--','--clean-exit'],stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        out,err=cmd.communicate(timeout=15)
        assert cmd.returncode==0 and b'player diagnostics unavailable' in err
        results['tampered_helper']=dict(rejected=True,game_launch_preserved=True)
    finally:
        for proc in reversed(created):
            if proc.poll() is None:k.TerminateProcess(int(proc._handle),0);proc.wait(timeout=5)
    results['fixture_sha256']=hashlib.sha256(a.fixture.read_bytes()).hexdigest()
    results['exporter_sha256']=hashlib.sha256(a.exporter.read_bytes()).hexdigest()
    results['launcher_sha256']=hashlib.sha256(a.launcher.read_bytes()).hexdigest()
    (a.work/'verified.json').write_text(json.dumps(results,ensure_ascii=False,indent=2),encoding='utf8')
    print(json.dumps(results,ensure_ascii=False))

if __name__=='__main__':main()
