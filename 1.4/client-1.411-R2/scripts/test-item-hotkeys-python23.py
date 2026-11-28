#!/usr/bin/env python3
"""Exercise four extra-key switches with retail settings callbacks in original Python 2.3.

Only the fragment and original settings classes run; native UI/config APIs are
recording doubles. This never loads a renderer, sends keys, or runs the game.
"""
import argparse
import os
from pathlib import Path
import subprocess

CHECKS = r'''
import marshal
def code_path(code, path):
    for name in path.split('/'):
        matches = [c for c in code.co_consts if type(c) == type(code) and c.co_name == name]
        assert len(matches) == 1, (name, len(matches))
        code = matches[0]
    return code
def retail_class(path):
    # Preserve retail old-style class/method descriptor semantics.
    body = type(lambda:None)(code_path(retail_code, path), globals())
    return type(TStatic)(path.split('/')[-1], (), body())
class TStatic: pass
class TButton: pass
class TKeyEdit: pass
class TStdCheck: pass
class TRadio: pass
dt_center, dt_vcenter = 1, 2
uiSetupDlg, uin, soundLeave = 'UI.setupDlg', 101, 'leave'
values, checks, messages, calls, draws = {}, {}, [], [], []
def Win_GetValue(path): return values[path]
def Win_SetValue(path, value): values[path] = value
def Win_IsChecked(path): return checks.get(path, 0)
def Win_SetCheck(path, value): checks[path] = value
def Win_GetX(path): return 199
def Win_GetY(path): return 66
def qqtBlueColor(*rgb): return rgb
def sc_drawBar(*args): draws.append(args)
def Win_ShowWidget(*args): calls.append(('show', args))
def PlaySound(*args): calls.append(('sound', args))
def ui_msgBox(*args): calls.append(('msg', args))
def Win_ShowMsgBox(*args): messages.append(args)
def LoadShopKeyboardLayout(): calls.append(('shop',))
class Device:
    def restore(this): calls.append(('device_restore',))
    def save(this): calls.append(('device_save',))
class UI:
    class children: pass
UI.children.setupDlg = retail_class('UI/children/setupDlg')
keyLayout, KeyLayout = retail_class('keyLayout'), retail_class('KeyLayout')
attributes = ('moveUp','moveDown','moveLeft','moveRight','putBomb','switchItem',
              'smartUseItem','chat','customChat','useItem0','useItem1','useItem2',
              'useItem3','useItem4','useItem5','useItem6','shop0','shop1','shop2',
              'shop3','shop4','shop5','shop6','system')
fields = ('up','down','left','right') + attributes[4:]
defaults = dict(zip(attributes, (38,40,37,39,32,9,17,13,13,49,50,51,52,
                                 53,54,55,56,57,48,109,73,79,80,123)))
saved = {101: defaults.copy(), 202: defaults.copy()}
def sc_keyLayout_restore(account):
    calls.append(('restore', account))
    for name, value in saved[account].items(): setattr(keyLayout, name, value)
def sc_keyLayout_save(account):
    saved[account] = dict([(name, getattr(keyLayout, name)) for name in attributes])
    calls.append(('save', account))
def doUI(path, event):
    button = getattr(UI.children.setupDlg.children, path.split('.')[-1])
    return getattr(button, event).im_func(path)
f = open(patched_path, 'rb'); f.read(8); packed = marshal.load(f); f.close()
sources = [c for c in packed.co_consts if isinstance(c, str) and
           '# QQT_ITEM_HOTKEY_PRESET_V1_BEGIN' in c]
assert len(sources) == 1
fragment = sources[0]
fragment = fragment[fragment.index('# QQT_ITEM_HOTKEY_PRESET_V1_BEGIN'):
                    fragment.index('# QQT_ITEM_HOTKEY_PRESET_V1_END')]
class Backend:
    mask, ready, writeOK = 0, 1, 1
    def item_keys_disabled(this): return this.mask
    def item_keys_ready(this): return this.ready
    def item_keys_disable(this, mask):
        if not this.ready or not this.writeOK: return 0
        this.mask = mask
        calls.append(('item_mask', mask))
        return 1
qqtNativeFeatures = Backend()
original_save = KeyLayout.save.im_func
exec fragment
widgets = [getattr(UI.children.setupDlg.children, 'qqtDisable' + name)
           for name in ('Z','X','C','Ctrl')]
assert [w.caption for w in widgets] == ['Z','X','C','Ctrl']
for widget in widgets:
    assert widget.rect[0] + widget.rect[2] <= 402
    assert widget.rect[1] + widget.rect[3] < 360
KeyLayout().restore()
baseline = values.copy()
assert not [p for p in qqtItemKeyPaths if not checks[p]], 'Enabled extra keys must start checked'
for mask in range(16):
    for index in range(4):
        checks[qqtItemKeyPaths[index]] = not bool(mask & (1 << index))
        widgets[index].OnClick.im_func(None)
    assert values == baseline and saved[101] == defaults
    UI.children.setupDlg.children.modifyBtn.OnClick.im_func(None)
    assert qqtNativeFeatures.mask == mask
    assert saved[101] == defaults and values == baseline
    KeyLayout().restore()
    assert [bool(checks[p]) for p in qqtItemKeyPaths] == [not bool(mask & (1 << i)) for i in range(4)]
checks[qqtItemKeyPaths[0]] = 1
UI.children.setupDlg.children.crossBtn.OnClick.im_func(None)
assert qqtNativeFeatures.mask == 15 and not checks[qqtItemKeyPaths[0]]
checks[qqtItemKeyPaths[1]] = 1
UI.children.setupDlg.OnEscape.im_func()
assert qqtNativeFeatures.mask == 15 and not checks[qqtItemKeyPaths[1]]
checks[qqtItemKeyPaths[2]] = 1
UI.children.setupDlg.OnEnter.im_func()
assert qqtNativeFeatures.mask == 11
assert ('shop',) in calls and ('device_save',) in calls
# Explicitly selected movement, intelligent use and all item bindings survive.
values[uiSetupDlg+'.left'] = 90
values[uiSetupDlg+'.smartUseItem'] = 16
custom = values.copy()
checks[qqtItemKeyPaths[3]] = 1
KeyLayout().save(); KeyLayout().restore()
assert values == custom and saved[101]['smartUseItem'] == 16
assert saved[101]['useItem0'] == 49 and saved[101]['useItem3'] == 52
# Local installation preference is independent of native per-account layout.
uin = 202; KeyLayout().restore()
assert saved[202] == defaults and qqtNativeFeatures.mask == 3
uin = 101; KeyLayout().restore(); assert values == custom
qqtNativeFeatures.writeOK = 0
checks[qqtItemKeyPaths[0]] = 1
KeyLayout().save()
assert qqtNativeFeatures.mask == 3 and not checks[qqtItemKeyPaths[0]]
assert messages[-1][-1] == -31
execStr = "raise AssertionError('unexpected stale dialog action')"
callback = type(lambda:None)(code_path(retail_code, 'ui_OnMsgBoxResult'), globals())
callback(messages[-1][-1], 1)
qqtNativeFeatures.writeOK = 1
qqtNativeFeatures.ready = 0
checks[qqtItemKeyPaths[1]] = 1
widgets[1].OnClick.im_func(None)
assert not checks[qqtItemKeyPaths[1]]
qqtNativeFeatures.ready = 1
before_restores = len([c for c in calls if c[0] == 'restore'])
before_saves = len([c for c in calls if c[0] == 'save'])
exec fragment
KeyLayout().restore(); KeyLayout().save()
assert len([c for c in calls if c[0] == 'restore']) == before_restores + 1
assert len([c for c in calls if c[0] == 'save']) == before_saves + 1
assert KeyLayout.qqtItemKeyOriginalSave.im_func is original_save
import sys
fallback = qqtNativeFeatures
sys.modules['qqtitemkeys'] = fallback
qqtNativeFeatures = None
exec fragment
assert qqtItemKeyBackend is fallback
KeyLayout().restore(); assert values == custom
del sys.modules['qqtitemkeys']
exec fragment
assert qqtItemKeyBackend is None
KeyLayout().restore(); assert values == custom
checks[qqtItemKeyPaths[0]] = 0
widgets[0].OnClick.im_func(None)
assert checks[qqtItemKeyPaths[0]]
for index in range(4):
    draws[:] = []
    checks[qqtItemKeyPaths[index]] = 0
    widgets[index].OnDraw.im_func()
    empty = list(draws)
    assert len(empty) >= 2, 'Unchecked controls still need a visible square'
    assert empty[0][2:4] == (15, 15)
    assert empty[1][2:4] == (13, 13)
    checks[qqtItemKeyPaths[index]] = 1
    draws[:] = []
    widgets[index].OnDraw.im_func()
    assert draws[:len(empty)] == empty and len(draws) > len(empty), 'Checked controls must add a tick'
    for x, y, width, height, color in draws:
        assert 199 <= x < x + width <= 199 + 402
        assert 66 + 329 <= y < y + height < 66 + 360
    assert widgets[index].textsize == 12 and widgets[index].bkimage == ''
print 'PASS: four independent extra-key switches, all 16 masks, unchanged numeric/custom bindings, native Confirm/Enter/Cancel/Escape/cross, persistence, save failures, repeat installation and legacy addon fallback'

'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ui-main', type=Path, required=True)
    parser.add_argument('--patched-ui-main', type=Path, required=True)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    literal = lambda path: 'u' + ascii(str(path.resolve()))
    script = 'import marshal\nf=open(%s,"rb");f.read(8);retail_code=marshal.load(f);f.close()\n' % literal(args.ui_main)
    script += 'patched_path = %s\n' % literal(args.patched_ui_main)
    script += CHECKS
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    root = Path(__file__).resolve().parents[1]
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.python_dll.resolve()),
                    '-ScriptFile', str(args.output.resolve())], check=True)


if __name__ == '__main__':
    main()
