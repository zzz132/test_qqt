#!/usr/bin/env python3
"""Bounded Windows controls for the current ordinary receive diagnostics.

Only newly built own producers are observed. No Hooks executable, game DLL,
provider, process memory, historical source, installation or deployment is used.
The output must be a new absolute directory outside this source tree.

Example:
  python scripts/test-ordinary-receive-progress.py --toolchain-dir C:/llvm/bin \
      --output C:/test-results/new-run --suite receive-progress
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import queue
import subprocess
import sys
import threading
import time


REPO = Path(__file__).resolve().parent.parent
FLAG = "QQT_RECEIVE_CALL_PROGRESS_OBSERVE"
COMPILE_TIMEOUT = 60
RUN_TIMEOUT = 15
READY_TIMEOUT = 5
CHILD_EXIT_TIMEOUT = 5
TEST_PATHS = {
    "core": "native/qqt-udp-recovery/receive_call_progress_core_test.cpp",
    "terminal": "native/qqt-udp-recovery/receive_call_progress_terminal_contention_test.cpp",
    "own": "native/qqt-udp-recovery/receive_call_progress_observation_test.cpp",
    "relay-unwind": "native/qqt-peer-transport/relay_compression_unwind_test.cpp",
    "stage-unwind": "native/qqt-adventure-security/adapter_unwind_test.cpp",
}


class TestFailure(RuntimeError):
    pass


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def create_file(path, data):
    with Path(path).open("xb") as stream:
        stream.write(data)


def json_events(data):
    return [json.loads(line) for line in data.decode("utf-8-sig").splitlines()
            if line.startswith("{")]


def child_environment(value=None):
    env = dict(os.environ)
    env.pop(FLAG, None)
    if value is not None:
        env[FLAG] = value
    return env


def require(value, message):
    if not value:
        raise TestFailure(message)


def arguments():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--toolchain-dir", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--suite", required=True,
                        choices=("receive-progress", "relay-unwind", "stage-unwind", "all"))
    args = parser.parse_args()
    if os.name != "nt":
        parser.error("These own-process controls require Windows.")
    if not args.toolchain_dir.is_absolute() or not args.toolchain_dir.is_dir():
        parser.error("--toolchain-dir must be an existing absolute directory.")
    args.toolchain_dir = args.toolchain_dir.resolve()
    for prefix in ("i686", "x86_64"):
        path = args.toolchain_dir / (prefix + "-w64-mingw32-clang++.exe")
        if not path.is_file():
            parser.error("Missing existing compiler: " + str(path))
    if not args.output.is_absolute():
        parser.error("--output must be an absolute, new directory outside the source tree.")
    args.output = args.output.resolve()
    if args.output.exists() or args.output.is_relative_to(REPO):
        parser.error("--output must not exist and must be outside the source tree.")
    return args


class Harness:
    def __init__(self, args):
        self.args = args
        self.output = args.output
        self.output.mkdir(parents=True, exist_ok=False)
        for name in ("logs", "bin", "deps"):
            (self.output / name).mkdir()
        self.records = []
        self.cases = []
        self.counter = 0
        self.inputs = {}
        self.started = time.monotonic()
        self.binaries = {}
        self.status = "RUNNING"
        self.error = None
        self.environment_before = os.environ.get(FLAG)
        self.result_path = self.output / "result.json"
        for name in TEST_PATHS.values():
            self.capture_input(REPO / name)
        self.capture_input(Path(__file__))
        for prefix in ("i686", "x86_64"):
            self.capture_input(args.toolchain_dir / (prefix + "-w64-mingw32-clang++.exe"))
        if args.suite in ("receive-progress", "all"):
            for name in ("receive_call_progress.h", "receive_call_progress_core.h",
                         "socket_observation_read.cpp", "socket_snapshot_channel.h",
                         "socket_receive_facts.h", "socket_capacity_snapshot.h",
                         "socket_registration_snapshot.h", "socket_registration_facts.h"):
                self.capture_input(REPO / "native/qqt-udp-recovery" / name)
        if args.suite in ("relay-unwind", "all"):
            for name in ("relay_compression.h", "relay_codec.h", "wire.h"):
                self.capture_input(REPO / "native/qqt-peer-transport" / name)
        if args.suite in ("stage-unwind", "all"):
            for name in ("adapter.h", "secure_next_map.h"):
                self.capture_input(REPO / "native/qqt-adventure-security" / name)
        self.save()

    def capture_input(self, path):
        path = path.resolve()
        require(path.is_file(), "Required input missing: " + str(path))
        key = str(path)
        value = {"sha256": sha(path), "bytes": path.stat().st_size}
        if key in self.inputs:
            require(self.inputs[key] == value, "Input changed: " + key)
        else:
            self.inputs[key] = value

    def save(self):
        result = {
            "schema": "qqt.ordinary_receive_regression.v1",
            "status": self.status, "suite": self.args.suite,
            "repo": str(REPO), "output": str(self.output),
            "toolchainDirectory": str(self.args.toolchain_dir),
            "elapsedSeconds": round(time.monotonic() - self.started, 3),
            "skip": 0, "error": self.error,
            "commands": self.records, "cases": self.cases, "inputs": self.inputs,
            "limitations": [
                "Only current source green controls; no historical or candidate header overlay.",
                "Reader targets only the exact own producer started by this runner.",
                "No Hooks execution, game/MFC DLL loading, NativeStage/provider/oracle/VM, installation or deployment.",
                "Positive own controls do not establish game application or incident recovery.",
            ],
        }
        self.result_path.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n",
                                    encoding="utf-8")

    def reserve_logs(self, name):
        self.counter += 1
        stem = "{:03d}-{}".format(self.counter, name)
        return (self.output / "logs" / (stem + ".stdout.log"),
                self.output / "logs" / (stem + ".stderr.log"))

    def record(self, name, argv, code, expected, elapsed, stdout, stderr,
               logs, **extra):
        create_file(logs[0], stdout)
        create_file(logs[1], stderr)
        row = {
            "name": name, "argv": [str(arg) for arg in argv], "cwd": str(self.output),
            "exitCode": code, "expectedExitCode": expected, "pass": code == expected,
            "elapsedSeconds": round(elapsed, 3),
            "stdout": str(logs[0]), "stdoutSha256": sha(logs[0]),
            "stderr": str(logs[1]), "stderrSha256": sha(logs[1]),
            "executableSha256": sha(argv[0]),
        }
        row.update(extra)
        self.records.append(row)
        self.save()
        return row

    def run(self, name, argv, expected=0, env=None, timeout=RUN_TIMEOUT):
        argv = [str(arg) for arg in argv]
        logs = self.reserve_logs(name)
        start = time.monotonic()
        timed_out = False
        try:
            done = subprocess.run(argv, cwd=self.output, capture_output=True,
                                  timeout=timeout, env=env, shell=False)
            code, stdout, stderr = done.returncode, done.stdout, done.stderr
        except subprocess.TimeoutExpired as exc:
            timed_out = True
            code, stdout, stderr = "TIMEOUT", exc.stdout or b"", exc.stderr or b""
        except OSError as exc:
            code, stdout, stderr = "START_FAILED", b"", str(exc).encode("utf-8")
        self.record(name, argv, code, expected, time.monotonic()-start, stdout, stderr,
                    logs, timeoutSeconds=timeout, timedOut=timed_out)
        require(code == expected, "Unexpected command exit: {} = {} (expected {})".format(name, code, expected))
        return stdout

    def case(self, name, function):
        before = len(self.records)
        try:
            function()
        except Exception as exc:
            self.cases.append({"name": name, "status": "FAIL", "error": repr(exc),
                               "commandCount": len(self.records)-before})
            self.save()
            raise
        self.cases.append({"name": name, "status": "PASS",
                           "commandCount": len(self.records)-before})
        self.save()

    def build(self, arch, name, source, libraries, unicode=False):
        compiler = self.args.toolchain_dir / ("i686-w64-mingw32-clang++.exe" if arch == "x86"
                                               else "x86_64-w64-mingw32-clang++.exe")
        exe = self.output / "bin" / (name + "-" + arch + ".exe")
        dep = self.output / "deps" / (name + "-" + arch + ".d")
        self.capture_input(source)
        argv = [compiler, "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror", "-Wpedantic",
                "-static", "-Wl,--no-insert-timestamp", "-MMD", "-MF", dep,
                "-iquote", REPO / "native/qqt-udp-recovery",
                "-iquote", REPO / "native/qqt-peer-transport", source]
        if unicode:
            argv.append("-municode")
        argv += ["-o", exe] + ["-l" + library for library in libraries]
        self.run("compile-" + name + "-" + arch, argv, timeout=COMPILE_TIMEOUT)
        require(exe.is_file() and dep.is_file(), "Compiler did not create expected artifacts")
        self.binaries[arch, name] = exe
        # Read the compiler's ordinary source dependency list, not the project
        # tree. Make escapes are limited to whitespace/backslashes in paths.
        joined = dep.read_text(encoding="utf-8").replace("\\\n", " ").replace("\\\r\n", " ")
        body = joined.split(": ", 1)[1]
        words, word, at = [], [], 0
        while at < len(body):
            char = body[at]
            if char == "\\" and at+1 < len(body) and (body[at+1].isspace() or body[at+1] in "\\#$"):
                at += 1
                word.append(body[at])
            elif char.isspace():
                if word:
                    words.append("".join(word))
                    word = []
            else:
                word.append(char)
            at += 1
        if word:
            words.append("".join(word))
        for value in words:
            path = Path(value).resolve()
            if path.is_relative_to(REPO):
                self.capture_input(path)
        self.save()

    def finish(self):
        for value, expected in self.inputs.items():
            require(sha(value) == expected["sha256"], "Input drift during run: " + value)
        require(os.environ.get(FLAG) == self.environment_before, "Runner environment changed")
        require(self.records and all(row["pass"] for row in self.records), "Command set is empty or contains failure")
        require(self.cases and all(row["status"] == "PASS" for row in self.cases), "Test selection is empty or contains failure")
        artifacts = [{"path": str(path.relative_to(self.output)), "bytes": path.stat().st_size,
                      "sha256": sha(path)} for path in sorted(self.output.rglob("*"))
                     if path.is_file() and path != self.result_path]
        create_file(self.output / "artifact-manifest.json",
                    (json.dumps({"artifacts": artifacts}, ensure_ascii=False, indent=2)+"\n").encode("utf-8"))
        self.status = "PASS"
        self.save()


class Producer:
    """Only this Popen's child may be queried, signalled via stdin or killed."""

    def __init__(self, harness, arch, mode, name=None):
        self.h = harness
        self.name = name or ("producer-" + arch + "-" + mode)
        self.argv = [str(harness.binaries[arch, "own"]), mode]
        self.logs = harness.reserve_logs(self.name)
        self.started = time.monotonic()
        self.readyline = b""
        self.termination = None
        self.closed = False
        self.child = subprocess.Popen(self.argv, cwd=harness.output, stdin=subprocess.PIPE,
                                      stdout=subprocess.PIPE, stderr=subprocess.PIPE, shell=False,
                                      env=child_environment("1" if mode == "live" else None))
        try:
            mailbox = queue.Queue(maxsize=1)
            reader = threading.Thread(target=lambda: mailbox.put(self.child.stdout.readline()), daemon=True)
            reader.start()
            self.readyline = mailbox.get(timeout=READY_TIMEOUT)
            reader.join(timeout=1)
            require(not reader.is_alive(), "Own producer ready reader did not finish")
            self.ready = json.loads(self.readyline)
            require(self.ready.get("ready") is True and self.ready.get("pid") == self.child.pid,
                    "Unexpected own producer identity")
            require(isinstance(self.ready.get("created"), str) and self.ready["created"].isdigit(),
                    "Own producer did not report exact creation identity")
        except Exception:
            self.close(force=True)
            raise

    def send(self, command):
        require(self.child.poll() is None, "Own producer unexpectedly exited before command")
        self.child.stdin.write(command.encode("ascii") + b"\n")
        self.child.stdin.flush()

    def close(self, force=False):
        if self.closed:
            return
        self.closed = True
        if force and self.child.poll() is None:
            self.termination = "OwnProducerReadyFailure"
            self.child.kill()
        elif self.child.poll() is None:
            try:
                self.send("exit")
            except (BrokenPipeError, OSError):
                pass
        try:
            out, err = self.child.communicate(timeout=CHILD_EXIT_TIMEOUT)
        except subprocess.TimeoutExpired:
            self.termination = "OwnProducerExitTimeout"
            self.child.kill()
            out, err = self.child.communicate(timeout=CHILD_EXIT_TIMEOUT)
        code = self.child.returncode
        self.h.record(self.name, self.argv, code, 0, time.monotonic()-self.started,
                      self.readyline+out, err, self.logs, ownProducerPid=self.child.pid,
                      termination=self.termination)
        require(code == 0 and self.termination is None, "Own producer did not exit cleanly: " + self.name)


