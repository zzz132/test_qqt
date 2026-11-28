"""Regression: an upgrade must overwrite leftover HD digits, not just hash them."""
import importlib.util
from pathlib import Path
import struct
import tempfile
import zlib
import sys


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


stage = load('stage_currency', 'stage-currency-atlas.py')
original = Path(sys.argv[1]).read_bytes()
with tempfile.TemporaryDirectory(prefix='currency-stage-') as directory:
    root = Path(directory)
    (root / 'data').mkdir()
    name = stage.MONEY_ATLAS.replace('/', '\\').encode('ascii')
    compressed = zlib.compress(original)
    entry = struct.pack('<H', len(name)) + name + struct.pack('<4I', 0, 0, len(original), len(compressed))
    (root / 'data/object.idx').write_bytes(struct.pack('<4I', 100, 1, 16, len(entry)) + entry)
    (root / 'data/object.pkg').write_bytes(compressed)
    stage.stage(root)
    target = root / stage.MONEY_ATLAS
    assert target.read_bytes() == original
    target.write_bytes(b'leftover incompatible HD digits')
    stage.stage(root)
    assert target.read_bytes() == original
    stage.stage(root)
    assert target.read_bytes() == original
    (root / 'data/object.pkg').write_bytes(b'corrupt archive')
    try:
        stage.stage(root)
    except (ValueError, zlib.error):
        pass
    else:
        raise AssertionError('corrupt archive accepted')
    assert target.read_bytes() == original
print('PASS: fresh staging, leftover override replacement, idempotence, corrupt archive rejection')
