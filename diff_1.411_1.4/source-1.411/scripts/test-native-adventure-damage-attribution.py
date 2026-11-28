"""Offline x86 attribution/HP evidence tests; never start a game or server.

Runs the production ledger and native observation thunks in a standalone test
process. Narrow original Client.exe instruction ranges are mapped as bytes in
that process; explicit engine-integrity/lookup boundaries are test doubles.
Neither the on-disk PE nor a running game process is modified or inspected.
"""
import argparse
import hashlib
import json
import os
import re
from pathlib import Path
import subprocess
import time

CLIENT_SHA = "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", type=Path, required=True)
    parser.add_argument("--compiler", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    sources = [root / "native/qqt-features/adventure_damage_attribution.h",
               root / "native/qqt-features/adventure_damage_attribution_test.cpp",
               root / "native/qqt-features-adapted/practice_latency_install.h",
               Path(__file__).resolve()]
    pending = list(sources)
    while pending:
        path = pending.pop()
        if path.suffix not in (".h", ".cpp"):
            continue
        for relative in re.findall(r'^\s*#include\s+"([^"]+)"', path.read_text(encoding="utf-8-sig"), re.M):
            included = (path.parent / relative).resolve()
            if included.is_file() and included not in sources:
                sources.append(included)
                pending.append(included)
    assert sha(args.client) == CLIENT_SHA, "unreviewed Client.exe: refuse to execute copied instruction bytes"
    args.output.mkdir(parents=True, exist_ok=True)
    executable = args.output / "adventure-damage-attribution-x86.exe"
    before = {str(p): {"sha256": sha(p), "bytes": p.stat().st_size} for p in sources}
    environment = dict(os.environ)
    environment["PATH"] = str(args.compiler.parent) + os.pathsep + environment.get("PATH", "")
    commands = []

    def run(name, command, timeout):
        start = time.monotonic()
        result = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                env=environment, timeout=timeout)
        out, err = args.output / (name + ".stdout.log"), args.output / (name + ".stderr.log")
        out.write_bytes(result.stdout)
        err.write_bytes(result.stderr)
        commands.append({"name": name, "command": [str(x) for x in command],
                         "exit_code": result.returncode, "seconds": time.monotonic() - start,
                         "stdout": str(out), "stdout_sha256": sha(out),
                         "stderr": str(err), "stderr_sha256": sha(err)})
        return result

    compile_command = [str(args.compiler), "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror",
                       "-municode", "-Wl,--image-base,0x10000000", "-static",
                       str(sources[1]), "-o", str(executable), "-lbcrypt"]
    compiled = run("compile", compile_command, 90)
    outcome = None
    if compiled.returncode == 0:
        tested = run("native", [str(executable), str(args.client), str(args.output / "vectors")], 60)
        if tested.returncode == 0:
            outcome = json.loads(tested.stdout.decode("utf-8").splitlines()[-1])
    after = {str(p): {"sha256": sha(p), "bytes": p.stat().st_size} for p in sources}
    result = {"schema": 1, "status": "PASS" if outcome and outcome["status"] == "PASS" else "FAIL",
              "input_client": {"path": str(args.client), "sha256": CLIENT_SHA},
              "source_inputs": before, "source_drift": before != after,
              "commands": commands, "native_result": outcome,
              "executable": {"path": str(executable), "sha256": sha(executable)} if executable.exists() else None,
              "limitations": ["standalone x86 harness, not a live client or gameplay acceptance",
                              "protected-value integrity callback and NPC classification are explicit doubles",
                              "no source-game binary/PYC/installation/remote/real database is written",
                              "server ledger, wire integration and UI dispatch require separate review"],
              "game_started": False, "server_started": False, "native_wire_enabled": False}
    result["vectors"] = [{"path": str(p), "sha256": sha(p), "bytes": p.stat().st_size}
                         for p in sorted((args.output / "vectors").glob("*")) if p.is_file()]
    path = args.output / "result.json"
    path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"status": result["status"], "result": str(path), "sha256": sha(path),
                      "native_result": outcome}, ensure_ascii=True))
    raise SystemExit(0 if result["status"] == "PASS" and not result["source_drift"] else 1)


if __name__ == "__main__":
    main()
