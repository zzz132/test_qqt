"""Prepare only reviewed local admission components, retaining existing UI bytes.

Creates a new candidate directory. It never installs, runs a game, launches a
sample, changes permissions or copies account/configuration files.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
from xdis.load import load_module
from xdis.bytecode import Bytecode
from xdis.op_imports import get_opcode_module


def load_helper(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


writer = load_helper('admission_marshal_writer', ROOT/'scripts/patch-python23-item-registry.py')
feature = load_helper('admission_feature_source', ROOT/'scripts/patch-python23-feature-ui.py')
FRAGMENTS = {'uiMain': 'runtime_admission_fragment.py', 'uiGame': 'runtime_admission_game_fragment.py', 'uiLogin': 'runtime_admission_login_fragment.py'}


def digest(data):
    return hashlib.sha256(data).hexdigest()


def raw_parts(data):
    scanner = writer.Marshal23Scanner(data)
    start = 30
    length = scanner.int32(26)
    constants = start + length
    end = scanner.skip(constants)
    return data[start:constants], data[constants+5:end], data[end:]


def append_fragment(path, fragment):
    version, _, _, code, *_ = load_module(str(path))
    if version != (2, 3) or code.co_stacksize < 3:
        raise RuntimeError('Unsupported Python 2.3 module or stack')
    text = fragment.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii')
    content = feature.ascii_gbk_source(text).encode('ascii')
    payload = b'# QQT_RUNTIME_ADMISSION_SUFFIX_V1\n' + content
    old = path.read_bytes()
    constants = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts if isinstance(v, (str, bytes))]
    installed = [v for v in constants if b'QQT_RUNTIME_ADMISSION_SUFFIX_V1' in v]
    if installed:
        if installed != [payload]: raise RuntimeError('Different existing admission suffix')
        return {'status': 'already_current', 'original_sha256': digest(old), 'candidate_sha256': digest(old)}
    # A clean full-source build already includes this logic inside its existing
    # UI payload. Appending it again would replace the saved original callbacks
    # with the wrappers themselves. Refuse other/ambiguous versions instead.
    marked = [v for v in constants if b'QQT_RUNTIME_ADMISSION_LOGIC_V1' in v]
    if marked:
        # Full builds can append another reviewed feature (e.g. the session
        # monitor) after admission. Accept that case only when the entire
        # payload exactly matches today's source generator, never by substring.
        module = next((name for name, filename in FRAGMENTS.items() if filename == fragment.name), None)
        full_payload = feature.payload_for(fragment.with_name(module+'.py')) if module else None
        if (len(marked) != 1 or marked[0].count(b'QQT_RUNTIME_ADMISSION_LOGIC_V1') != 1 or
                not (marked[0].endswith(content) or marked[0] == full_payload)):
            raise RuntimeError('Different or ambiguous existing admission logic')
        return {'status': 'already_current', 'original_sha256': digest(old), 'candidate_sha256': digest(old)}
    op = get_opcode_module(version)
    instructions = list(Bytecode(code, op))
    if [i.opname for i in instructions[-2:]] != ['LOAD_CONST', 'RETURN_VALUE'] or instructions[-2].argval is not None or instructions[-1].is_jump_target:
        raise RuntimeError('Unsupported module return layout')
    offset = instructions[-2].offset
    added = (writer.emit(op.opmap, 'LOAD_CONST', len(code.co_consts)) + writer.emit(op.opmap, 'LOAD_CONST', instructions[-2].arg) + writer.emit(op.opmap, 'DUP_TOP') + writer.emit(op.opmap, 'EXEC_STMT'))
    writer.rewrite_python23_module(path, offset, added, (payload,))
    new = path.read_bytes()
    before_code, before_constants, before_tail = raw_parts(old)
    after_code, after_constants, after_tail = raw_parts(new)
    if after_code != before_code[:offset] + added + before_code[offset:]: raise RuntimeError('Original instructions changed')
    if not after_constants.startswith(before_constants) or before_tail != after_tail or old[:25] != new[:25]: raise RuntimeError('Original constants or metadata changed')
    version, _, _, checked, *_ = load_module(str(path))
    actual = checked.co_consts[-1]
    if isinstance(actual, str): actual = actual.encode('latin1')
    if version != (2, 3) or actual != payload: raise RuntimeError('Suffix readback mismatch')
    return {'status': 'suffix_appended', 'original_sha256': digest(old), 'candidate_sha256': digest(new), 'original_code_and_constants_preserved': True, 'payload_sha256': digest(payload)}


def prepare(client, out, core, module):
    out.mkdir(parents=True, exist_ok=False)
    inputs, records = {}, []
    sources = {ROOT/'scripts/feature-ui'/name: digest((ROOT/'scripts/feature-ui'/name).read_bytes()) for name in FRAGMENTS.values()}
    for name, fragment in FRAGMENTS.items():
        relative = Path('runtime/client-patched/res/uiRes')/(name+'.pyc')
        original = (client/relative).read_bytes()
        inputs[relative] = digest(original)
        target = out/relative
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(original)
        record = append_fragment(target, ROOT/'scripts/feature-ui'/fragment)
        record['path'] = relative.as_posix()
        records.append(record)
    for relative, source in [(Path('runtime/bin/qqt-launcher-core.exe'), core), (Path('runtime/client-patched/qqtfeatures.pyd'), module)]:
        original = (client/relative).read_bytes()
        inputs[relative] = digest(original)
        data = source.read_bytes()
        target = out/relative
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        records.append(dict(path=relative.as_posix(), original_sha256=digest(original), candidate_sha256=digest(data), status='explicit_component_replacement'))
    if any(digest((client/name).read_bytes()) != expected for name, expected in inputs.items()): raise RuntimeError('Local input changed during preparation')
    if any(digest(path.read_bytes()) != expected for path, expected in sources.items()): raise RuntimeError('Fragment source changed during preparation')
    result = dict(status='prepared_not_installed', client_target=str(client.resolve()), components=records, preserved_configuration=True, original_inputs_unchanged=True, python23_interpreter_executed=False)
    with (out/'manifest.json').open('x', encoding='utf-8') as f: json.dump(result, f, ensure_ascii=False, indent=2)
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--core', type=Path, required=True)
    parser.add_argument('--module', type=Path, required=True)
    args = parser.parse_args()
    print(json.dumps(prepare(args.client_root, args.out, args.core, args.module), ensure_ascii=False))
