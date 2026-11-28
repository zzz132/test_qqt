#!/usr/bin/env python3
"""Isolated monitor contract tests; optionally run them in the retail 2.3 DLL.

The embedded fixture deliberately has no game/native UI, account store, socket,
or host time/os global. Filesystem/time doubles make the long-duration and
multi-process budgets deterministic. One extra 2.3 test uses builtin nt and a
real Chinese/space path, without injecting os.py or any game dependency.
"""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import time


ROOT = Path(__file__).resolve().parents[1]
FRAGMENT = ROOT / "scripts/feature-ui/long_session_monitor_fragment.py"


# Keep this fixture ASCII and Python 2.3 compatible too.
FIXTURE = r'''
import sys
import marshal
import _codecs
try: decimal = long
except NameError: decimal = int
cases = []
token = '0123456789abcdef0123456789abcdef'
directory = u'E:/monitor/session'

def octets(text): return _codecs.ascii_encode(text)[0]
def ascii_text(data):
    if type('') != type(u''):return data
    return _codecs.ascii_decode(data)[0]

def ok(name):
    cases.append(name)
    print('PASS ' + name)

class VFS:
    def __init__(self):
        self.files, self.sizes, self.dirs = {}, {}, {directory:1}
        self.handles, self.serial = {}, 0
        self.opens, self.writes, self.stats, self.listdirs = 0, 0, 0, 0
        self.mkdirs, self.rmdirs, self.fail_write = 0, 0, 0
    def read(self, name):
        return octets('').join(self.files[name])
    def seed(self, name, data):
        self.files[name], self.sizes[name] = [data], len(data)

class VPath:
    def __init__(self, fs): self.fs = fs
    def isabs(self, name): return len(name)>2 and name[1:3] in (u':/', u':\\')
    def abspath(self, name): return name.replace(u'\\',u'/')
    def join(self, parent, name): return parent.rstrip(u'/') + u'/' + name
    def dirname(self, name): return name[:name.rfind(u'/')]
    def isdir(self, name): return name in self.fs.dirs
    def isfile(self, name): return name in self.fs.files
    def islink(self, name): return 0
    def exists(self, name): return name in self.fs.dirs or name in self.fs.files
    def getsize(self, name):
        self.fs.stats += 1
        return self.fs.sizes[name]

class VOS:
    O_WRONLY, O_APPEND, O_CREAT, O_EXCL, O_BINARY = 1, 2, 4, 8, 16
    def __init__(self, fs, pid):
        self.fs, self.pid, self.path = fs, pid, VPath(fs)
        self.environ = {'QQT_LONG_SESSION_MONITOR':'1',
            'QQT_LONG_SESSION_DIR':directory, 'QQT_LONG_SESSION_TOKEN':token}
    def getpid(self): return self.pid
    def mkdir(self, path):
        self.fs.mkdirs += 1
        if path in self.fs.dirs or path in self.fs.files:
            raise OSError(17, 'exists')
        self.fs.dirs[path] = 1
    def rmdir(self, path):
        self.fs.rmdirs += 1
        del self.fs.dirs[path]
    def listdir(self, path):
        self.fs.listdirs += 1
        return [name[len(path)+1:] for name in self.fs.files
                if name.startswith(path+u'/') and u'/' not in name[len(path)+1:]]
    def open(self, path, flags, mode):
        self.fs.opens += 1
        if path in self.fs.files and flags & self.O_EXCL:
            raise OSError(17, 'exists')
        if path not in self.fs.files:
            assert flags & self.O_CREAT
            self.fs.seed(path, octets(''))
        self.fs.serial += 1
        fd = self.fs.serial
        self.fs.handles[fd] = path
        return fd
    def write(self, fd, data):
        self.fs.writes += 1
        if self.fs.fail_write: raise IOError('controlled full disk')
        path = self.fs.handles[fd]
        self.fs.files[path].append(data)
        self.fs.sizes[path] += len(data)
        return len(data)
    def close(self, fd): del self.fs.handles[fd]

class Clock:
    def __init__(self): self.now = 0.0
    def time(self): return 1792700000.0 + self.now
    def perf_counter(self): return self.now
    def clock(self): return self.now

class GC:
    def __init__(self, clock): self.calls, self.collects, self.clock = 0, 0, clock
    def get_objects(self):
        self.calls += 1
        self.clock.now += 0.003
        return [1,2,3,4]
    def collect(self):
        self.collects += 1
        raise AssertionError('collect is forbidden')

class Host:
    def __init__(self):
        self.calls, self.fail, self.result = 0, None, object()
    def call(self, *args, **keywords):
        self.calls += 1
        if self.fail is not None: raise self.fail
        return self.result

def raw(callback):
    if getattr(callback,'im_self',None) is not None: return callback
    return getattr(callback, 'im_func', callback)

def install(ns, os_module, clock, gc_module):
    saved = {}
    for name, module in (('os', os_module), ('time', clock), ('gc', gc_module)):
        saved[name] = sys.modules.get(name)
        sys.modules[name] = module
    try:
        eval(compile(fragment, 'long_session_monitor_fragment.py', 'exec'), ns, ns)
    finally:
        for name in ('os','time','gc'):
            if saved[name] is None:
                del sys.modules[name]
            else:
                sys.modules[name] = saved[name]

def fixture(pid=42, fs=None, changes=None, hook='QQTPracticeWatcher'):
    if fs is None: fs = VFS()
    os_module, clock, host = VOS(fs,pid), Clock(), Host()
    gc_module = GC(clock)
    if changes: os_module.environ.update(changes)
    class Target: pass
    Target.OnDraw = staticmethod(host.call)
    ns = {hook:Target, '__builtins__':__builtins__}
    original = raw(Target.OnDraw)
    install(ns,os_module,clock,gc_module)
    return ns,os_module,clock,gc_module,host,Target,original

def draw(target, *args, **keywords): return raw(target.OnDraw)(*args,**keywords)

def rows(fs):
    result = []
    for name in fs.files:
        if not name.endswith(u'.tsv'): continue
        lines = ascii_text(fs.read(name)).splitlines()
        assert len(lines) >= 3
        header = lines[0].split('\t')
        assert header[0] == '#qqt-long-session-ui' and header[1] == '1'
        assert len(header) == 5 and header[3] == token
        names = lines[1].split('\t')
        assert len(names) == 40 and len(dict([(n,1) for n in names])) == 40
        for line in lines[2:]:
            values = [decimal(v) for v in line.split('\t')]
            assert len(values) == 40
            result.append(dict(zip(names,values)))
    ordered=[(value['seq'],value) for value in result]
    ordered.sort()
    return [item[1] for item in ordered]

# OFF must preserve the exact original callback bytecode/object and return.
ns,os_module,clock,gc_module,host,target,original = fixture(
    changes={'QQT_LONG_SESSION_MONITOR':'0'})
code = getattr(original,'func_code',getattr(original,'__code__',None))
if code is None:
    method = getattr(original,'im_func',getattr(original,'__func__',original))
    code = getattr(method,'func_code',getattr(method,'__code__',None))
before = marshal.dumps(code)
assert raw(target.OnDraw) is original
assert draw(target) is host.result and host.calls == 1
assert marshal.dumps(code) == before
assert 'qqtLongSessionMonitorState' not in ns
assert not os_module.fs.files and os_module.fs.mkdirs == 0 and gc_module.calls == 0
ok('off_callback_identity_bytes_return_no_io')

ns,os_module,clock,gc_module,host,target,original = fixture()
assert 'time' not in ns and 'os' not in ns
assert 'qqtLongSessionMonitorState' in ns, 'enabled monitor was not installed'
m = ns['qqtLongSessionMonitorState']
draw(target); clock.now=4.999; draw(target)
assert not os_module.fs.files and os_module.fs.mkdirs == 0
clock.now=5.0; assert draw(target,'unused',flag=1) is host.result
r = rows(os_module.fs)
assert len(r)==1 and r[0]['callback_count']==3 and r[0]['seq']==1
assert r[0]['interval_count']==2 and sum(m.hist)==2
assert r[0]['phase']==-1 and r[0]['state']==-1
assert r[0]['event_rows_len']==-1 and r[0]['interval_mean_us']>0
assert r[0]['hook_kind']==2 and m.gc_status==0 and gc_module.calls==0
assert len(m.hist)==8 and not os_module.fs.handles
ok('five_second_boundary_self_import_and_missing_values')

wrapped, state = raw(target.OnDraw), m
install(ns,os_module,clock,gc_module)
assert ns['qqtLongSessionMonitorState'] is state and raw(target.OnDraw) is wrapped
before_calls=host.calls; draw(target)
assert host.calls==before_calls+1
ok('repeated_append_is_idempotent')

new_namespace={'QQTPracticeWatcher':target,'__builtins__':__builtins__}
install(new_namespace,os_module,clock,gc_module)
assert new_namespace['qqtLongSessionMonitorState'] is state
assert raw(target.OnDraw) is wrapped
ok('callback_marker_prevents_cross_namespace_double_hook')

ns,os_module,clock,gc_module,host,target,original = fixture(pid=43)
m=ns['qqtLongSessionMonitorState']; error=ValueError('original failure')
host.fail=error; clock.now=5.0; os_module.fs.fail_write=1
try:
    draw(target)
    raise AssertionError('original exception swallowed')
except ValueError:
    assert sys.exc_info()[1] is error
assert host.calls==1 and m.draw_errors==1 and not m.enabled
assert not os_module.fs.handles and m.lock_path not in os_module.fs.dirs
assert m.observer_errors==1
opens=os_module.fs.opens
host.fail=None
assert draw(target) is host.result
assert os_module.fs.opens==opens and m.callbacks==1
ok('original_exception_identity_and_write_failure_self_stop')

ns,os_module,clock,gc_module,host,target,original = fixture(pid=44,hook='UI')
m=ns['qqtLongSessionMonitorState']; phase=['room']
ns.update({'Win_GetCurScreen':lambda:phase[0], 'qqtEventRows':[1,2],
    'qqtEventStage':{'rows':[3]},'qqtTeamStepPending':[],
    'qqtTrackState':{'pending':{'deadline':10}}, 'qqtEventRun':'',
    'qqtEventPreparing':None,'qqtEventFinish':None,'qqtEventReplay':0,
    'account':'DO_NOT_LOG_ACCOUNT','room_id':'DO_NOT_LOG_ROOM',
    'chat':'DO_NOT_LOG_CHAT'})
draw(target)
clock.now=1.1; phase[0]='game'; ns['qqtEventRun']='private-run-a';draw(target)
clock.now=2.2; ns['qqtEventRun']='private-run-b';draw(target)
clock.now=3.3; ns['qqtEventReplay']=1;draw(target)
clock.now=5.0; phase[0]='selRoom';ns['qqtEventReplay']=0;draw(target)
r=rows(os_module.fs)[0]
assert r['phase']==4 and r['phase_changes']==2
assert r['game_entries']==1 and r['game_exits']==1 and r['round_changes']==2
assert r['state_changes']==3 and r['hook_kind']==1
assert (r['event_rows_len'],r['event_stage_rows_len'],r['team_pending_len'],r['friend_pending_len'])==(2,1,0,1)
data=os_module.fs.read(m._filename(1))
for secret in ('DO_NOT_LOG_ACCOUNT','DO_NOT_LOG_ROOM','DO_NOT_LOG_CHAT',
               'private-run-a','private-run-b'):
    assert octets(secret) not in data
ok('phase_round_observations_whitelist_lengths_no_private_values')

ns,os_module,clock,gc_module,host,target,original = fixture(pid=45)
m=ns['qqtLongSessionMonitorState']
for i in range(1,121):
    clock.now=i*60.0;draw(target)
assert gc_module.calls==0 and gc_module.collects==0 and m.gc_samples==0
assert m.gc_objects==-1 and m.gc_status==0
ok('gc_default_off_during_two_hour_simulated_session')

ns,os_module,clock,gc_module,host,target,original = fixture(pid=46,
    changes={'QQT_LONG_SESSION_GC':'1'})
m=ns['qqtLongSessionMonitorState']
assert m.gc_status==4 and m.gc_objects==-1
clock.now=59;draw(target);assert gc_module.calls==0
for i in range(1,122):
    clock.now=i*61.0;draw(target)
assert gc_module.calls==120 and gc_module.collects==0
assert m.gc_samples==120 and m.gc_status==3 and m.gc_objects==4
assert m.gc_cost_us>=2900 and m.gc_total_cost_us>=348000
ok('gc_opt_in_sixty_second_minimum_bounded_samples_and_cost')

class UnavailableGC: pass
fs=VFS();os_module=VOS(fs,465);clock=Clock();host=Host()
os_module.environ['QQT_LONG_SESSION_GC']='1'
class MissingGCTarget: pass
MissingGCTarget.OnDraw=staticmethod(host.call)
ns={'UI':MissingGCTarget,'__builtins__':__builtins__}
install(ns,os_module,clock,UnavailableGC())
m=ns['qqtLongSessionMonitorState']
clock.now=60;draw(MissingGCTarget)
assert m.gc_status==2 and m.gc_objects==-1 and m.gc_samples==0
assert rows(fs)[-1]['gc_status']==2 and rows(fs)[-1]['gc_objects']==-1
ok('unavailable_gc_is_missing_not_zero_or_disabled')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=47)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs
fs.dirs[m.lock_path]=1
clock.now=5;draw(target)
assert m.enabled and not fs.files and m.lock_path in fs.dirs
attempts=fs.mkdirs
clock.now=5.1;draw(target);assert fs.mkdirs==attempts
del fs.dirs[m.lock_path]
clock.now=10;draw(target)
assert len(rows(fs))==1 and m.lock_path not in fs.dirs
ok('foreign_lock_contention_skips_without_wait_or_removal')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=48)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs
fs.seed(m.stop_path,octets('user-stop\n'))
draw(target); assert m.enabled and fs.listdirs==0
clock.now=5;draw(target)
assert not m.enabled and rows(fs)[-1]['stop_reason']==5
writes=fs.writes; clock.now=100;draw(target);assert fs.writes==writes
assert fs.read(m.stop_path)==octets('user-stop\n')
ok('parent_stop_flag_checked_only_at_flush_and_never_overwritten')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=485)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs
fs.dirs[m.lock_path]=1;fs.seed(m.stop_path,octets('user-stop\n'))
clock.now=5;draw(target)
assert not m.enabled and m.stop_reason==5 and m.lock_path in fs.dirs
assert fs.writes==0 and fs.listdirs==0
ok('stop_request_also_stops_when_foreign_lock_is_stale')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=486)
m=ns['qqtLongSessionMonitorState'];m.callback_cap=3
draw(target);clock.now=0.1;draw(target);clock.now=0.2;draw(target)
assert m.callbacks==3 and not os_module.fs.files
for i in range(30):clock.now=0.3+i*0.01;draw(target)
assert m.callbacks==3 and not os_module.fs.files
clock.now=5;draw(target)
assert not m.enabled and rows(os_module.fs)[-1]['stop_reason']==3
ok('capture_cap_remains_bounded_and_waits_for_five_second_flush')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=49)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs
for i in range(1,18001):
    clock.now=i*5.0;draw(target)
    if not m.enabled:break
assert not m.enabled and m.sequence<=17280 and m.callbacks<=10000000
assert len(fs.files)<=2 and sum(fs.sizes.values())<=4194304
assert max(fs.sizes.values())<=2097152 and len(m.hist)==8
assert rows(fs)[-1]['stop_reason'] in (2,4)
assert gc_module.calls==0 and not fs.handles and m.lock_path not in fs.dirs
print('CAPACITY rows=%d callbacks=%d files=%d bytes=%d max_file=%d' % (
    m.sequence,m.callbacks,len(fs.files),sum(fs.sizes.values()),max(fs.sizes.values())))
ok('default_twenty_four_hour_capacity_all_rows_bounded')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=495)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs;phase_calls=[0]
def phase_probe():
    phase_calls[0]+=1
    return 'game'
ns['Win_GetCurScreen']=phase_probe
for i in range(216001):
    clock.now=i/30.0;draw(target)
assert m.callbacks==216001 and sum(m.hist)==216000 and len(m.hist)==8
assert fs.listdirs<=1440 and fs.writes<=1440 and phase_calls[0]<=7201
assert gc_module.calls==0 and m.gc_samples==0 and len(fs.files)<=2
print('RATE_SIM callbacks=%d interval_count=%d flushes=%d phase_samples=%d' % (
    m.callbacks,m.intervals,fs.writes,phase_calls[0]))
ok('two_hour_thirty_hz_callbacks_no_per_frame_io_or_scans')

ns,os_module,clock,gc_module,host,target,original=fixture(pid=50)
m=ns['qqtLongSessionMonitorState'];fs=os_module.fs
m.file_cap,m.total_cap,m.reserve=4096,8192,1024
for i in range(1,200):
    clock.now=i*5.0;draw(target)
    if not m.enabled:break
assert not m.enabled and m.segment==2 and m.stop_reason==1
assert len([n for n in fs.files if n.endswith(u'.tsv')])==2
assert rows(fs)[-1]['stop_reason']==1
assert max([fs.sizes[n] for n in fs.files if n.endswith(u'.tsv')])<=4096
assert sum([fs.sizes[n] for n in fs.files if n.endswith(u'.tsv')])<=8192
assert fs.read(m.stop_path)==octets('ui-budget-limit\n')
ok('two_segment_rotation_reserves_final_limit_record')

fs=VFS()
for i in range(16):
    ns,os_module,clock,gc_module,host,target,original=fixture(100+i,fs)
    clock.now=5;draw(target);assert ns['qqtLongSessionMonitorState'].sequence==1
ns,os_module,clock,gc_module,host,target,original=fixture(999,fs)
clock.now=5;draw(target);m=ns['qqtLongSessionMonitorState']
assert not m.enabled and len([n for n in fs.files if n.endswith(u'.tsv')])==16
assert m.stop_path in fs.files
ok('seventeenth_pid_lifecycle_stops_without_extra_ui_file')

fs=VFS()
for i in range(2):
    fs.seed(directory+u'/ui-%d-1792700000000.tsv'%(800+i),
            octets('x'*(2097152-500)))
ns,os_module,clock,gc_module,host,target,original=fixture(850,fs)
clock.now=5;draw(target);m=ns['qqtLongSessionMonitorState']
assert not m.enabled and m.stop_reason==1
assert sum([fs.sizes[n] for n in fs.files if n.endswith(u'.tsv')])<=4194304
assert m.stop_path in fs.files
ok('all_pid_files_share_one_four_mib_budget')

for changes in ({'QQT_LONG_SESSION_TOKEN':''},
    {'QQT_LONG_SESSION_TOKEN':'A'*32}, {'QQT_LONG_SESSION_TOKEN':'a'*33},
    {'QQT_LONG_SESSION_DIR':'relative/path'},
    {'QQT_LONG_SESSION_DIR':'E:/monitor/../escape'},
    {'QQT_LONG_SESSION_DIR':'E:/client-patched/monitor'},
    {'QQT_LONG_SESSION_DIR':'//host/share/monitor'}):
    ns,os_module,clock,gc_module,host,target,original=fixture(changes=changes)
    assert 'qqtLongSessionMonitorState' not in ns
    assert raw(target.OnDraw) is original and draw(target) is host.result
    assert not os_module.fs.files
ok('invalid_environment_never_changes_callbacks_or_writes')

fs=VFS();os_module=VOS(fs,53);clock=Clock();gc_module=GC(clock)
ns={'__builtins__':__builtins__};install(ns,os_module,clock,gc_module)
assert 'qqtLongSessionMonitorState' not in ns and not fs.files
ns,os_module,clock,gc_module,host,target,original=fixture(pid=54,hook='QQTSpectatorPump')
assert ns['qqtLongSessionMonitorState'].hook_kind==3
ok('absent_callback_no_widget_and_spectator_fallback_label')

# Actual retail classic-class zero-argument callback, not only bound doubles.
fs=VFS();os_module=VOS(fs,55);clock=Clock();gc_module=GC(clock)
called=[0]
class Classic:
    def OnDraw():
        called[0]+=1
        return 987
ns={'UI':Classic,'__builtins__':__builtins__}
install(ns,os_module,clock,gc_module)
assert draw(Classic)==987 and called[0]==1
ok('retail_classic_class_zero_argument_callback')

if sys.version_info[0] == 2:
    # No stdlib os/path/time global is provided to the actual fragment.
    # nt.environ is local to this fresh isolated interpreter process.
    import nt
    import _codecs
    env_saved={};keys=('QQT_LONG_SESSION_MONITOR','QQT_LONG_SESSION_DIR',
                     'QQT_LONG_SESSION_TOKEN','QQT_LONG_SESSION_GC')
    for name in keys:env_saved[name]=nt.environ.get(name)
    nt.environ['QQT_LONG_SESSION_MONITOR']='1'
    nt.environ['QQT_LONG_SESSION_DIR']=_codecs.mbcs_encode(real_directory)[0]
    nt.environ['QQT_LONG_SESSION_TOKEN']=token
    nt.environ['QQT_LONG_SESSION_GC']='0'
    saved_os=sys.modules.get('os');saved_time=sys.modules.get('time')
    if saved_os is not None:del sys.modules['os']
    class Actual:
        def OnDraw():return 654
    real_clock=Clock()
    sys.modules['time']=real_clock
    ns={'QQTPracticeWatcher':Actual,'__builtins__':__builtins__}
    try:
        eval(compile(fragment,'monitor-real-nt.py','exec'),ns,ns)
        assert 'qqtLongSessionMonitorState' in ns,'no-os builtin nt fallback failed'
        m=ns['qqtLongSessionMonitorState']
        assert type(m.directory)==type(u'') and m.directory==real_directory
        assert 'time' not in ns and 'os' not in ns
        real_clock.now=5
        assert draw(Actual)==654 and m.sequence==1
        data=open(m._filename(1),'rb').read()
        assert data.startswith('#qqt-long-session-ui\t1\t') and len(data)<4096
        assert u'ui-write.lock' not in nt.listdir(real_directory)
        nt.mkdir(m.lock_path)
        try:
            real_clock.now=10
            assert draw(Actual)==654 and m.sequence==1 and m.enabled
            assert u'ui-write.lock' in nt.listdir(real_directory)
        finally:
            nt.rmdir(m.lock_path)
        # Complete builtin import chain too: no time/os test module, no host
        # time binding, no wait. Force this one test deadline due immediately.
        del sys.modules['time']
        class BuiltinTimeTarget:
            def OnDraw():return 321
        builtin_ns={'UI':BuiltinTimeTarget,'__builtins__':__builtins__}
        eval(compile(fragment,'monitor-builtin-time.py','exec'),builtin_ns,builtin_ns)
        actual=builtin_ns['qqtLongSessionMonitorState']
        actual.next_flush=actual.started
        assert draw(BuiltinTimeTarget)==321 and actual.sequence==1
        assert actual.clock_kind==2 and actual.sample_cost_us>=0
        assert 'time' not in builtin_ns and 'os' not in builtin_ns
    finally:
        for name in keys:
            if env_saved[name] is None:
                if name in nt.environ:del nt.environ[name]
            else:nt.environ[name]=env_saved[name]
        if saved_os is not None:sys.modules['os']=saved_os
        elif 'os' in sys.modules:del sys.modules['os']
        if saved_time is not None:sys.modules['time']=saved_time
        else:del sys.modules['time']
    ok('actual_py23_nt_bytes_environment_chinese_space_path')
    ok('actual_py23_builtin_time_and_native_lock_contention')

print('LONG_SESSION_MONITOR_PASS cases=%d' % len(cases))
'''