def pair(h, arch, mode, channel, expected=0, duration=0, age=15000, created=None):
    producer = Producer(h, arch, mode)
    try:
        argv = [h.binaries[arch, "reader"], "--pid", producer.child.pid,
                "--image", producer.argv[0], "--created", created or producer.ready["created"],
                "--channel", channel, "--duration-ms", duration, "--poll-ms", 50,
                "--max-age-ms", age]
        data = h.run("cli-" + arch + "-" + mode + "-" + channel, argv, expected)
        events = json_events(data)
        rows = [row for row in events if row.get("event") in
                ("receive_call_progress_read", "socket_observation_read", "socket_registration_read")]
        return events, rows
    finally:
        producer.close()


def transition(h, arch, stop):
    producer = Producer(h, arch, "valid", "transition-producer-" + arch + ("-stop" if stop else "-exit"))
    child = None
    name = "transition-" + arch + ("-stop" if stop else "-exit")
    argv = [str(h.binaries[arch, "reader"]), "--pid", str(producer.child.pid),
            "--image", producer.argv[0], "--created", producer.ready["created"],
            "--channel", "receive-progress", "--duration-ms", "2500", "--poll-ms", "50"]
    logs = h.reserve_logs(name)
    started = time.monotonic()
    timed_out = False
    try:
        child = subprocess.Popen(argv, cwd=h.output, stdout=subprocess.PIPE,
                                 stderr=subprocess.PIPE, shell=False)
        time.sleep(0.2)
        producer.send("stop" if stop else "exit")
        try:
            out, err = child.communicate(timeout=5)
            code = child.returncode
        except subprocess.TimeoutExpired:
            timed_out = True
            child.kill()  # This exact own Reader only.
            out, err = child.communicate(timeout=5)
            code = "TIMEOUT"
        h.record(name, argv, code, 5, time.monotonic()-started, out, err, logs,
                 timeoutSeconds=5, timedOut=timed_out)
        rows = [row for row in json_events(out) if row.get("event") == "receive_call_progress_read"]
        status = "Stopped" if stop else "ProducerExited"
        require(code == 5 and any(row["status"] == status for row in rows),
                "Missing expected own transition: " + status)
        require(all(not row["countersPresented"] and not row["calls"] for row in rows
                    if row["status"] in ("Stopped", "ProducerExited")), "Transition exposed old current facts")
    finally:
        if child is not None and child.poll() is None:
            child.kill()
            child.communicate(timeout=5)
        producer.close()


