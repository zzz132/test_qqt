"""Install the checked x86 scale module and embedded DPI manifest, with rollback.

Only Client.exe resources, its metadata, d3d8.dll, and scale evidence are changed.
The executable's code sections and all game/server data remain untouched.
"""
import argparse
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
from datetime import datetime, timezone

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "build-assets/pytools"))
import pefile

MANIFEST = ROOT / "native/qqt-scale/client.manifest"

def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

def manifest_bytes(path):
    with pefile.PE(str(path)) as pe:
        for kind in pe.DIRECTORY_ENTRY_RESOURCE.entries:
            if kind.id == 24:
                for name in kind.directory.entries:
                    if name.id == 1:
                        for lang in name.directory.entries:
                            entry = lang.data.struct
                            return pe.get_data(entry.OffsetToData, entry.Size)
    return None

def preserved_resources(path):
    result = {}
    with pefile.PE(str(path)) as pe:
        for kind in pe.DIRECTORY_ENTRY_RESOURCE.entries:
            if kind.id == 24: continue
            for name in kind.directory.entries:
                for lang in name.directory.entries:
                    entry = lang.data.struct
                    key = (str(kind.name or kind.id), str(name.name or name.id), lang.id)
                    result[key] = pe.get_data(entry.OffsetToData, entry.Size)
    return result

def embed(path, data):
    api = ctypes.WinDLL("kernel32", use_last_error=True)
    api.BeginUpdateResourceW.argtypes = [wintypes.LPCWSTR, wintypes.BOOL]
    api.BeginUpdateResourceW.restype = wintypes.HANDLE
    api.UpdateResourceW.argtypes = [wintypes.HANDLE, ctypes.c_void_p, ctypes.c_void_p, wintypes.WORD, ctypes.c_void_p, wintypes.DWORD]
    api.UpdateResourceW.restype = wintypes.BOOL
    api.EndUpdateResourceW.argtypes = [wintypes.HANDLE, wintypes.BOOL]
    api.EndUpdateResourceW.restype = wintypes.BOOL
    handle = api.BeginUpdateResourceW(str(path), False)
    if not handle: raise ctypes.WinError(ctypes.get_last_error())
    buffer = ctypes.create_string_buffer(data)
    if not api.UpdateResourceW(handle, 24, 1, 0, buffer, len(data)):
        error = ctypes.WinError(ctypes.get_last_error())
        api.EndUpdateResourceW(handle, True)
        raise error
    if not api.EndUpdateResourceW(handle, False): raise ctypes.WinError(ctypes.get_last_error())

