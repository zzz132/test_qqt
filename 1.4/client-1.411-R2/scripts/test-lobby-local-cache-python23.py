"""Verify lobby tier caching with the retail Return handler in Python 2.3."""
import argparse
import ast
import json
from pathlib import Path
import subprocess


def literal(value):
    return repr(str(value).encode('gbk'))[1:]


def functions(path, names):
    source = path.read_text(encoding='utf-8')
    lines = source.splitlines(True)
    selected = [node for node in ast.parse(source).body
                if isinstance(node, ast.FunctionDef) and node.name in names]
    if {node.name for node in selected} != set(names):
        raise RuntimeError('required production callback is missing')
    return ''.join(''.join(lines[node.lineno-1:node.end_lineno])+'\n' for node in selected)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    args.output.mkdir(parents=True, exist_ok=True)
    native_module = args.client_root/'res/uiRes/uiSelRoom.pyc'
    interpreter = args.client_root/'python23.dll'
    if not native_module.is_file() or not interpreter.is_file():
        raise RuntimeError('requires an existing client with native UI bytecode and Python 2.3')
    script = '''import marshal
CodeType = type(compile('pass', 'test', 'exec'))
FunctionType = type(lambda: None)
def child(parent, name):
    return [c for c in parent.co_consts if type(c) == CodeType and c.co_name == name][0]
'''
    script += 'f=open(%s,"rb");f.read(8);code=marshal.load(f);f.close()\n' % literal(native_module)
    script += '''qqtOriginalLobbyEnter = FunctionType(child(child(code, 'UI_children_selRoom'), 'OnEnter'), globals())
requests = []
nativeCalls = []
initializations = []
def doUI(*args): nativeCalls.append(args)
def Win_IsVisible(path): return 0
def Win_ShowWidget(*args): pass
def qqtOriginalLobbyInit(): initializations.append('init')
def qqtPetSaleSyncAccount(): pass
def qqtEnsureAdventureProgress(): return 1
def qqtTryShowWelcomeNotice(): pass
def qqtAdventureNoticeReady(): return 1
def Win_GetCurScreen(): return 'selRoom'
def SectionChat(*args): requests.append(args)
def RoomChat(*args): raise AssertionError('lobby request incorrectly used room chat')
def qqtSendFeatureCommand(inRoom, command):
    assert inRoom == 0
    requests.append((0, command))
    return 1
uiTaskSelDlg = 'UI.selRoom.taskSelDlg'
qqtAdventureTierPending = 0
'''
    tier = functions(root/'scripts/feature-ui/adventure_tier_fragment.py',
                     ('qqtAdventureTierSend', 'qqtAdventureTierStartQuery', 'qqtAdventureStateEnter'))
    lobby = functions(root/'scripts/feature-ui/uiSelRoom.py',
                      ('qqtPracticeLobbyInit', 'qqtWelcomeLobbyEnter'))
    script += 'exec %s\nexec %s\n' % (literal(tier), literal(lobby))
    script += '''qqtPracticeLobbyInit()
assert initializations == ['init']
assert requests == [(0, '/qqt pve-tier sync')]
# A server reply has arrived. Subsequent Return keys must not cause new reads.
qqtAdventureTierPending = 0
for index in range(50): qqtWelcomeLobbyEnter()
assert nativeCalls == [('UI.selRoom.chatArea.sendBtn', 'OnClick')]*50
assert requests == [(0, '/qqt pve-tier sync')]
# Fresh lobby initialization and explicit profile reads still ask the server.
qqtPracticeLobbyInit()
assert len(requests) == 2 and requests[-1] == (0, '/qqt pve-tier sync')
qqtPracticeLobbyInit()
assert len(requests) == 2
qqtAdventureTierPending = 0
qqtAdventureTierStartQuery()
assert len(requests) == 3
assert qqtAdventureTierAttempts == 1 and qqtAdventureTierWaitMs == 0
print 'lobby_local_cache_python23_passed: 50 native Return keys, zero extra tier reads'
'''
    script_path = args.output/'lobby-local-cache-python23.py'
    # PyRun_SimpleString in the retail interpreter requires LF, even on Windows.
    script_path.write_bytes(script.encode('ascii'))
    powershell = Path('C:/Windows/SysWOW64/WindowsPowerShell/v1.0/powershell.exe')
    command = [str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass',
               '-File', str(root/'scripts/run-python23.ps1'), '-PythonDll', str(interpreter),
               '-ScriptFile', str(script_path)]
    result = subprocess.run(command, capture_output=True, text=True, errors='replace', timeout=60)
    (args.output/'python23.log').write_text(result.stdout+result.stderr, encoding='utf-8')
    passed = result.returncode == 0 and 'lobby_local_cache_python23_passed' in result.stdout
    (args.output/'python23-report.json').write_text(json.dumps({
        'passed': passed, 'interpreter': str(interpreter), 'retail_module': str(native_module),
        'native_return_keys': 50, 'extra_tier_queries': 0 if passed else None,
        'fresh_entry_and_explicit_reads_verified': passed,
        'full_ui_visual_acceptance': False,
    }, indent=2)+'\n', encoding='utf-8')
    if not passed:
        raise RuntimeError('Python 2.3 validation failed; see '+str(args.output/'python23.log'))
    print('PASS: 50 native Return-key callbacks retain local tier cache; explicit sync preserved')


if __name__ == '__main__':
    main()
