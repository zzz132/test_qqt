"""Exercise the damage transport with the installed UI clock, including Python 2.3.

The native module and server are explicit boundaries; no game is started.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess


FIXTURE = r'''
try: long
except NameError: long = int
calls = []
scene = ['game']
account = [1000001]
active = [(1, 41, 1601, 12, 1, 1, 1, 0, 0, 0, 0, 0)]
command = ['/qqt pve-damage ready 1']
abort_count = [0]
poll_count = [0]
allow = [1]
original_ticks = []
def old_tick(elapsed):
    original_ticks.append(elapsed)
    return 73
def send(room, text, uin):
    calls.append((room, text, uin))
    return allow[0]
class Native:
    def adventure_damage_status(self): return active[0]
    def adventure_damage_poll(self):
        poll_count[0] += 1
        return command[0]
    def adventure_damage_abort(self):
        abort_count[0] += 1
        return 1
native = Native()
env = {'__builtins__':__builtins__, 'long':long,
       'qqtAdventureStateTick':old_tick, 'qqtNativeFeatures':native,
       'GetLocalUin':lambda:account[0], 'Win_GetCurScreen':lambda:scene[0],
       'qqtSendFeatureCommand':send}
eval(compile(fragment, 'adventure_damage_fragment.py', 'exec'), env)
pump = env['qqtAdventureDamagePump']
tick = env['qqtAdventureStateTick']

# The installed watcher delegates to the existing clock, which must still run.
class TStatic: pass
class UI:
    class children: pass
watcher_env = {'__builtins__':__builtins__, 'TStatic':TStatic, 'UI':UI,
               'sc_getDeltaTick':lambda:25,
               'qqtAdventureStateTick':tick,
               'qqtPracticeRoleWatch':lambda:None,
               'qqtPracticeDriveTransition':lambda:None,
               'qqtUpdatePracticeControls':lambda:None}
eval(compile(watcher_source, 'installed-practice-watcher', 'exec'), watcher_env)
watcher_env['QQTPracticeWatcher'].__dict__['OnDraw']()
assert calls == []
watcher_env['QQTPracticeWatcher'].__dict__['OnDraw']()
assert calls == [(1, '/qqt pve-damage ready 1', 1000001)]
assert original_ticks == [50]
assert tick(1) == 73 and original_ticks[-1] == 1
assert abort_count == [0]

# The native queue owns retry pacing; this transport sends at most one request
# after a long UI pause, without a catch-up burst or local acknowledgement.
before = len(calls)
command[0] = ''
tick(1000000)
assert len(calls) == before
command[0] = '/qqt pve-damage H|' + 'a'*32 + '|1|0|1|0101'
tick(1000000)
assert len(calls) == before+1
allow[0] = 0
tick(50)
assert len(calls) == before+2 and abort_count == [0]
allow[0] = 1

# Re-executing uiMain must preserve the original callback and live audit. A
# wrapper that saves another wrapper in a shared global recurses on reload.
previous_ticks, previous_polls = len(original_ticks), poll_count[0]
eval(compile(fragment, 'adventure_damage_fragment-reload.py', 'exec'), env)
tick = env['qqtAdventureStateTick']
assert tick(50) == 73
assert len(original_ticks) == previous_ticks+1
assert poll_count[0] == previous_polls+1 and abort_count == [0]
assert env['qqtAdventureDamageAccount'] == 1000001

# A sealed old stage drains in room/lobby despite not being ready-eligible.
active[0] = (1, 0, 0, 0, 0, 0, 0, 0, 3, 0, 1, 1)
scene[0] = 'room'
command[0] = '/qqt pve-damage Z|'+'a'*32+'|3|0|0'
tick(50)
assert calls[-1] == (1, command[0], 1000001)
scene[0] = 'selRoom'
tick(50)
assert calls[-1] == (0, command[0], 1000001)
assert abort_count == [0]

# Poll never sends a game-ready request in lobby, offline practice, PvP, or as
# a peer. A closing queue takes priority over the separate lobby declaration.
command[0] = '/qqt pve-damage ready 1'
before = len(calls)
for s, value in [('selRoom',(1,41,1601,12,1,1,1,0,0,0,1,0)),
                 ('game',(1,41,1601,12,0,1,1,0,0,0,0,0)),
                 ('game',(1,41,801,3,1,1,1,0,0,0,0,0)),
                 ('game',(1,41,1601,12,1,0,1,0,0,0,0,0))]:
    scene[0], active[0] = s, value
    tick(50)
assert len(calls) == before

# Before a new game, declare connection capability once per lobby/room entry.
# A schema-0 native cannot declare it; a failed send retries after five seconds
# of UI time. The server, not this declaration, chooses the A scope.
active[0] = (0,0,0,0,0,0,0,0,0,0,0,0)
scene[0] = 'selRoom'
tick(50)
assert len(calls) == before
active[0] = (1,0,0,0,0,0,0,0,0,0,0,0)
allow[0] = 0
tick(50)
assert calls[-1] == (0, '/qqt pve-damage ready 1', 1000001)
allow[0] = 1
tick(50)
failed_attempts = len(calls)
for i in range(18): tick(250)
assert len(calls) == failed_attempts
tick(250)
assert len(calls) == failed_attempts
tick(250)
assert len(calls) == failed_attempts+1
registered = len(calls)
tick(50)
tick(1000000)
assert len(calls) == registered
scene[0] = 'room'
tick(50)
assert len(calls) == registered+1
assert calls[-1] == (1, '/qqt pve-damage ready 1', 1000001)
tick(50)
assert len(calls) == registered+1
scene[0] = 'game'
tick(50)
scene[0] = 'room'
tick(50)
assert len(calls) == registered+2
before = len(calls)

# Malformed capability/transport outputs cannot become player chat commands.
active[0] = (1,41,1601,12,1,1,1,1,1,0,1,0)
for value in [(), (2,41,1601,12,1,1,1,0,0,0,0,0),
              (1,41,1601,12,1,1,1,0,0,0,0,-1),
              (1,41,1601,12,1,1,1,0,0,0,0,'x')]:
    active[0] = value
    tick(50)
assert len(calls) == before
active[0] = (1,41,1601,12,1,1,1,1,1,0,1,0)
for value in ['/qqt pve-damage H|x\n', '/qqt pve-damage H|'+'x'*500,
              '/qqt events cancel', '/qqt pve-damage configure x',
              '/qqt pve-damage H|'+chr(233), None]:
    command[0] = value
    tick(50)
assert len(calls) == before

# A disconnect/login can retain the same numeric UIN. Explicit connection-exit
# screens abort once, while ordinary room/lobby transitions above never do.
command[0] = '/qqt pve-damage H|'+'a'*32+'|1|0|1|0101'
previous_polls = poll_count[0]
scene[0] = 'login'
tick(50)
tick(50)
scene[0] = 'logo'
tick(50)
scene[0] = 'selSect'
tick(50)
assert abort_count == [1] and poll_count[0] == previous_polls
active[0] = (1,0,0,0,0,0,0,0,0,0,0,0)
scene[0] = 'selRoom'
tick(50)
assert calls[-1] == (0, '/qqt pve-damage ready 1', 1000001)
assert poll_count[0] == previous_polls
before = len(calls)

# Logout or account replacement aborts once, before any new-account poll.
command[0] = '/qqt pve-damage H|'+'a'*32+'|1|0|1|0101'
account[0] = 0
previous_polls = poll_count[0]
tick(50)
tick(50)
assert abort_count == [2] and poll_count[0] == previous_polls
account[0] = 1000002
tick(50)
assert abort_count == [3] and poll_count[0] == previous_polls
active[0] = (0,0,0,0,0,0,0,0,0,0,0,0)
tick(50)
assert len(calls) == before

# V2 is explicitly negotiated. Legacy schema 1 still declares ready 1;
# neither version can silently reinterpret the other's target evidence.
scene[0] = 'room'
active[0] = (2,41,1601,12,1,1,1,0,0,0,0,0)
env['qqtAdventureDamageRegistration'] = None
env['qqtAdventureDamageRegistrationRetry'] = 0
tick(50)
assert calls[-1] == (1, '/qqt pve-damage ready 2', 1000002)
scene[0] = 'game'
command[0] = '/qqt pve-damage ready 2'
tick(50)
assert calls[-1] == (1, '/qqt pve-damage ready 2', 1000002)
before = len(calls)
active[0] = (0,0,0,0,0,0,0,0,0,0,0,0)

# Missing old native capability stays silent and the original clock survives.
env['qqtNativeFeatures'] = object()
assert tick(50) == 73 and len(calls) == before
env['qqtNativeFeatures'] = native
def broken_status(): raise RuntimeError('unavailable')
native.adventure_damage_status = broken_status
assert tick(50) == 73 and len(calls) == before
print('ADVENTURE_DAMAGE_UI_BOUNDARIES_PASS')
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--formal-input-scripts', type=Path, required=True)
    parser.add_argument('--python-dll', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    fragment_path = root / 'scripts/feature-ui/adventure_damage_fragment.py'
    # The release payload replaces the source cookie before embedding. Match
    # those actual bytes; do not let a quoted cookie in the first outer line
    # change Python 2.3's outer-script encoding detection.
    fragment = fragment_path.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii')
    assert fragment.isascii()
    base = args.formal_input_scripts / 'feature-ui/uiMain.py'
    text = base.read_text(encoding='utf-8')
    start = text.index('class QQTPracticeWatcher(TStatic):')
    stop = text.index('\nUI.children.qqtPracticeWatcher = QQTPracticeWatcher', start)
    watcher = text[start:stop] + '\nUI.children.qqtPracticeWatcher = QQTPracticeWatcher\n'
    def literal_lines(name, source):
        return name + ' = (\n' + ''.join('    ' + repr(line) + '\n' for line in source.splitlines(True)) + ')\n'
    script = ('# coding: ascii\n# Embedded transport fixture.\n'
              + literal_lines('fragment', fragment)
              + literal_lines('watcher_source', watcher) + FIXTURE)
    assert script.isascii()
    assert not args.output.exists(), 'Use a fresh output directory'
    args.output.mkdir(parents=True)
    generated = args.output / 'ui-fixture.py'
    # PyRun_SimpleString receives bytes directly and does not perform the file
    # reader's universal-newline conversion in the retail 2.3 interpreter.
    generated.write_bytes(script.encode('ascii'))
    exec(compile(script, str(generated), 'exec'), {})
    run = None
    if args.python_dll is not None:
        env = dict(os.environ)
        env['PSModulePath'] = (r'C:\Windows\System32\WindowsPowerShell\v1.0\Modules;'
                               r'C:\Program Files\WindowsPowerShell\Modules')
        command = [r'C:\Windows\SysWOW64\WindowsPowerShell\v1.0\powershell.exe',
                   '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(root/'scripts/run-python23.ps1'),
                   '-PythonDll', str(args.python_dll.resolve()), '-ScriptFile', str(generated.resolve())]
        run = subprocess.run(command, text=True, encoding='utf-8', errors='replace', capture_output=True, env=env)
        (args.output/'python23.stdout.log').write_text(run.stdout, encoding='utf-8')
        (args.output/'python23.stderr.log').write_text(run.stderr, encoding='utf-8')
        assert run.returncode == 0, run.stdout + run.stderr
        assert 'ADVENTURE_DAMAGE_UI_BOUNDARIES_PASS' in run.stdout
    report = {'status':'PASS', 'modern_fixture':True,
              'python23_fixture':run is not None and run.returncode == 0,
              'fragment_sha256':hashlib.sha256(fragment_path.read_bytes()).hexdigest(),
              'formal_watcher_source_sha256':hashlib.sha256(base.read_bytes()).hexdigest(),
              'original_ui_clock_preserved':True, 'account_change_aborts_before_poll':True,
              'closing_stage_drains_without_ready':True, 'no_public_chat_arm_path':True,
              'pre_begin_declaration_is_not_arm':True, 'schema_zero_cannot_declare':True,
              'same_namespace_reexec_preserves_clock_and_scope':True,
              'same_account_reconnect_aborts_once_before_new_poll':True,
              'game_started':False, 'native_and_server_are_fixture_boundaries':True}
    (args.output/'result.json').write_text(json.dumps(report, indent=2)+'\n', encoding='utf-8')
    print(json.dumps(report))


if __name__ == '__main__':
    main()
