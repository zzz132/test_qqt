"""Execute the pinned x86 Client player-field check in an owned offline process.

The native cell check, rectangle getter and x87 CRT are actual instructions.
Scene/roster/region objects and the CALL writer are explicit local fixtures.
No game process, installation, server or real player data is changed.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time

CLIENT_SHAS = {
    # All 9 CopyCode ranges match dd27a8b2; region-fix/fixture-pin-proof.json.
    "7c82f5cb8eccc19451b91a525a4a6e4fe8e8eb22616b6510978caca90c27483a",
    "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68",
    "400729e4f37fd64acd4584b9a835f148dd63fdc62f4ca3116509fcd0d4570027",
}


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", required=True, type=Path)
    parser.add_argument("--compiler", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    inputs = [root / "native/qqt-features/adventure_player_regions.h",
              root / "native/qqt-features/adventure_player_regions_test.cpp", Path(__file__).resolve()]
    client_sha = sha(args.client)
    assert client_sha in CLIENT_SHAS, "Unreviewed Client.exe; refuse to execute instruction bytes"
    args.output.mkdir(parents=True, exist_ok=True)
    before = {str(path): sha(path) for path in inputs}
    executable = args.output / "adventure-player-regions-x86.exe"
    env = dict(os.environ)
    env["PATH"] = str(args.compiler.parent) + os.pathsep + env.get("PATH", "")
    commands = []

    def run(name, command, timeout):
        started = time.monotonic()
        done = subprocess.run([str(item) for item in command], capture_output=True, env=env, timeout=timeout)
        for stream, content in (("stdout", done.stdout), ("stderr", done.stderr)):
            (args.output / (name + "." + stream + ".log")).write_bytes(content)
        commands.append(dict(name=name, command=[str(item) for item in command],
                             exit_code=done.returncode, seconds=time.monotonic() - started))
        return done

    compiled = run("compile", [args.compiler, "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror",
                               "-static", "-municode", "-Wl,--image-base,0x370000,--disable-dynamicbase",
                               inputs[1], "-o", executable], 90)
    outcome = None
    if compiled.returncode == 0:
        tested = run("native", [executable, args.client], 30)
        if tested.returncode == 0:
            outcome = json.loads(tested.stdout.decode("utf-8").splitlines()[-1])
    after = {str(path): sha(path) for path in inputs}
    result = dict(status="PASS" if outcome and outcome.get("status") == "PASS" and before == after else "FAIL",
                  input_client=dict(path=str(args.client), sha256=client_sha),
                  source_inputs=before, source_drift=before != after, commands=commands,
                  native_result=outcome, executable_sha256=sha(executable) if executable.exists() else None,
                  limitations=["owned standalone x86 process; not an actual map/gameplay acceptance",
                               "scene objects, begin roster, movement actor and CALL writer are fixtures",
                               "native cell boundary routine is executed; caller terrain/bubble collisions are not"],
                  game_started=False, server_started=False, product_files_written=False)
    destination = args.output / "result.json"
    destination.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(dict(status=result["status"], result=str(destination), native_result=outcome)))
    raise SystemExit(0 if result["status"] == "PASS" else 1)


if __name__ == "__main__":
    main()
