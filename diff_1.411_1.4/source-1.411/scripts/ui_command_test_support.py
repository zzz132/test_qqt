"""Load the production command sender with a namespace-local native ABI double.

Feature controls use the native command export without invoking human chat
bindings or changing the retained whisper/family selection.
The local importer avoids leaking a fake native module into another test.
"""
import builtins
import ast
import re
from pathlib import Path
from types import SimpleNamespace


def install_feature_command_sender(namespace, send):
    native = SimpleNamespace(feature_command=send)
    scoped_builtins = SimpleNamespace(**vars(builtins))
    original_import = builtins.__import__

    def scoped_import(name, globals=None, locals=None, fromlist=(), level=0):
        if name == 'qqtfeatures':
            return native
        if name in ('__builtin__', 'builtins'):
            return scoped_builtins
        return original_import(name, globals, locals, fromlist, level)

    namespace['__builtins__'] = dict(vars(builtins), __import__=scoped_import)
    path = Path(__file__).with_name('feature-ui') / 'feature_commands_fragment.py'
    exec(compile(path.read_text(encoding='utf-8'), str(path), 'exec'), namespace)
    return native


def compile_payload_for_python3(payload, filename):
    """Check all syntax, including literal fragments generated as Python 2 exec.

Only the spelling of a literal exec statement is wrapped for Python 3. Its
literal bytes are preserved and its contents are also syntax checked. The
retail Python 2.3 gate separately compiles the unmodified complete payload.
"""
    if isinstance(payload, bytes):
        payload = payload.decode('ascii')
    lines = []
    for line in payload.splitlines():
        match = re.match(r'^(\s*)exec (.+)$', line)
        if match:
            argument = match.group(2)
            call = ast.parse('exec(' + argument + ')', mode='eval').body
            first = call.args[0]
            # Python 2's "exec literal in global_ns, local_ns" is parsed as
            # a comparison by Python 3; keep both explicit namespaces.
            if isinstance(first, ast.Compare) and len(first.ops) == 1 and isinstance(first.ops[0], ast.In):
                call.args = [first.left, first.comparators[0]] + call.args[1:]
            fragment = ast.literal_eval(call.args[0])
            if not isinstance(fragment, str):
                raise ValueError('Expected a literal source fragment')
            compile_payload_for_python3(fragment, filename + ':embedded')
            line = match.group(1) + ast.unparse(call)
        lines.append(line)
    return compile('\n'.join(lines), filename, 'exec')
