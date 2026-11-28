"""Phase4: apply the private D3D8 entry to the copied exact-HD scaler only.

The single edited function is QqtDirect3DCreate8 in qqt-scale/scaler.cpp; its
replacement is token-identical in semantics to the phase3 private entry:
private-desktop gate (outer), fixed same-directory translator name, absolute
load-path verification, no system d3d8.dll and no search-path fallback.
window.cpp, filter/HD adapter logic and every other file stay byte-identical.
"""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import struct
import subprocess

TASK = Path(r'E:/QQ堂/工作区/辅机持续优化-20261114')
COMPILER = Path('E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe')
ORIGINAL = '''extern "C" IDirect3D8* WINAPI QqtDirect3DCreate8(UINT version) {
    // An absolute system path avoids recursion and never downloads/replaces a driver.
    static HMODULE systemD3D = []() -> HMODULE {
        wchar_t path[MAX_PATH];
        UINT len = GetSystemDirectoryW(path, MAX_PATH);
        if (!len || len + 10 >= MAX_PATH) return nullptr;
        wcscat_s(path, L"\\\\d3d8.dll");
        return LoadLibraryW(path);
    }();
    if (!systemD3D) return nullptr;
    auto create = reinterpret_cast<IDirect3D8* (WINAPI*)(UINT)>(GetProcAddress(systemD3D, "Direct3DCreate8"));
    if (!create) return nullptr;
    auto* real = create(version);
    if (!real) return nullptr;
    InstallClientInputMapping();
    auto* wrapper = new (std::nothrow) Factory(real);
    if (!wrapper) real->Release();
    return wrapper;
}'''
REPLACEMENT = '''static bool Phase4OwnDesktop() {
    wchar_t threadDesktop[128] = {};
    wchar_t inputDesktop[128] = {};
    wchar_t station[128] = {};
    const HDESK threadHandle = GetThreadDesktop(GetCurrentThreadId());
    if (!threadHandle || !GetUserObjectInformationW(threadHandle, UOI_NAME, threadDesktop,
                                                    sizeof(threadDesktop), nullptr)) return false;
    const HDESK inputHandle = OpenInputDesktop(0, FALSE, DESKTOP_READOBJECTS);
    if (!inputHandle) return false;
    const BOOL inputOk = GetUserObjectInformationW(inputHandle, UOI_NAME, inputDesktop,
                                                   sizeof(inputDesktop), nullptr);
    CloseDesktop(inputHandle);
    if (!inputOk) return false;
    const HWINSTA stationHandle = GetProcessWindowStation();
    if (!stationHandle || !GetUserObjectInformationW(stationHandle, UOI_NAME, station,
                                                     sizeof(station), nullptr)) return false;
    const wchar_t prefix[] = L"QQT.PeerLab.20261114.";
    const size_t prefixLength = wcslen(prefix);
    return wcslen(threadDesktop) > prefixLength &&
           _wcsnicmp(threadDesktop, prefix, prefixLength) == 0 &&
           inputDesktop[0] != L'\\0' &&
           _wcsicmp(threadDesktop, inputDesktop) != 0 &&
           _wcsicmp(station, L"WinSta0") == 0;
}

extern "C" IDirect3D8* WINAPI QqtDirect3DCreate8(UINT version) {
    // Private QA entry: the outer scaler has the same private-desktop gate as
    // the translator; no system d3d8.dll and no search-path fallback remains.
    if (!Phase4OwnDesktop()) return nullptr;

    HMODULE self = nullptr;
    if (!GetModuleHandleExW(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS |
                            GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                            reinterpret_cast<LPCWSTR>(&QqtDirect3DCreate8), &self) || !self)
        return nullptr;
    wchar_t ownPath[MAX_PATH] = {};
    const DWORD ownLength = GetModuleFileNameW(self, ownPath, MAX_PATH);
    if (!ownLength || ownLength >= MAX_PATH) return nullptr;
    wchar_t* slash = wcsrchr(ownPath, L'\\\\');
    if (!slash) return nullptr;
    *slash = L'\\0';
    if (wcslen(ownPath) + wcslen(L"\\\\qqt-private-d3d8to9.dll") >= MAX_PATH) return nullptr;
    wchar_t translatorPath[MAX_PATH] = {};
    wcscpy_s(translatorPath, ownPath);
    wcscat_s(translatorPath, L"\\\\qqt-private-d3d8to9.dll");

    // Fixed same-directory name only: no system d3d8.dll, no search fallback.
    HMODULE translator = LoadLibraryW(translatorPath);
    if (!translator) return nullptr;
    wchar_t loadedPath[MAX_PATH] = {};
    const DWORD loadedLength = GetModuleFileNameW(translator, loadedPath, MAX_PATH);
    if (!loadedLength || loadedLength >= MAX_PATH || _wcsicmp(loadedPath, translatorPath) != 0) {
        FreeLibrary(translator);
        return nullptr;
    }
    auto create = reinterpret_cast<IDirect3D8* (WINAPI*)(UINT)>(GetProcAddress(translator, "Direct3DCreate8"));
    if (!create) {
        FreeLibrary(translator);
        return nullptr;
    }
    auto* real = create(version);
    if (!real) {
        FreeLibrary(translator);
        return nullptr;
    }
    InstallClientInputMapping();
    auto* wrapper = new (std::nothrow) Factory(real);
    if (!wrapper) real->Release();
    return wrapper;
}'''