def digest(data):
    return hashlib.sha256(data).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--python23-dll", type=Path)
    parser.add_argument("--negative-control", action="store_true",
                        help="Prove enabled-monitor assertions reject absent instrumentation.")
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    source = FRAGMENT.read_bytes()
    assert source.isascii(), "The retail parser requires ASCII-escaped source"
    fragment = source.decode("ascii").replace("\r\n", "\n")
    if args.negative_control:
        fragment = "# controlled absent instrumentation, not a product input\n"
    real_directory = args.output / "真实路径 空格" / "session"
    real_directory.mkdir(parents=True, exist_ok=True)
    prefix = "fragment = " + ascii(fragment) + "\n"
    prefix += "real_directory = u" + ascii(str(real_directory)) + "\n"
    fixture = (prefix + FIXTURE).encode("ascii")
    stem = "negative-control" if args.negative_control else "monitor"
    runner = args.output / (stem + "-fixture.py")
    runner.write_bytes(fixture)
    start = time.monotonic()
    if args.python23_dll:
        command = [r"C:\WINDOWS\SysWOW64\WindowsPowerShell\v1.0\powershell.exe",
                   "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
                   "-File", str(ROOT / "scripts/run-python23.ps1"),
                   "-PythonDll", str(args.python23_dll), "-ScriptFile", str(runner)]
    else:
        command = [sys.executable, "-B", str(runner)]
    result = subprocess.run(command, capture_output=True,
                            creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
    log = result.stdout + result.stderr
    log_path = args.output / (stem + ".log")
    log_path.write_bytes(log)
    receipt = {"fragment": str(FRAGMENT), "fragment_sha256": digest(source),
               "fixture": str(runner), "fixture_sha256": digest(fixture),
               "command": command, "exit_code": result.returncode,
               "elapsed_seconds": time.monotonic() - start,
               "negative_control": args.negative_control,
               "python23_dll": str(args.python23_dll) if args.python23_dll else None,
               "python23_dll_sha256": digest(args.python23_dll.read_bytes())
                   if args.python23_dll else None,
               "log": str(log_path), "log_sha256": digest(log),
               "passed_cases": sum(1 for line in log.splitlines()
                                   if line.startswith(b"PASS ")),
               "warning_lines": sum(1 for line in log.splitlines()
                                    if line.startswith(b"warning:")),
               "game_started": False, "server_started": False,
               "real_account_store_opened": False}
    receipt_path = args.output / (stem + "-result.json")
    receipt_path.write_text(json.dumps(receipt, ensure_ascii=False, indent=2)+"\n",
                            encoding="utf-8")
    display_lines = [line for line in log.splitlines()
                     if not line.startswith(b"warning:")]
    print(b"\n".join(display_lines[:60]).decode(
        "utf-8", errors="replace").encode("ascii", errors="backslashreplace").decode("ascii"))
    print(json.dumps({"result": str(receipt_path), "exit_code": result.returncode,
                      "passed_cases": receipt["passed_cases"]}, ensure_ascii=True))
    return result.returncode


if __name__ == "__main__":
    raise SystemExit(main())
