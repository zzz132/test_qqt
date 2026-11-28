# coding: ascii
# Run with the installed client's Python 2.3 runtime in this task directory.
import marshal

def copy_code(code, constants, names):
    return type(code)(code.co_argcount, code.co_nlocals, code.co_stacksize,
                      code.co_flags, code.co_code, constants, names,
                      code.co_varnames, code.co_filename, code.co_name,
                      code.co_firstlineno, code.co_lnotab,
                      code.co_freevars, code.co_cellvars)

def update_logout_click(code, edits):
    constants = []
    for item in code.co_consts:
        if type(item) == type(code):
            item = update_logout_click(item, edits)
        constants.append(item)
    names = list(code.co_names)
    if 'LogoutSection' in names:
        assert code.co_name == 'OnClick' and names.count('LogoutSection') == 1
        names[names.index('LogoutSection')] = 'qqtDisconnectExplicitLogout'
        edits.append(code.co_name)
    return copy_code(code, tuple(constants), tuple(names))

late_logout = '''
def qqtDisconnectExplicitLogout(*args):
    native = globals().get('qqtNativeFeatures')
    cancel = native and getattr(native, 'disconnect_cancel', None)
    if cancel:
        cancel()
    return LogoutSection(*args)
'''

sources = [('uiMain', 'ui-main-delta.py'), ('uiSelRoom', 'ui-lobby-delta.py'),
           ('uiSelSect', 'ui-section-delta.py')]
for name, source in sources:
    raw = open('base/' + name + '.pyc', 'rb').read()
    original = marshal.loads(raw[8:])
    code = original
    marker = code.co_consts[-1]
    assert type(marker) == type('') and marker.startswith('# coding: ascii')
    delta = open('../disconnect-client/' + source, 'rb').read().replace('\r\n', '\n')
    if name == 'uiSelSect':
        assert 'def qqtInstallSectionLogin(' in marker and 'qqtSectionLoginV3' in marker
        assert 'LogoutSection(account)' not in [line.strip() for line in marker.splitlines()]
    if name != 'uiMain':
        edits = []
        code = update_logout_click(code, edits)
        assert edits == ['OnClick']
        assert delta.count('qqtDisconnectOriginalLogout =') == 1
        delta = delta.split('qqtDisconnectOriginalLogout =')[0] + late_logout
    escaped = []
    for ch in delta:
        if ord(ch) > 127: escaped.append('\\x%02x' % ord(ch))
        else: escaped.append(ch)
    source_text = marker + '\n' + ''.join(escaped)
    compile(source_text, code.co_filename, 'exec')
    rebuilt = copy_code(code, code.co_consts[:-1] + (source_text,), code.co_names)
    output = raw[:8] + marshal.dumps(rebuilt)
    open(name + '.pyc', 'wb').write(output)
    check = marshal.loads(output[8:])
    assert check.co_names == original.co_names and check.co_code == original.co_code
    assert len(check.co_consts) == len(original.co_consts)
    assert check.co_consts[-1].startswith(original.co_consts[-1] + '\n')
    print name, len(output)

state = {}
exec late_logout in state
calls = []
class Native:
    def disconnect_cancel(self): calls.append('cancel')
def native_logout(*args):
    calls.append(args)
    return 88
state['qqtNativeFeatures'] = Native()
state['LogoutSection'] = native_logout
assert state['qqtDisconnectExplicitLogout'](11, 22) == 88
assert calls == ['cancel', (11, 22)]
print 'PASS formal payload retained, old login guard retained, delayed logout with original result'