class PathRefusal(ValueError):
    """Raised when an argument would widen the writable scope."""


def validate_build_name(name: str) -> str:
    """A build-name is one plain directory name below the source root.

    Absolute paths, drive/UNC prefixes, ``..`` traversal, separators and empty
    names are refused, so the only directory this script creates stays inside
    the exact-source candidate passed in --source-root.
    """
    if not isinstance(name, str) or not name:
        raise PathRefusal('build name must be a non-empty string')
    if name in ('.', '..'):
        raise PathRefusal('build name must not be "." or ".."')
    if '..' in name:
        raise PathRefusal('build name must not contain ".."')
    if chr(92) in name or chr(47) in name:
        raise PathRefusal('build name must be a single path segment')
    if ':' in name:
        raise PathRefusal('build name must not contain a drive or stream prefix')
    if name.startswith('~') or name != name.strip():
        raise PathRefusal('build name must not start with "~" or have padding')
    return name


def validate_source_root(raw: str, task_root: Path) -> Path:
    """Resolve --source-root and require <task>/candidate/qa-renderer-exact-source-*."""
    candidate_root = (task_root / 'candidate').resolve()
    given = Path(raw)
    if given.is_absolute():
        resolved = given.resolve()
    else:
        resolved = (Path.cwd() / given).resolve()
    if resolved == candidate_root or candidate_root not in resolved.parents:
        raise PathRefusal('source root must be a child of %s' % candidate_root)
    if resolved.parent != candidate_root:
        raise PathRefusal('source root must sit directly under candidate/')
    if not resolved.name.startswith('qa-renderer-exact-source-'):
        raise PathRefusal('source root must be named qa-renderer-exact-source-*')
    if not resolved.is_dir():
        raise PathRefusal('source root does not exist: %s' % resolved)
    for required in ('source/qqt-scale/scaler.cpp', 'source/qqt-scale/window.cpp',
                     'source/qqt-scale/hd_image_adapter.h', 'EXACT-SOURCE-COPY.json'):
        if not (resolved / required).is_file():
            raise PathRefusal('source root is missing %s' % required)
    return resolved


def sha(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b''):
            digest.update(chunk)
    return digest.hexdigest()