def inspect_code(path):
    with pefile.PE(str(path)) as pe:
        if pe.FILE_HEADER.Machine != 0x14c: raise ValueError("Client must be x86")
        expected = {0x361BD: "ff15e8248600", 0x2B57A: "c785a8fdffff00000482", 0x2B4A7: "c785b0fdffff00386200"}
        for rva, signature in expected.items():
            if pe.get_data(rva, len(signature)//2).hex() != signature:
                raise ValueError(f"Client signature mismatch at RVA {rva:#x}")
        return [(s.VirtualAddress, pe.get_data(s.VirtualAddress, s.SizeOfRawData)) for s in pe.sections if s.Characteristics & 0x20000000]

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--client", required=True, type=Path)
    parser.add_argument("--dll", required=True, type=Path)
    parser.add_argument("--backup", type=Path)
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--expected-before", help="Explicit verified current EXE SHA256 when reconciling stale legacy metadata")
    args = parser.parse_args()
    exe = args.client.resolve()
    dll = args.dll.resolve()
    metadata = exe.with_name("Client.tp-free.json")
    target = exe.with_name("d3d8.dll")
    evidence = exe.parent.parent / "patches/client-clear-scale.json"
    package_manifest = exe.parent.parent.parent / "release-manifest.json"
    assets = [(ROOT / "native/qqt-scale/third_party" / name,
               exe.parent.parent / "licenses/qqt-scale" / name)
              for name in ["COPYING.LIB", "COPYING.MinGW-w64-runtime.txt", "LLVM-LICENSE.TXT"]]
    code_before = inspect_code(exe)
    resources_before = preserved_resources(exe)
    info = json.loads(metadata.read_text(encoding="utf-8-sig"))
    before_sha = digest(exe)
    before_metadata_sha = info["sha256"].lower()
    if args.expected_before and args.expected_before.lower() != before_sha:
        raise ValueError("Client changed since the expected-before hash was verified")
    if before_metadata_sha != before_sha and (args.check or not args.expected_before):
        raise ValueError("Existing Client metadata hash mismatch; requires explicit verified --expected-before")
    with pefile.PE(str(dll)) as pe:
        if pe.FILE_HEADER.Machine != 0x14c: raise ValueError("Scale module must be x86")
        if b"Direct3DCreate8" not in [s.name for s in pe.DIRECTORY_ENTRY_EXPORT.symbols]:
            raise ValueError("Scale module missing Direct3DCreate8 export")
    manifest = MANIFEST.read_bytes()
    if args.check:
        if manifest_bytes(exe) != manifest: raise ValueError("DPI manifest missing/mismatched")
        if not target.is_file() or digest(target) != digest(dll): raise ValueError("Scale DLL missing/mismatched")
        proof = json.loads(evidence.read_text(encoding="utf-8"))
        if proof["client_sha256"] != digest(exe) or proof["dll_sha256"] != digest(target):
            raise ValueError("Scale evidence mismatch")
        for source, dest in assets:
            if not dest.exists() or digest(source) != digest(dest): raise ValueError("Scale delivery asset missing/mismatched")
        if package_manifest.exists():
            package = json.loads(package_manifest.read_text(encoding="utf-8-sig"))
            entries = {entry["path"]: entry for entry in package["files"]}
            for path in [exe, metadata, target, evidence] + [dest for source, dest in assets]:
                key = path.relative_to(package_manifest.parent).as_posix()
                if key not in entries or entries[key]["sha256"].lower() != digest(path) or entries[key]["size"] != path.stat().st_size:
                    raise ValueError(f"Package manifest mismatch: {key}")
        print("PASS: x86 scale module, DPI manifest, executable signatures, hashes and evidence")
        return
    if not args.backup: raise ValueError("--backup is required for install")
    if target.exists() and digest(target) != digest(dll):
        if not evidence.exists() or json.loads(evidence.read_text(encoding="utf-8"))["dll_sha256"] != digest(target):
            raise ValueError("Unrecognized existing d3d8.dll; refusing overwrite")
    backup = args.backup.resolve()
    backup.mkdir(parents=True, exist_ok=False)
    files = [exe, metadata, target, evidence] + [dest for source, dest in assets]
    if package_manifest.exists(): files.append(package_manifest)
    records = []
    for index, path in enumerate(files):
        saved = backup / f"{index}-{path.name}"
        exists = path.exists()
        if exists: shutil.copy2(path, saved)
        records.append({"path": str(path), "existed": exists, "backup": str(saved)})
    (backup / "rollback.json").write_text(json.dumps(records, ensure_ascii=False, indent=2), encoding="utf-8")
    try:
        with tempfile.TemporaryDirectory(prefix="qqt-scale-") as work:
            staged = Path(work) / "Client.exe"
            shutil.copy2(exe, staged)
            if manifest_bytes(staged) != manifest: embed(staged, manifest)
            if inspect_code(staged) != code_before: raise ValueError("Resource update altered executable code")
            if preserved_resources(staged) != resources_before: raise ValueError("Resource update altered original UI/resources")
            if manifest_bytes(staged) != manifest: raise ValueError("Embedded manifest verification failed")
            # Refuses an in-use EXE on Windows; no forced process termination.
            shutil.copy2(staged, exe)
        shutil.copy2(dll, target)
        info["sha256"] = digest(exe)
        metadata.write_text(json.dumps(info, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
        proof = {"schema_version": 1, "client": "runtime/client-patched/Client.exe",
                 "before_client_sha256": before_sha, "before_metadata_sha256": before_metadata_sha,
                 "metadata_was_stale": before_sha != before_metadata_sha,
                 "client_sha256": digest(exe), "dll": "runtime/client-patched/d3d8.dll",
                 "dll_sha256": digest(target), "dpi": "PerMonitorV2",
                 "render": "GPU point sampling; original logical resolution preserved",
                 "input": "v3: client mouse messages, verified polling caller and both overlay corners mapped to logical coordinates; window dragging remains physical",
                 "border": "8 physical pixels, style-change protection, WM_SETCURSOR, minimum client area 800x600"}
        evidence.parent.mkdir(parents=True, exist_ok=True)
        evidence.write_text(json.dumps(proof, indent=2)+"\n", encoding="utf-8")
        for source, dest in assets:
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, dest)
        if package_manifest.exists():
            package = json.loads(package_manifest.read_text(encoding="utf-8-sig"))
            entries = {entry["path"]: entry for entry in package["files"]}
            for path in files:
                if path == package_manifest: continue
                relative = path.relative_to(package_manifest.parent).as_posix()
                entries[relative] = {"path": relative, "size": path.stat().st_size, "sha256": digest(path)}
            package["files"] = [entries[key] for key in sorted(entries)]
            package["generated_utc"] = datetime.now(timezone.utc).isoformat()
            package_manifest.write_text(json.dumps(package, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
        print(json.dumps(proof, indent=2))
        print("Backup:", backup)
    except Exception:
        # Restore only files recorded by this operation. New files can be removed
        # here because their exact paths and absence before install were captured.
        for record in records:
            path = Path(record["path"])
            if record["existed"]: shutil.copy2(record["backup"], path)
            elif path.exists(): path.unlink()
        raise

if __name__ == "__main__": main()
