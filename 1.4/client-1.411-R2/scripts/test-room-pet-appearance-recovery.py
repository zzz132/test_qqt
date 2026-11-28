"""Exercise the complete room model adapter with the retail Python 2.3 getter.

Seat labels, native graphics and the private sender are explicit boundaries.
No game, server or player database is started.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess


FIXTURE = r'''
import marshal
Function = type(lambda:None)
def find(code,name):
    for child in code.co_consts:
        if hasattr(child,'co_code'):
            if child.co_name==name: return child
            try: return find(child,name)
            except KeyError: pass
    raise KeyError(name)
handle=file(retail_room_file,'rb')
try: getter_code=find(marshal.loads(handle.read()[8:]),'getUinbySeatID')
finally: handle.close()

def message(seat, owner, pet, kind, level, room=73):
    return 'QQT_ROOM_PET_APPEARANCE|1|%d|%d|%d|%d|%d|%d' % (room,owner,seat+1,pet,kind,level)

class Clock:
    value=100.0
    def time(self): return self.value

class Native:
    def __init__(self): self.ready=1;self.accept=1;self.calls=[];self.models={}
    def room_pet_appearance_ready(self): return self.ready
    def room_pet_appearance(self,seat,kind,level):
        self.calls.append((seat,kind,level))
        if self.accept: self.models[seat]=(kind,level)
        return self.accept

def setup():
    clock,native=Clock(),Native()
    labels={}
    for seat in range(8): labels['UI.room.player%d.uin' % (seat+1)]=str(1000001+seat)
    state={'screen':'room','uin':1000001,'sent':[],'allow':1,'denit':0}
    class Room:
        def OnDenit(): state['denit']+=1
    getter=Function(getter_code,{'__builtins__':__builtins__,'Win_GetText':lambda p:labels.get(p,'0')})
    env={'__builtins__':__builtins__,'long':long,'uin':1000001,'roomID':73,'isMeReady':0,
         'GetLocalUin':lambda:state['uin'],'Win_GetCurScreen':lambda:state['screen'],
         'getUinbySeatID':getter,'qqtNativeFeatures':native,'UI_children_room':Room}
    def send(channel,text): state['sent'].append((clock.value,channel,text));return state['allow']
    env['qqtSendFeatureCommand']=send
    def load():
        eval(compile(fragment,'full-room-pet-state-fragment','exec'),env)
        env['qqtRoomPetAppearanceClock']=clock
    load()
    return env,state,labels,native,clock,Room,load

# Each viewer uses actual retail getUinbySeatID (Win_GetText + int), while all
# eight authoritative records retain their real protocol fields and guards.
for missing in ('0',''):
    e,s,labels,n,c,room,load=setup()
    pump,receive=e['qqtPumpRoomPetAppearance'],e['qqtReceiveRoomPetAppearance']
    pump()
    for seat in range(8): receive(message(seat,1000001+seat,500+seat,25001+seat,7))
    assert len(n.models)==8
    labels['UI.room.player1.uin']=missing
    receive(message(0,1000001,800,25914,7))
    assert n.models[0]==(25001,7)
    labels['UI.room.player1.uin']='1000001'
    c.value+=0.25;pump()
    assert n.models[0]==(25914,7), 'valid model update lost across temporary seat label'
    assert len(n.models)==8 and len(s['sent'])==1
    for seat in range(1,8): assert n.models[seat]==(25001+seat,7)
print('PASS eight_seat_delivery_empty_or_zero_labels_recover_without_extra_hello')

# Only the latest valid FIFO record for a seat survives a delayed label. A
# previous stop or take cannot be applied after its newer replacement.
e,s,labels,n,c,room,load=setup();pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
pump();labels['UI.room.player2.uin']='0'
receive(message(1,1000002,600,25002,7))
receive(message(1,1000002,0,0,0))
receive(message(1,1000002,601,25914,8))
assert len(e['qqtRoomPetAppearancePending'])==1 and 1 not in n.models
labels['UI.room.player2.uin']='1000002';c.value+=0.25;pump()
assert n.models[1]==(25914,8) and n.calls==[(1,25914,8)]
receive(message(1,1000002,0,0,0));assert n.models[1]==(0,0)
receive(message(1,1000002,602,25914,8));assert n.models[1]==(25914,8)
receive(message(1,1000002,603,25914,8));assert n.models[1]==(25914,8)
print('PASS latest_fifo_candidate_stop_take_different_pet_same_visual')

# Native/model loading may fail temporarily. Retry at most every 250 ms and
# expire after five seconds; exact duplicate notices do not renew that lease.
e,s,labels,n,c,room,load=setup();pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
pump();n.accept=0
record=message(0,1000001,600,25914,7)
receive(record);assert len(n.calls)==1
for unused in range(50):pump()
assert len(n.calls)==1
c.value+=0.25;pump();assert len(n.calls)==2
n.accept=1;c.value+=0.25;pump();assert n.models[0]==(25914,7)
n.accept=0;receive(message(0,1000001,601,25002,7))
deadline=e['qqtRoomPetAppearancePending'][0][4]
c.value+=4;receive(message(0,1000001,601,25002,7))
assert e['qqtRoomPetAppearancePending'][0][4]==deadline
c.value=deadline;n.accept=1;pump()
assert not e['qqtRoomPetAppearancePending'] and n.models[0]==(25914,7)
print('PASS native_apply_failure_paced_retry_and_nonrenewable_ttl')

# Unknown/currently different owners never reach native Apply, including after
# expiry and a later reuse of the same seat by that account.
e,s,labels,n,c,room,load=setup();pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
pump();receive(message(0,1999999,600,25914,7))
assert not n.calls and len(e['qqtRoomPetAppearancePending'])==1
c.value+=5;pump();labels['UI.room.player1.uin']='1999999';c.value+=0.25;pump()
assert not n.calls and not e['qqtRoomPetAppearancePending']
for seat in range(8): receive(message(seat,2000001+seat,700+seat,25914,7))
for unused in range(1000):
    for seat in range(8): receive(message(seat,2000001+seat,700+seat,25914,7))
assert len(e['qqtRoomPetAppearancePending'])==8 and not n.calls
for bad in [message(8,1000001,800,25914,7),message(0,0,800,25914,7),
            message(0,1000001,800,25914,7,74),message(0,1000001,0,25914,7),
            'QQT_ROOM_PET_APPEARANCE|2|73|1000001|1|800|25914|7']:
    receive(bad)
assert len(e['qqtRoomPetAppearancePending'])==8 and not n.calls
print('PASS wrong_owner_seat_reuse_invalid_fields_and_eight_slot_bound')

# No successful or failed query is retried indefinitely. New context permits
# another bounded bootstrap; ordinary rendering never creates a query burst.
for allow in (0,1):
    e,s,labels,n,c,room,load=setup();s['allow']=allow
    pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
    pump();receive(message(0,1999999,600,25914,7))
    for unused in range(100):pump()
    assert len(s['sent'])==1
    for unused in range(40):c.value+=1;pump()
    assert len(s['sent'])<=3
    for index in range(1,len(s['sent'])):assert s['sent'][index][0]-s['sent'][index-1][0]>=5
    for row in s['sent']:assert row[1:]==(1,'/qqt room-pet-sync ready 2')
print('PASS bounded_three_bootstraps_at_least_five_seconds_apart')

# Account/room/scene transitions discard candidates before any old record can
# drive a new local view. A stale uiRoom.uin fails closed against GetLocalUin.
e,s,labels,n,c,room,load=setup();pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
pump();labels['UI.room.player1.uin']='0';receive(message(0,1000001,600,25914,7))
s['uin']=1000099;pump();assert not e['qqtRoomPetAppearancePending'] and e['qqtRoomPetAppearanceContext'] is None
e['uin']=1000099;pump();receive(message(0,1000001,600,25914,7))
e['roomID']=74;pump();labels['UI.room.player1.uin']='1000001';c.value+=0.25;pump()
assert not n.calls and not e['qqtRoomPetAppearancePending']
receive(message(0,1000001,600,25914,7,74));assert n.models[0]==(25914,7)
s['screen']='game';pump();assert not e['qqtRoomPetAppearance'] and e['qqtRoomPetAppearanceContext'] is None
s['screen']='room';e['roomID']=73;pump();assert not e['qqtRoomPetAppearance']
print('PASS account_room_scene_and_same_room_id_reentry_isolation')

# Re-exec retains the latest pending view but never nests the mutable-global
# OnDenit wrapper. Once the owner label is ready it can still be applied.
e,s,labels,n,c,room,load=setup();pump=e['qqtPumpRoomPetAppearance'];receive=e['qqtReceiveRoomPetAppearance']
pump();labels['UI.room.player1.uin']='0';receive(message(0,1000001,600,25914,7))
for unused in range(3):load()
assert len(e['qqtRoomPetAppearancePending'])==1
labels['UI.room.player1.uin']='1000001';c.value+=0.25;e['qqtPumpRoomPetAppearance']()
assert n.models[0]==(25914,7)
room.__dict__['OnDenit']();assert s['denit']==1 and not e['qqtRoomPetAppearance'] and not e['qqtRoomPetAppearancePending']
e,s,labels,n,c,room,load=setup();n.ready=0;e['qqtPumpRoomPetAppearance']()
assert not s['sent'] and not n.calls
print('PASS reexec_cleanup_once_pending_preserved_and_unsupported_silent')
print('ROOM_PET_APPEARANCE_RECOVERY_PASS')
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--ui-directory', type=Path, required=True)
    parser.add_argument('--fragment', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    fragment_path = args.fragment or root / 'scripts/feature-ui/room_pet_state_fragment.py'
    fragment = fragment_path.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii')
    assert fragment.isascii()
    assert not args.output.exists(), 'Keep earlier evidence; use a fresh output directory'
    args.output.mkdir(parents=True)
    inputs = [fragment_path, Path(__file__).resolve(), args.python_dll,
              args.ui_directory / 'uiRoom.pyc', root / 'scripts/run-python23.ps1']
    before = {str(p.resolve()):hashlib.sha256(p.read_bytes()).hexdigest() for p in inputs}
    script = ('# coding: ascii\nfragment = (\n'
              + ''.join('    '+repr(line)+'\n' for line in fragment.splitlines(True))
              + ')\nretail_room_file=u'+ascii(str((args.ui_directory/'uiRoom.pyc').resolve()))+'\n'+FIXTURE)
    assert script.isascii()
    vector = args.output / 'fixture.py'
    vector.write_bytes(script.encode('ascii'))
    env = dict(os.environ)
    env['PSModulePath'] = (r'C:\Windows\System32\WindowsPowerShell\v1.0\Modules;'
                           r'C:\Program Files\WindowsPowerShell\Modules')
    command = [r'C:\Windows\SysWOW64\WindowsPowerShell\v1.0\powershell.exe',
               '-NoProfile','-ExecutionPolicy','Bypass','-File',str(root/'scripts/run-python23.ps1'),
               '-PythonDll',str(args.python_dll.resolve()),'-ScriptFile',str(vector.resolve())]
    run = subprocess.run(command,env=env,capture_output=True,text=True,encoding='utf-8',errors='replace')
    out,err=args.output/'stdout.log',args.output/'stderr.log'
    out.write_text(run.stdout,encoding='utf-8');err.write_text(run.stderr,encoding='utf-8')
    drift=[str(p) for p in inputs if before[str(p.resolve())]!=hashlib.sha256(p.read_bytes()).hexdigest()]
    passed=run.returncode==0 and 'ROOM_PET_APPEARANCE_RECOVERY_PASS' in run.stdout and not drift
    report={'status':'PASS' if passed else 'FAIL','command':command,'exit_code':run.returncode,
            'input_sha256':before,'input_drift':drift,'fixture_sha256':hashlib.sha256(vector.read_bytes()).hexdigest(),
            'stdout_sha256':hashlib.sha256(out.read_bytes()).hexdigest(),'stderr_sha256':hashlib.sha256(err.read_bytes()).hexdigest(),
            'retail_python23':True,'actual_retail_seat_getter':True,
            'native_graphics_and_labels_are_controlled':True,'game_started':False,'deployed':False}
    result=args.output/'result.json'
    result.write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
    print(json.dumps({'status':report['status'],'exit_code':run.returncode,
                      'result':str(result),'input_drift':drift}))
    if not passed:print(run.stdout+run.stderr)
    raise SystemExit(0 if passed else 1)


if __name__=='__main__':main()
