"""Exercise the official-site callback in retail Python; opt in to real browsing."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

FIXTURE = r'''
import sys, nt
assert 'nt' in sys.builtin_module_names
assert hasattr(nt, 'startfile')
class Node: pass
UI = Node(); UI.children = Node(); UI.children.menuDlg = Node()
UI.children.menuDlg.children = Node()
UI.children.menuDlg.children.QQTWebBtn = Node()
uiMenuDlg = 'UI.menuDlg'
calls = []; urls = []
def Win_ShowWidget(*args): calls.append(('widget', args))
def ui_msgBox(*args): calls.append(('layout', args))
def Win_ShowMsgBox(*args): calls.append(('message', args))
def open_stub(url): urls.append(url)
def fail_stub(url): raise OSError('no browser association')
'''

CHECKS = r'''
callback = UI.children.menuDlg.children.QQTWebBtn.OnClick
assert callback is qqtOpenOfficialWebsite
assert 'nt' in callback.func_code.co_names
assert 'os' not in callback.func_code.co_names
real_startfile = nt.startfile
try:
    nt.startfile = open_stub
    for scene in ('selRoom', 'room'):
        currentScreen = scene; currentRoom = 42
        assert callback(None) == 1
        assert currentScreen == scene and currentRoom == 42
    assert urls == ['http://forum.hjqqt.com/'] * 2
    assert calls == [('widget', (uiMenuDlg, 0))] * 2
    calls[:] = []
    nt.startfile = fail_stub
    assert callback(None) == 0
    assert [value[0] for value in calls] == ['widget', 'layout', 'message']
    assert 'http://forum.hjqqt.com/' in calls[-1][1][0]
    calls[:] = []
    del nt.startfile
    assert callback(None) == 0
    assert calls[-1][0] == 'message'
finally:
    nt.startfile = real_startfile
print 'PASS: retail Python 2.3 builtin nt, lobby/room callback, launch failure, missing API'
if OPEN_BROWSER:
    calls[:] = []
    assert callback(None) == 1
    assert calls == [('widget', (uiMenuDlg, 0))]
    print 'REAL_BROWSER_LAUNCH_OK: http://forum.hjqqt.com/'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--open-browser', action='store_true',
                        help='Open the official site once through the real callback.')
    args = parser.parse_args()
    spec = importlib.util.spec_from_file_location(
        'website_patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    composition = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(composition)
    fragment = composition.ascii_gbk_source(
        (ROOT / 'scripts/feature-ui/official_website_fragment.py').read_text('utf-8'))
    payload = composition.payload_for(ROOT / 'scripts/feature-ui/uiMain.py').decode('ascii')
    script = (FIXTURE + '\ncompile(%r, "uiMain", "exec")\n' % payload
              + '\nexec %r\n' % fragment
              + '\nOPEN_BROWSER = %r\n' % args.open_browser + CHECKS)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass',
                    '-File', str(ROOT / 'scripts/run-python23.ps1'),
                    '-PythonDll', str(args.client_root.resolve() / 'python23.dll'),
                    '-ScriptFile', str(args.output.resolve())],
                   cwd=args.client_root.resolve(), check=True)


if __name__ == '__main__':
    main()