def receive_progress(h, arch):
    own = h.binaries[arch, "own"]
    for label, value in (("off", None), ("unknown", "true"), ("unknown-space", "1 "),
                         ("on", "1"), ("fail-pin", "1"), ("fail-allocation", "1"),
                         ("fail-publisher", "1"), ("fail-thread", "1"), ("stop-with-live-trace", "1")):
        def lifecycle(label=label, value=value):
            data = h.run("lifecycle-"+arch+"-"+label, [own, "lifecycle", label], env=child_environment(value))
            events = json_events(data)
            require(events and events[-1].get("status") == "PASS" and events[-1].get("skip") == 0,
                    "Lifecycle selection produced no successful assertions")
            require(events[-1].get("assertions", 0) > 0, "Empty lifecycle test")
        h.case("lifecycle-"+arch+"-"+label, lifecycle)
    def core():
        events = json_events(h.run("core-"+arch, [h.binaries[arch, "core"]]))
        require(events and events[-1].get("cases") == 6 and events[-1].get("assertions", 0) > 0
                and events[-1].get("skip") == 0, "Core tests missing assertions")
    h.case("core-contract-"+arch, core)
    def terminal():
        data = h.run("terminal-"+arch, [h.binaries[arch, "terminal"]])
        require(b"PASS terminal contention recovery" in data, "Terminal recovery assertion missing")
    h.case("terminal-contention-"+arch, terminal)
    def clock():
        events = json_events(h.run("sample-completion-"+arch, [own, "sample-completion"]))
        require(events and events[-1].get("case") == "real_clock_capture_completion"
                and events[-1].get("assertions", 0) > 0, "Clock assertions missing")
    h.case("sample-completion-"+arch, clock)
    for mode, channel, expected in (("receive1", "receive", "ValidRSV1"),
                                    ("receive2", "receive", "ValidRSV2"),
                                    ("registration1", "registration", "ValidRSO1"),
                                    ("registration2", "registration", "ValidRSO2")):
        def legacy(mode=mode, channel=channel, expected=expected):
            _, rows = pair(h, arch, mode, channel)
            require(len(rows) == 1 and rows[0]["countersPresented"]
                    and rows[0]["payloadValidation"] == expected, "Legacy ABI changed: " + expected)
        h.case("legacy-"+arch+"-"+mode, legacy)
    def valid():
        _, rows = pair(h, arch, "valid", "receive-progress", duration=200)
        first = next(row for row in rows if row["countersPresented"])
        item = first["calls"][0]
        require(item["socket"] == "18446744073709551000" and item["callId"] == "9007199254740995",
                "64-bit identity lost precision")
        require(all(isinstance(first[key], str) for key in ("scope", "lastCallId", "acceptedBegins")),
                "64-bit identity/counter is not a JSON string")
        require(any(row["sequenceState"] == "Repeated" and not row["countersPresented"]
                    and not row["calls"] for row in rows), "Repeated sequence became a new current sample")
    h.case("valid-identity-repeated-"+arch, valid)
    for mode, expected in (("bad-length", "BadProgressLength"), ("bad-shape", "BadProgressShape"),
                           ("bad-time", "BadProgressTimestamp"), ("bad-source", "BadProgressSourceTick"),
                           ("empty-row", "BadProgressEmptyRow"), ("duplicate-id", "BadProgressIdentity")):
        def invalid(mode=mode, expected=expected):
            _, rows = pair(h, arch, mode, "receive-progress", 4)
            require(rows and rows[0]["payloadValidation"] == expected
                    and not rows[0]["countersPresented"] and not rows[0]["calls"],
                    "Invalid sample exposed current facts: " + mode)
        h.case("negative-"+arch+"-"+mode, invalid)
    def wrong_schema():
        events, rows = pair(h, arch, "wrong-schema", "receive-progress", 4)
        require(rows and rows[0]["status"] == "BadSchema" and not rows[0]["calls"], "Wrong schema accepted")
        require(not any(row.get("event") == "reader_legacy_open_failed" for row in events), "Progress channel fell back")
    h.case("wrong-schema-"+arch, wrong_schema)
    def stale():
        _, rows = pair(h, arch, "stale", "receive-progress", 3, age=1)
        require(rows and rows[0]["status"] == "Stale" and not rows[0]["countersPresented"]
                and not rows[0]["calls"], "Stale sample exposed current facts")
    h.case("stale-"+arch, stale)
    def wrong_channel():
        events, _ = pair(h, arch, "valid", "registration", 1)
        require(events and events[0]["event"] == "reader_open_failed"
                and not events[0]["countersPresented"], "Wrong channel was not isolated")
    h.case("wrong-channel-"+arch, wrong_channel)
    def lower_bounds():
        _, rows = pair(h, arch, "lower-bounds", "receive-progress")
        require(rows and rows[0]["incomplete"]
                and rows[0]["calls"][0]["nativeReturned"] > rows[0]["calls"][0]["nativeStarted"],
                "Loss-aware counter lower bounds rejected")
    h.case("lower-bounds-"+arch, lower_bounds)
    def lost_end():
        _, rows = pair(h, arch, "lost-end", "receive-progress")
        require(rows and rows[0]["incomplete"] and rows[0]["normalExitBoundaries"] == "0", "Lost end fabricated a normal exit")
        item = rows[0]["calls"][0]
        require(item["phase"] == "ExitResultUnknown" and item["phaseTick"] is None
                and item["exitTick"] is None and item["finalResult"] is None, "Lost end fabricated time/result")
    h.case("lost-end-"+arch, lost_end)
    def live():
        _, rows = pair(h, arch, "live", "receive-progress", duration=1200)
        require(sum(row["countersPresented"] for row in rows) >= 2
                and all(row["gameApplication"] == "Unknown" for row in rows), "Independent own publication did not continue")
    h.case("independent-publication-"+arch, live)
    def identity():
        events, _ = pair(h, arch, "valid", "receive-progress", 1, created="1")
        require(events and events[0]["status"] == "IdentityMismatch", "Wrong creation identity accepted")
    h.case("wrong-creation-"+arch, identity)
    h.case("producer-exit-"+arch, lambda: transition(h, arch, False))
    h.case("producer-stop-"+arch, lambda: transition(h, arch, True))


