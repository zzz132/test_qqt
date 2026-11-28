"""Exercise old and corrected Return callbacks in retail Python 2.3 only."""
import argparse
import importlib.util
import json
from pathlib import Path
import subprocess


def literal(value):
    return repr(str(value).encode('gbk'))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    args.output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('private_patch', root / 'scripts/patch-private-chat-control-leak.py')
    patcher = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patcher)
    original = args.client_root / 'res/uiRes/uiSelRoom.pyc'
    candidate = args.output / 'uiSelRoom.pyc'
    result = patcher.patch(original, candidate)
    assert result['changed'], 'This regression requires the actual unfixed legacy fixture'
    second = patcher.patch(candidate, args.output / 'uiSelRoom-idempotent.pyc')
    assert not second['changed'] and second['output_sha256'] == result['output_sha256']
    _, before = patcher.load(original)
    _, after = patcher.load(candidate)
    source_before = patcher.callback_source(before)
    source_after = patcher.callback_source(after)
    assert before.replace(source_before, source_after, 1) == after
    tier_original = args.client_root / 'res/uiRes/uiMain.pyc'
    tier_candidate = args.output / 'uiMain.pyc'
    tier_result = patcher.patch(tier_original, tier_candidate)
    assert tier_result['inserted_legacy_destination_reset_calls'] == 0
    _, tier_before = patcher.load(tier_original)
    _, tier_after = patcher.load(tier_candidate)
    def tier_source(payload):
        lines, start, end = patcher.function_lines(payload, 'qqtAdventureTierSend')
        return ''.join(lines[start:end]).encode('ascii')
    old_tier = tier_source(tier_before)
    new_tier = tier_source(tier_after)
    assert patcher.patch_payload(tier_before, 'uiMain.pyc')[0] == tier_after
    shared_lines, shared_start, shared_end = patcher.function_lines(tier_after, 'qqtSendFeatureCommand')
    new_shared = ''.join(shared_lines[shared_start:shared_end]).encode('ascii')
    # Retain the expected input basename for the second idempotence check.
    again = args.output / 'second/uiMain.pyc'
    tier_second = patcher.patch(tier_candidate, again)
    assert not tier_second['changed'] and tier_second['output_sha256'] == tier_result['output_sha256']
    script = '''import marshal
CodeType = type(compile('pass', 'fixture', 'exec'))
FunctionType = type(lambda: None)
def child(parent, name):
    return [c for c in parent.co_consts if type(c) == CodeType and c.co_name == name][0]
'''
    script += 'f=open(%s,"rb");f.read(8);code=marshal.load(f);f.close()\n' % literal(original)
    script += '''qqtOriginalLobbyEnter = FunctionType(child(child(code, 'UI_children_selRoom'), 'OnEnter'), globals())
queries = []
nativeCalls = []
def Win_IsVisible(path): return 0
def doUI(*args): nativeCalls.append(args)
def qqtEnsureAdventureProgress(): return 1
def qqtTryShowWelcomeNotice(): pass
def qqtPetSaleSyncAccount(): pass
def qqtAdventureStateEnter(): queries.append('sync')
'''
    script += 'exec %s\n' % repr(source_before)[1:]
    script += '''for index in range(50): qqtWelcomeLobbyEnter()
assert queries == ['sync'] * 50
assert nativeCalls == [('UI.selRoom.chatArea.sendBtn', 'OnClick')] * 50
queries[:] = []
nativeCalls[:] = []
'''
    script += 'exec %s\n' % repr(source_after)[1:]
    script += '''for index in range(50): qqtWelcomeLobbyEnter()
assert queries == []
assert nativeCalls == [('UI.selRoom.chatArea.sendBtn', 'OnClick')] * 50
selectors = [0, 0]
routed = []
screen = 'selRoom'
def Win_GetCurScreen(): return screen
def qqtAdventureNoticeReady(): return 1
def SetWisperPlayer(account, nickname): selectors[0] = account
def record(kind, command):
    destination = 'server'
    if selectors[0] or selectors[1]: destination = 'peer'
    routed.append((destination, kind, command))
def SectionChat(kind, command):
    if command == '/kinchat off': selectors[1] = 0
    else: record('lobby', command)
def RoomChat(kind, command): record('room', command)
'''
    script += 'exec %s\n' % repr(old_tier)[1:]
    script += '''for screen in ('selRoom', 'room'):
    for whisper, family in ((99, 0), (0, 1), (99, 1)):
        selectors[:] = [whisper, family]
        routed[:] = []
        assert qqtAdventureTierSend('status') == 1
        assert routed[0][0] == 'peer'
'''
    script += '''import sys
feature = type(sys)('qqtfeatures')
def safe_send(inRoom, command):
    kind = 'lobby'
    if inRoom: kind = 'room'
    routed.append(('server', kind, command))
    return 1
feature.feature_command_preserve_chat = safe_send
sys.modules['qqtfeatures'] = feature
def forbidden(*args): raise AssertionError('control reset visible chat or used human chat')
SetWisperPlayer = forbidden
SectionChat = forbidden
RoomChat = forbidden
'''
    script += 'exec %s\n' % repr(new_shared)[1:]
    script += 'exec %s\n' % repr(new_tier)[1:]
    script += '''for screen in ('selRoom', 'room'):
    for whisper, family in ((99, 0), (0, 1), (99, 1)):
        selectors[:] = [whisper, family]
        routed[:] = []
        assert qqtAdventureTierSend('status') == 1
        assert selectors == [whisper, family]
        kind = 'lobby'
        if screen == 'room': kind = 'room'
        assert routed == [('server', kind, '/qqt pve-tier sync')]
print 'private_control_python23_passed: legacy 50 extra requests; corrected zero; native sends preserved'
'''
    harness = args.output / 'private-controls-python23.py'
    harness.write_bytes(script.encode('ascii'))
    command = [str(Path('C:/Windows/SysWOW64/WindowsPowerShell/v1.0/powershell.exe')),
               '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(root / 'scripts/run-python23.ps1'),
               '-PythonDll', str(args.client_root / 'python23.dll'), '-ScriptFile', str(harness)]
    run = subprocess.run(command, capture_output=True, text=True, errors='replace', timeout=60)
    (args.output / 'python23.log').write_text(run.stdout + run.stderr, encoding='utf-8')
    passed = run.returncode == 0 and 'private_control_python23_passed' in run.stdout
    report = dict(passed=passed, patch=result, idempotent=second,
                  tier_sender_patch=tier_result, tier_sender_idempotent=tier_second,
                  private_and_family_route_cases=6 if passed else None,
                  process_exit_code=run.returncode, retail_python23=str(args.client_root / 'python23.dll'),
                  old_extra_queries=50 if passed else None, new_extra_queries=0 if passed else None,
                  original_chat_callbacks=50 if passed else None,
                  unrelated_payload_preserved=True, full_game_launched=False)
    (args.output / 'result.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    if not passed:
        raise RuntimeError('Retail Python 2.3 regression failed; see python23.log')
    print('PASS: actual retail callbacks preserve chat; old extra reads removed; patch idempotent')


if __name__ == '__main__':
    main()