def pe_details(path: Path) -> dict:
    data = bytearray(path.read_bytes())
    pe = struct.unpack_from('<I', data, 0x3c)[0]
    assert data[pe:pe + 4] == b'PE\0\0'
    machine, sections = struct.unpack_from('<HH', data, pe + 4)
    stamp = struct.unpack_from('<I', data, pe + 8)[0]
    optional = pe + 24
    optional_size = struct.unpack_from('<H', data, pe + 20)[0]
    section_table = optional + optional_size
    assert struct.unpack_from('<H', data, optional)[0] == 0x10b and machine == 0x14c
    fields = [{'name': 'PE.TimeDateStamp', 'offset': pe + 8, 'value': stamp}]
    rows = []
    for index in range(sections):
        offset = section_table + 40 * index
        name = bytes(data[offset:offset + 8]).rstrip(b'\0').decode('ascii')
        size, raw = struct.unpack_from('<II', data, offset + 16)
        rows.append({'name': name, 'size': size, 'raw': raw,
                     'normalized_sha256': hashlib.sha256(
                         data[raw:raw + size]).hexdigest()})
        if name == '.buildid':
            value = struct.unpack_from('<I', data, raw + 4)[0]
            assert value == stamp, (str(path), stamp, value)
            fields.append({'name': '.buildid.link_stamp', 'offset': raw + 4, 'value': value})
    for field in fields:
        data[field['offset']:field['offset'] + 4] = b'\0' * 4
    return {'sha256': sha(path), 'size': len(path.read_bytes()),
            'normalized_sha256': hashlib.sha256(data).hexdigest(),
            'image_base': hex(struct.unpack_from('<I', data, optional + 28)[0]),
            'size_of_code': struct.unpack_from('<I', data, optional + 4)[0],
            'fields': fields, 'sections': rows}


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--source-root', required=True, type=Path)
    parser.add_argument('--build-name', default='build')
    args = parser.parse_args()
    try:
        root = validate_source_root(args.source_root, TASK)
        build_name = validate_build_name(args.build_name)
    except PathRefusal as error:
        parser.error(str(error))
    print('apply_private_entry: source=%s build-name=%s' % (root, build_name))
    scaler = root / 'source' / 'qqt-scale' / 'scaler.cpp'
    before = scaler.read_text(encoding='utf-8')
    assert before.count(ORIGINAL) == 1, 'exact entry not found exactly once'
    patched = before.replace(ORIGINAL, REPLACEMENT)
    assert sha(root / 'source' / 'qqt-scale' / 'window.cpp') == \
        '1bf2dd842613212316482e10d43d2b54ba1a1882adce8e7f60eb54960f3a7273'
    assert sha(root / 'source' / 'qqt-scale' / 'hd_image_adapter.h') == \
        '01686e933d13b57a076922e00e1d17c1fbb3a5108db997c60e240ae538100024'

    build_dir = root / build_name
    if build_dir.parent != root:
        parser.error('build directory escaped the source root')
    if build_dir.exists():
        parser.error('build directory already exists; a fresh name is required: %s' % build_dir)
    build_dir.mkdir(exist_ok=False)
    build_source = build_dir / 'scaler.private.cpp'
    build_source.write_text(patched, encoding='utf-8')
    diff = subprocess.run(['git', 'diff', '--no-index', '--', str(scaler), str(build_source)],
                          capture_output=True)
    (build_dir / 'scaler-private.patch').write_bytes(diff.stdout)
    (build_dir / 'scaler-original.cpp').write_bytes(scaler.read_bytes())

    dll = build_dir / 'd3d8.dll'
    # The private copy of scaler.cpp lives in build/, so add the pristine
    # qqt-scale directory (and its third_party) as include roots; no file in
    # source/qqt-scale is edited.
    argv = [str(COMPILER), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
            '-DUNICODE', '-D_UNICODE', '-I', str(root / 'source' / 'qqt-scale'),
            '-I', str(root / 'source' / 'qqt-scale' / 'third_party'),
            str(build_source), str(root / 'source' / 'qqt-scale' / 'window.cpp'),
            '-luser32', '-lgdi32', '-lole32', '-luuid', '-lbcrypt',
            '-o', str(dll), '-shared', str(root / 'source' / 'qqt-scale' / 'qqt-scale-mingw.def'),
            '-Wl,--kill-at']
    proc = subprocess.run(argv, capture_output=True, timeout=300,
                          creationflags=0x08000000 | 0x00004000)
    module = pe_details(dll) if proc.returncode == 0 else None
    manifest_before = json.loads((root / 'EXACT-SOURCE-COPY.json').read_text(encoding='utf-8'))
    unchanged = {path: meta['sha256'] for path, meta in manifest_before['files'].items()
                 if path != 'qqt-scale/scaler.cpp'}
    changed = [path for path, value in unchanged.items()
               if sha(root / 'source' / path) != value]
    source_scaler_sha = sha(scaler)
    assert source_scaler_sha == '74dfdbcb098b82c2144b080e9355f3788cb2aad836fc68415d6e4e53fffaa5f5',         'the copied exact source scaler.cpp must stay byte-identical'
    report = {
        'schema': 'qqt-qa-renderer-exact-private-entry-v1',
        'source_root': str(root),
        # No file under source/ is written: the edited copy lives in the build
        # directory, and all 192 copied sources keep their original bytes.
        'edited_file': str(build_source.relative_to(root)),
        'source_files_edited': 0,
        'edited_function': 'QqtDirect3DCreate8',
        'source_scaler_unchanged_sha256': source_scaler_sha,
        'source_scaler_original_sha256': sha(build_dir / 'scaler-original.cpp'),
        'private_scaler_copy_sha256': sha(build_source),
        'patch_sha256': sha(build_dir / 'scaler-private.patch'),
        'extra_sources_reverified': len(unchanged),
        'extra_sources_changed': changed,
        'build': {'argv': argv, 'exit': proc.returncode,
                  'output': (proc.stdout + proc.stderr).decode('utf-8', 'replace')[-4000:]},
        'module': module,
        'module_path': str(dll),
        'normalized_equals_installed': bool(module) and module['normalized_sha256'] ==
            '9bfa017e7000d3eb4f72c9d81a338dd5affe6c14b6056d615fdf15f6da853c1b',
        'normalized_interpretation': 'the private entry changes code, so this is expected '
                                     'false; only the untouched baseline rebuild may match '
                                     'the installed normalized hash',
        'semantics': [
            'outer private-desktop gate: thread desktop QQT.PeerLab.20261114.*, '
            'input desktop distinct, WinSta0',
            'translator fixed name qqt-private-d3d8to9.dll in the scaler module directory',
            'absolute loaded-path recheck; mismatch frees the module and refuses',
            'no GetSystemDirectoryW d3d8.dll load and no search-path fallback',
            'window.cpp, HD/filter logic and all other files byte-identical',
        ],
    }
    (build_dir / 'PRIVATE-ENTRY.json').write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps({'exit': proc.returncode, 'dll': str(dll),
                      'sha256': module['sha256'] if module else None,
                      'size': module['size'] if module else None,
                      'normalized': module['normalized_sha256'] if module else None,
                      'extra_sources_changed': changed,
                      'source_scaler_unchanged': source_scaler_sha}, ensure_ascii=False))
    return 0 if proc.returncode == 0 and not changed else 1


if __name__ == '__main__':
    raise SystemExit(main())
