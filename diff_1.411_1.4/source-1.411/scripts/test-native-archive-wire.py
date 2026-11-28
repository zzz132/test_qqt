#!/usr/bin/env python3
"""Compile and run only the inert native wire fixture, with public test keys.

Example: python scripts/test-native-archive-wire.py --toolchain PATH_TO_LLVM_MINGW_BIN --out NEW_DIRECTORY
Does not start a game, attach a process, open a socket or access account data.
"""
import argparse
import hashlib
import hmac
import json
import os
from pathlib import Path
import re
import subprocess


def pin(path):
    path = Path(path)
    data = path.read_bytes()
    return {"path": str(path), "bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()}


def run(module, toolchain, output):
    if os.name != "nt":
        raise RuntimeError("This fixture checks Windows system BCrypt and requires Windows.")
    inputs = [pin(module / name) for name in ("native_archive_wire.h", "native_archive_wire_test.cpp", "golden_fixture.h")]
    inputs.append(pin(Path(__file__).resolve()))
    fixture = (module / "golden_fixture.h").read_text("utf-8")
    values = dict(re.findall(r'static constexpr char (Golden\w+)\[\]="([a-f0-9]+)";', fixture))
    header, body = bytes.fromhex(values["GoldenHeader"]), bytes.fromhex(values["GoldenBody"])
    if len(header) != 208 or body != b"y" * 8:
        raise RuntimeError("Unexpected public golden fixture dimensions.")
    for field, domain in (("GoldenUploadTag", b"QQTang native archive upload command v1\0"),
                          ("GoldenNoticeTag", b"QQTang native archive upload notice v1\0")):
        actual = hmac.new(b"\xa5" * 32, domain + bytes([1]) + bytes(15) + header + body, hashlib.sha256).hexdigest()
        if actual != values[field]:
            raise RuntimeError("Public Python HMAC disagrees with golden fixture: " + field)
    output.mkdir(exist_ok=False)
    results = []
    for arch, prefix in (("x86", "i686"), ("x64", "x86_64")):
        case = output / arch
        case.mkdir()
        scratch = case / "scratch"
        scratch.mkdir()
        exe = case / "native-wire-test.exe"
        compiler = toolchain / (prefix + "-w64-mingw32-clang++.exe")
        command = [str(compiler), "-std=c++17", "-O2", "-static", "-municode", "-Wall", "-Wextra", "-Werror",
                   str(module / "native_archive_wire_test.cpp"), "-I", str(module), "-o", str(exe), "-lbcrypt"]
        built = subprocess.run(command, cwd=case, capture_output=True, timeout=45, creationflags=subprocess.CREATE_NO_WINDOW)
        (case / "build.stdout").write_bytes(built.stdout)
        (case / "build.stderr").write_bytes(built.stderr)
        if built.returncode:
            raise RuntimeError("Compile failed; original diagnostics retained in " + str(case))
        inspected = subprocess.run([str(toolchain / "llvm-objdump.exe"), "-p", str(exe)], capture_output=True,
                                   timeout=10, creationflags=subprocess.CREATE_NO_WINDOW)
        if inspected.returncode:
            raise RuntimeError("Cannot inspect fixture imports.")
        (case / "imports.txt").write_bytes(inspected.stdout)
        imports = [line.decode("ascii").strip().split(": ", 1)[1] for line in inspected.stdout.splitlines() if b"DLL Name: " in line]
        if not imports or any(name.lower() not in ("kernel32.dll", "bcrypt.dll") and not name.lower().startswith("api-ms-win-crt-") for name in imports):
            raise RuntimeError("Unexpected inert-fixture import: " + repr(imports))
        win = os.environ["SystemRoot"]
        environment = {"SystemRoot": win, "WINDIR": win, "PATH": win + "\\System32;" + win,
                       "TEMP": str(scratch), "TMP": str(scratch)}
        tested = subprocess.run([str(exe), str(case)], cwd=case, env=environment, capture_output=True,
                                timeout=15, creationflags=subprocess.CREATE_NO_WINDOW)
        (case / "test.stdout.jsonl").write_bytes(tested.stdout)
        (case / "test.stderr").write_bytes(tested.stderr)
        rows = [json.loads(line) for line in tested.stdout.decode("utf-8").splitlines()]
        summary = next((row for row in reversed(rows) if "cases" in row), {})
        if tested.returncode or summary.get("status") != "PASS_WIRE_COMPONENT_ONLY" or summary.get("cases") != 14:
            raise RuntimeError("Fixture failed; diagnostics retained in " + str(case))
        results.append({"arch": arch, "command": command, "compiler": pin(compiler), "exe": pin(exe),
                        "imports": imports, "summary": summary, "fixtures": [pin(p) for p in sorted(case.glob("*.bin"))]})
    drift = [row["path"] for row in inputs if pin(row["path"]) != row]
    if drift:
        raise RuntimeError("Source changed during test: " + repr(drift))
    result = {"status": "PASS_CNG_X86_X64_WIRE_COMPONENT_ONLY", "inputs": inputs, "input_drift": drift,
              "results": results, "no_game_or_network": True, "production_login_bound": False, "native_complete": False}
    with (output / "result.json").open("x", encoding="utf-8") as file:
        json.dump(result, file, ensure_ascii=False, indent=2)
        file.write("\n")
    print(json.dumps({"status": result["status"], "arches": [row["summary"] for row in results], "result": pin(output / "result.json")}, ensure_ascii=False))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--toolchain", type=Path, required=True, help="Existing llvm-mingw bin directory; nothing is installed.")
    parser.add_argument("--out", type=Path, required=True, help="A new owned output directory; existing directories are never overwritten.")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    run(root / "native" / "qqt-native-archive-wire", args.toolchain.resolve(), args.out.resolve())