def main():
    args = arguments()
    harness = None
    try:
        harness = Harness(args)
        for arch in ("x86", "x64"):
            if args.suite in ("receive-progress", "all"):
                for name in ("core", "terminal", "own"):
                    harness.build(arch, name, REPO/TEST_PATHS[name], ("ws2_32", "advapi32"))
                harness.build(arch, "reader", REPO/"native/qqt-udp-recovery/socket_observation_read.cpp",
                              ("ws2_32", "advapi32"), unicode=True)
            if args.suite in ("relay-unwind", "all"):
                harness.build(arch, "relay-unwind", REPO/TEST_PATHS["relay-unwind"], ("ws2_32", "bcrypt"))
            if args.suite in ("stage-unwind", "all"):
                harness.build(arch, "stage-unwind", REPO/TEST_PATHS["stage-unwind"], ("bcrypt",))
        for arch in ("x86", "x64"):
            if args.suite in ("receive-progress", "all"):
                receive_progress(harness, arch)
            if args.suite in ("relay-unwind", "all"):
                def relay(arch=arch):
                    events = json_events(harness.run("relay-unwind-"+arch, [harness.binaries[arch, "relay-unwind"]]))
                    summary = [row for row in events if row.get("summary")]
                    require(len(summary) == 1 and summary[0].get("cases") == 12
                            and summary[0].get("passed") == 12 and summary[0].get("failed") == 0
                            and summary[0].get("assertions") == 150 and summary[0].get("skip") == 0,
                            "Relay unwind suite did not execute the complete current-source green assertions")
                harness.case("relay-unwind-"+arch, relay)
            if args.suite in ("stage-unwind", "all"):
                def stage(arch=arch):
                    events = json_events(harness.run("stage-unwind-"+arch, [harness.binaries[arch, "stage-unwind"]]))
                    summary = [row for row in events if row.get("summary")]
                    expected = {
                        "cases": 18, "passed": 18, "failed": 0,
                        "assertions": 739, "assertionFailures": 0, "skip": 0,
                        "selectedAllocationSites": 12, "faultCases": 12, "observedBadAlloc": 12,
                        "forcedOwnLockCleanup": 0, "remainingAlgorithms": 0, "remainingKeys": 0,
                    }
                    require(len(summary) == 1 and all(summary[0].get(key) == value
                            for key, value in expected.items()),
                            "Stage unwind suite did not execute the complete current-source green assertions")
                harness.case("stage-unwind-"+arch, stage)
        harness.finish()
        print(json.dumps({"status": harness.status, "suite": args.suite,
                          "cases": len(harness.cases), "commands": len(harness.records), "skip": 0,
                          "result": str(harness.result_path), "sha256": sha(harness.result_path)}))
        return 0
    except Exception as exc:
        if harness is not None:
            harness.status = "FAIL"
            harness.error = repr(exc)
            harness.save()
            print(json.dumps({"status": "FAIL", "error": repr(exc), "skip": 0,
                              "result": str(harness.result_path), "sha256": sha(harness.result_path)}), file=sys.stderr)
        else:
            print("Setup failure: " + repr(exc), file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
