"""Verify WOW64 IAT reads against an owned process, never a player process.

Requires Windows 64-bit, an i686 clang++ compiler and the two hash-pinned
vendor network DLLs from a local client. Reports remain in --output.
"""
import argparse
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--compiler", type=Path, required=True)
    parser.add_argument("--client-dir", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    source = Path(__file__).resolve().parent.parent
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    tool = output / "Read-QqtNetwork.ps1"
    shutil.copyfile(source / tool.name, tool)
    records = []

    def run(name, command):
        result = subprocess.run(command, capture_output=True, timeout=60)
        log = output / (name + ".log")
        log.write_bytes(result.stdout + result.stderr)
        records.append({"command": [str(x) for x in command],
                        "exit_code": result.returncode, "log": str(log),
                        "sha256": hashlib.sha256(log.read_bytes()).hexdigest()})
        if result.returncode:
            raise RuntimeError(f"{name} failed; inspect {log}")

    exe = output / "Client.exe"
    run("build", [str(args.compiler), "-std=c++17", "-Wall", "-Wextra", "-Werror",
                  "-static", "-municode", str(source / "tests" / "fixture.cpp"),
                  "-lws2_32", "-o", str(exe)])
    pe = exe.read_bytes()
    offset = int.from_bytes(pe[0x3c:0x40], "little")
    assert pe[offset:offset + 4] == b"PE\0\0"
    assert int.from_bytes(pe[offset + 4:offset + 6], "little") == 0x14c, "Need x86 fixture"
    ps = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
    fixture = subprocess.Popen([str(exe), str(args.client_dir.resolve())],
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW)
    try:
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            line = pool.submit(fixture.stdout.readline)
            try:
                ready = line.result(timeout=10).decode().strip()
            except concurrent.futures.TimeoutError:
                fixture.kill()  # Only the process created by this verifier.
                raise RuntimeError("Owned fixture did not become ready")
        assert ready.startswith("READY "), ready
        port = int(ready.split()[1])
        run("read", [str(ps), "-NoProfile", "-ExecutionPolicy", "Bypass", "-File",
                     str(tool), "-ClientPid", str(fixture.pid)])
        reports = list(output.glob("qqt-network-*.json"))
        assert len(reports) == 1
        report = json.loads(reports[0].read_text(encoding="utf-8"))
        assert len(report["clients"]) == 1
        client = report["clients"][0]
        assert client["pid"] == fixture.pid and client["status"] == "collected", client
        assert len(client["iat"]) == 12, client["iat"]
        assert all(row["status"] == "read" and row["target_module"] == "ws2_32.dll"
                   and not row["points_to_qqtfeatures"] for row in client["iat"]), client["iat"]
        assert port in client["udp_local_ports"], client
        assert not any(row["name"] == "qqtfeatures.pyd" for row in client["modules"])
        assert not client["errors"], client["errors"]
        print("PASS: owned x86 fixture; 12 real IAT slots; UDP socket; no player process inspected")
    finally:
        if fixture.poll() is None:
            try:
                fixture.communicate(b"\n", timeout=10)
            except subprocess.TimeoutExpired:
                fixture.kill()
                fixture.communicate(timeout=10)
        (output / "commands.json").write_text(json.dumps(records, indent=2), encoding="utf-8")
    assert fixture.returncode == 0, fixture.returncode


if __name__ == "__main__":
    main()
