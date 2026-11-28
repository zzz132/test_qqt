"""Execute production settings layout/click callbacks, including Python 2.3.

Drawing and widget APIs are test boundaries; this does not claim game rendering.
--git-ref provides the unchanged baseline as a negative control.
"""
import argparse
import ast
import importlib.util
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def read_source(path, ref):
    if ref:
        return subprocess.check_output(['git', '-C', str(ROOT), 'show', ref + ':' + path]).decode('utf-8-sig')
    return (ROOT / path).read_text('utf-8-sig')


def fixture(ref):
    base = read_source('scripts/feature-ui/uiMain.py', ref)
    names = {'QQTPracticeSettings', 'QQTPracticeSettingsToggle', 'QQTPracticeNextStage'}
    classes = '\n'.join(ast.get_source_segment(base, n) for n in ast.parse(base).body
                        if isinstance(n, ast.ClassDef) and n.name in names)
    journal = read_source('scripts/feature-ui/practice_journal_fragment.py', ref).split('# Carry the three new preferences', 1)[0]
    correction = read_source('scripts/feature-ui/practice_bubble_buffer_fragment.py', ref)
    bootstrap = '''
class TDlg: pass
class TLabel: pass
class TButton: pass
class TStatic: pass
class TEdit: pass
class Static: pass
dt_center, dt_vcenter = 1, 4
boxes = []
enable_writes = []
mouse_down = 0
def qqtGlossBox(x, y, w, h, selected): boxes.append((x, y, w, h, selected))
def qqtRoundBox(*args): pass
def sc_drawBar(*args): pass
def qqtBlueColor(*args): return 0
def qqtUpdatePracticeControls(): pass
def Win_SetFocus(*args): pass
def Win_SetText(*args): pass
def Win_ShowWidget(*args): pass
def Win_EnableWidget(*args):
    global mouse_down
    enable_writes.append(args)
    mouse_down = 0
class Native:
    enabled = 0
    available = 1
    practice_active = 1
    accepted = 1
    def practice_status(self): return (self.practice_active, 1, 0, 0, 35, 1)
    def practice_bubble_correction_status(self): return (self.enabled, self.available, 0, 0, 0)
    def practice_bubble_correction_control(self, value):
        if self.accepted: self.enabled = value
        return self.accepted
qqtNativeFeatures = Native()
'''
    checks = '''
def invoke(widget, name, *args):
    callback = getattr(widget, name)
    if hasattr(callback, 'im_func'): callback = callback.im_func
    return callback(*args)
def draw(widget, container = None):
    del boxes[:]
    invoke(widget, 'OnDraw')
    panel, rect = QQTPracticeSettings.rect, widget.rect
    x, y = panel[0] + rect[0], panel[1] + rect[1]
    if container: x, y = x + container.rect[0], y + container.rect[1]
    assert len(boxes) == 1 and boxes[0][:4] == (x, y, rect[2], rect[3]), ('draw/text/hit box mismatch', boxes, rect)
    return boxes[0]
children = QQTPracticeSettings.children
controls = [children.health, children.bubbles, children.peer, children.unlockRegions,
            children.oneCross, children.breakHard, children.bubbleCorrection]
for control in controls: draw(control)
draw(children.latencyBar.children.apply, children.latencyBar)
# Move the parent and resize the actual widget: every callback must follow the
# same rectangles, including nested controls, rather than old absolute pixels.
old_panel = QQTPracticeSettings.rect
QQTPracticeSettings.rect = (560, 256, old_panel[2], old_panel[3])
children.bubbleCorrection.rect = (11, 169, 186, 28)
for control in controls: draw(control)
draw(children.latencyBar.children.apply, children.latencyBar)
QQTPracticeSettings.rect = old_panel
for control in controls[:6]: assert control.textsize == 14, 'two-column font does not fit its button'
correction_bottom = children.bubbleCorrection.rect[1] + children.bubbleCorrection.rect[3]
assert children.peerState.rect[1] >= correction_bottom, 'status overlaps correction button'
assert children.peerState.rect[1] + children.peerState.rect[3] <= old_panel[3], 'status outside panel'
assert children.note.visible == 0, 'obsolete footer overlaps correction row'
qqtUpdatePracticeControls()
assert draw(children.bubbleCorrection)[4] == 0
# Retail EnableWidget cancels mouse-down even when enabled was already true.
# A periodic refresh between press/release must therefore avoid that write.
mouse_down = 1
writes = len(enable_writes)
qqtUpdatePracticeControls()
assert mouse_down and len(enable_writes) == writes, 'periodic refresh cancels correction click'
invoke(children.bubbleCorrection, 'OnClick', None)
assert qqtNativeFeatures.enabled and draw(children.bubbleCorrection)[4] == 1
# A refused native change must retain both its real state and selected draw.
qqtNativeFeatures.accepted = 0
invoke(children.bubbleCorrection, 'OnClick', None)
assert qqtNativeFeatures.enabled and draw(children.bubbleCorrection)[4] == 1
qqtNativeFeatures.accepted = 1
invoke(children.bubbleCorrection, 'OnClick', None)
assert not qqtNativeFeatures.enabled and draw(children.bubbleCorrection)[4] == 0
qqtNativeFeatures.available = 0
qqtUpdatePracticeControls()
assert enable_writes[-1][1] == 0, 'unavailable native control must disable once'
qqtNativeFeatures.practice_active = 0
qqtUpdatePracticeControls()
qqtNativeFeatures.practice_active = 1
qqtNativeFeatures.available = 1
qqtUpdatePracticeControls()
assert enable_writes[-1][1] == 1, 'new scene must refresh enabled state'
print('PASS settings: text/draw/hit rectangles, nested and moved layout, fonts, non-overlapping status, accepted/refused correction clicks')
'''
    return bootstrap + '\n' + classes + '\n' + journal + '\n' + correction + '\n' + checks


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--git-ref')
    parser.add_argument('--python-dll', type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('feature_patch', ROOT/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    source = patch.ascii_gbk_source(fixture(args.git_ref))
    exec(compile(source, '<production-settings-fixture>', 'exec'), {})
    report = dict(python3_passed=True, python23_passed=False, game_started=False,
                  scope='Production layout and callback code; widget/drawing/native control APIs are fixtures.',
                  source_ref=args.git_ref or 'working tree')
    if args.python_dll:
        script = args.output/'settings-python23.py'
        script.write_bytes(('import sys\nassert sys.version_info[:2] == (2, 3)\n' + source).encode('ascii'))
        shell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
        result = subprocess.run([str(shell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                                 '-File', str(ROOT/'scripts/run-python23.ps1'), '-PythonDll',
                                 str(args.python_dll.resolve()), '-ScriptFile', str(script.resolve())], capture_output=True, timeout=60)
        (args.output/'python23.log').write_bytes(result.stdout + result.stderr)
        report['python23_passed'] = result.returncode == 0 and b'PASS settings:' in result.stdout
        if not report['python23_passed']:
            raise RuntimeError((result.stdout + result.stderr).decode('utf-8', 'replace'))
    (args.output/'REVIEW.json').write_text(json.dumps(report, indent=2), 'utf-8')


if __name__ == '__main__':
    main()
