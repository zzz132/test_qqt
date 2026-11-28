"""Exercise the native atomic installer against all supported Client layouts.

Only writes fixture copies under --output-directory; never starts a game or
changes installed clients. Compile practice_latency_install_test.cpp first.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--test-exe', required=True, type=Path)
    parser.add_argument('--output-directory', required=True, type=Path)
    args = parser.parse_args()
    output = args.output_directory.resolve()
    output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('bubble_patch',
        ROOT / 'deployment/9yue15/runtime/patches/client-bubble-selfexplode.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    baseline = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()
    current = patch.transform(baseline)
    legacy = bytearray(current)
    legacy[patch.CAVE_VA-patch.IMAGE_BASE:patch.CAVE_VA-patch.IMAGE_BASE+patch.CAVE_SPAN] = (
        patch.cave_bytes(patch.single_placement_hook_bytes()))
    at = patch.ORDINARY_SITE-patch.IMAGE_BASE
    legacy[at:at+5] = patch.ORDINARY_SIG
    at = patch.KEYBOARD_SITE-patch.IMAGE_BASE
    legacy[at:at+len(patch.KEYBOARD_SIG)] = patch.KEYBOARD_SIG
    previous = bytearray(current)
    previous[at:at+len(patch.KEYBOARD_SIG)] = patch.KEYBOARD_SIG
    previous[patch.CAVE_VA-patch.IMAGE_BASE:patch.CAVE_VA-patch.IMAGE_BASE+patch.CAVE_SPAN] = (
        patch.cave_bytes(patch.previous_hook_bytes()))
    unguarded = bytearray(current)
    unguarded[patch.CAVE_VA-patch.IMAGE_BASE:patch.CAVE_VA-patch.IMAGE_BASE+patch.CAVE_SPAN] = (
        patch.cave_bytes(patch.previous_keyboard_hook_bytes()))
    old_guarded = bytearray(current)
    cave_start = patch.CAVE_VA - patch.IMAGE_BASE
    old_cave = patch.cave_bytes(patch.previous_scene_guarded_hook_bytes())
    new_cave = current[cave_start:cave_start+patch.CAVE_SPAN]
    assert hashlib.sha256(old_cave).hexdigest() == '1e44b8f474281421b1f87d5160bf650df18fe7e4e85c9e1687034994ea8d48d4'
    assert hashlib.sha256(new_cave).hexdigest() == '406fb64232317ae987ea4119afad688fe493154d4275da1a94906849d59b7419'
    old_guarded[cave_start:cave_start+patch.CAVE_SPAN] = old_cave
    assert patch.transform(bytes(old_guarded)) == current
    assert patch.transform(current) == current
    fixtures = [('native', baseline), ('legacy-four-slot', bytes(legacy)),
                ('previous-32-slot', bytes(previous)), ('keyboard-32-slot', bytes(unguarded)),
                ('scene-guard-keyboard-32-slot', bytes(old_guarded)),
                ('cancel-context-guard-keyboard-32-slot', current)]
    files, entries = [], []
    for name, data in fixtures:
        path = output / (name + '-Client.exe')
        path.write_bytes(data)
        files.append(path)
        entries.append({'name': name, 'path': str(path), 'sha256': hashlib.sha256(data).hexdigest()})
    result = subprocess.run([str(args.test_exe.resolve()), *map(str, files)],
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    print(result.stdout.decode('utf-8', errors='replace'), end='')
    (output / 'installer-test.log').write_bytes(result.stdout)
    (output / 'installer-fixtures.json').write_text(json.dumps({
        'fixtures': entries, 'exit_code': result.returncode,
        'note': 'File-backed x86 patch-plan/rollback validation; not a running QQTang match.'
    }, ensure_ascii=False, indent=2), encoding='utf-8')
    return result.returncode


if __name__ == '__main__':
    raise SystemExit(main())
