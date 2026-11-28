#!/usr/bin/env python3
"""Window 2: execute bounded production routing functions and inspect ZIP bytes.

This is an isolated Linux/Python 3 harness, not a Windows game acceptance test.
Production files, shared Git state and player databases are never modified.
"""
from __future__ import annotations

import argparse
import ast
import contextlib
import ctypes
import hashlib
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import types
import zipfile

ROUTING_FILES = (
    "native/qqt-features/feature_commands.h",
    "native/qqt-features/adventure_notices.h",
    "scripts/feature-ui/feature_commands_fragment.py",
    "scripts/feature-ui/combine_batch_fragment.py",
    "scripts/feature-ui/adventure_progress_fragment.py",
    "scripts/feature-ui/spectator_fragment.py",
)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def cpp_function(source, signature):
    """Extract the actual balanced body, ignoring braces in comments/strings."""
    begin = source.index(signature)
    brace = source.index("{", begin)
    depth, state, escaped = 0, "code", False
    i = brace
    while i < len(source):
        char = source[i]
        pair = source[i:i + 2]
        if state == "line":
            if char == "\n":
                state = "code"
        elif state == "block":
            if pair == "*/":
                state = "code"
                i += 1
        elif state in ("'", '"'):
            if escaped:
                escaped = False
            elif char == "\\":
                escaped = True
            elif char == state:
                state = "code"
        elif pair == "//":
            state = "line"
            i += 1
        elif pair == "/*":
            state = "block"
            i += 1
        elif char in ("'", '"'):
            state = char
        elif char == "{":
            depth += 1
        elif char == "}":
            depth -= 1
            if depth == 0:
                return source[begin:i + 1]
        i += 1
    raise ValueError("unbalanced C++ function: " + signature)


class NativeFunctions:
    """Compile unmodified Allowed/Classify/IsRecord bodies; no Win32 hooks."""
    def __init__(self, root, build_dir, compiler=None):
        root = pathlib.Path(root)
        feature = (root / ROUTING_FILES[0]).read_text(encoding="utf-8-sig")
        notices = (root / ROUTING_FILES[1]).read_text(encoding="utf-8-sig")
        allowed = cpp_function(feature, "inline bool Allowed(")
        classify = cpp_function(feature, "inline int __cdecl Classify(")
        tls = feature[feature.index('inline thread_local const char* sending'):feature.index('inline int __cdecl Classify(')]
        dispatch = cpp_function(feature, "inline bool DispatchControl(")
        record = cpp_function(notices, "inline bool IsRecord(")
        source = """#include <cstdint>
#include <cstring>
#ifndef __cdecl
#define __cdecl
#endif
namespace QqtFeatureCommands {
""" + tls + allowed + "\n" + classify + "\nusing SendChat = void (*)(int,const char*);\n" + dispatch + "\n}\nnamespace QqtAdventureNotices {\n" + record + "\n}\n" + """
extern "C" int qqt_allowed(const char* text) {
    return QqtFeatureCommands::Allowed(text);
}
extern "C" int qqt_classify(const char* scope, const char* text, uint32_t whisper, uint32_t kin) {
    unsigned char context[0xc5e0] = {};
    std::memcpy(context + 0xc5b0, &whisper, 4);
    std::memcpy(context + 0xc5dc, &kin, 4);
    QqtFeatureCommands::sending = scope;
    QqtFeatureCommands::accepted = false;
    const int result = QqtFeatureCommands::Classify(context, text);
    QqtFeatureCommands::sending = nullptr;
    return result;
}
thread_local unsigned char* qqt_dispatch_context = nullptr;
static void qqt_test_sender(int, const char* text) {
    QqtFeatureCommands::Classify(qqt_dispatch_context, text);
}
extern "C" int qqt_dispatch(const char* text, uint32_t whisper, uint32_t kin) {
    unsigned char context[0xc5e0] = {}, before[0xc5e0] = {};
    std::memcpy(context + 0xc5b0, &whisper, 4);
    std::memcpy(context + 0xc5dc, &kin, 4);
    std::memcpy(before, context, sizeof(context));
    qqt_dispatch_context = context;
    const bool result = QqtFeatureCommands::DispatchControl(&qqt_test_sender, text);
    qqt_dispatch_context = nullptr;
    if (std::memcmp(context, before, sizeof(context))) return -2;
    return result ? 1 : 0;
}
extern "C" int qqt_is_record(const unsigned char* data) {
    return QqtAdventureNotices::IsRecord(data);
}
"""
        compiler = compiler or shutil.which("g++") or shutil.which("clang++")
        if not compiler:
            raise RuntimeError("C++ compiler unavailable; production predicates NOT RUN")
        build_dir = pathlib.Path(build_dir)
        self.generated = build_dir / "extracted-production-routing.cpp"
        self.generated.write_text(source, encoding="utf-8")
        library = build_dir / ("extracted-production-routing.dll" if sys.platform == 'win32' else "extracted-production-routing.so")
        self.command = [str(compiler), "-std=c++17", "-O0", "-Wall", "-Wextra", "-Werror", "-shared"]
        if sys.platform != 'win32': self.command.append("-fPIC")
        self.command += [str(self.generated), "-o", str(library)]
        run = subprocess.run(self.command, capture_output=True, text=True, timeout=60)
        self.build = {"command": self.command, "exit_code": run.returncode,
                      "stdout": run.stdout, "stderr": run.stderr,
                      "generated_source_sha256": sha256(self.generated.read_bytes())}
        if run.returncode:
            raise RuntimeError("extracted production functions failed compilation: " + run.stderr)
        self._dll_directory = os.add_dll_directory(str(pathlib.Path(compiler).resolve().parent)) if sys.platform == 'win32' else None
        self.lib = ctypes.CDLL(str(library))
        self.lib.qqt_allowed.argtypes = [ctypes.c_char_p]
        self.lib.qqt_allowed.restype = ctypes.c_int
        self.lib.qqt_classify.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint32, ctypes.c_uint32]
        self.lib.qqt_classify.restype = ctypes.c_int
        self.lib.qqt_dispatch.argtypes = [ctypes.c_char_p, ctypes.c_uint32, ctypes.c_uint32]
        self.lib.qqt_dispatch.restype = ctypes.c_int
        self.lib.qqt_is_record.argtypes = [ctypes.c_void_p]
        self.lib.qqt_is_record.restype = ctypes.c_int

    @staticmethod
    def encoded(value):
        return None if value is None else value.encode("gbk")

    def allowed(self, text):
        return bool(self.lib.qqt_allowed(self.encoded(text)))

    def classify(self, text, scope=None, whisper=0, kin=0):
        return self.lib.qqt_classify(self.encoded(scope), self.encoded(text), whisper, kin)

    def dispatch(self, text, whisper=0, kin=0):
        return self.lib.qqt_dispatch(self.encoded(text), whisper, kin)

    def record(self, message, source=0, identity=0x4000, declared_size=None):
        import struct
        payload = message.encode("ascii")
        data = bytearray(0x40e)
        struct.pack_into("<H", data, 4, len(payload) if declared_size is None else declared_size)
        data[6:6 + len(payload)] = payload
        struct.pack_into("<II", data, 0x406, source, identity)
        buffer = ctypes.create_string_buffer(bytes(data))
        return bool(self.lib.qqt_is_record(buffer))


def load_function_definitions(path, namespace):
    """Execute the exact FunctionDef ASTs, with explicit game API test doubles."""
    path = pathlib.Path(path)
    tree = ast.parse(path.read_text(encoding="utf-8-sig"), filename=str(path))
    functions = [node for node in tree.body if isinstance(node, ast.FunctionDef)]
    module = ast.Module(body=functions, type_ignores=[])
    exec(compile(module, str(path), "exec"), namespace)


class RoutingFixture:
    def __init__(self, root, native):
        self.native = native
        self.account = 10001
        self.now = 1000.0
        self.whisper, self.kin = 99, 1
        self.trace = []
        self.feature_available = True
        self.flip_on_whisper_reset = False
        self.switch_before_control_send = False
        self.fail_send = False
        self.module = types.ModuleType("qqtfeatures")
        self.module.feature_command = self.send_feature
        self.module.feature_command_preserve_chat = self.send_feature
        self.module.combine_batch_ready = lambda: True
        self.widgets = {"UI.shop.qqtCombine.quantity": "2"}
        self.ns = {
            "long": int, "GetLocalUin": lambda: self.account,
            "qqtCombineTime": types.SimpleNamespace(time=lambda: self.now),
            "qqtCombineNative": self.module,
            "qqtCombineState": {"serial": 0, "pending": None},
            "qqtCombineDialog": "UI.shop.qqtCombine",
            "qqtCombineSelection": {"product": 31001, "name": "fixture recipe", "maximum": 10, "materials": []},
            "qqtCombinePreviewText": None,
            "composeItemID": -1,
            "Win_GetText": lambda key: self.widgets.get(key, ""),
            "Win_SetText": lambda key, value, *args: self.widgets.__setitem__(key, value),
            "Win_EnableWidget": lambda *args: None,
            "Win_Timer": lambda *args: None,
            "SetWisperPlayer": self.reset_whisper,
            "SectionChat": self.section_chat,
        }
        root = pathlib.Path(root)
        load_function_definitions(root / ROUTING_FILES[2], self.ns)
        load_function_definitions(root / ROUTING_FILES[3], self.ns)
        load_function_definitions(root / ROUTING_FILES[4], self.ns)
        load_function_definitions(root / ROUTING_FILES[5], self.ns)
        control = self.ns['qqtSendFeatureCommand']
        def maybe_switch_account(*args):
            if self.switch_before_control_send: self.account = 20002
            return control(*args)
        self.ns['qqtSendFeatureCommand'] = maybe_switch_account
        # This fixture verifies control routing only. Retail inventory list
        # refresh and modal delivery are exercised by test-combine-batch-python23.
        self.ns["qqtCombineReadSelection"] = lambda: self.ns["qqtCombineSelection"]

    def drain(self, messages):
        messages = iter(messages)
        self.ns["qqtNativeFeatures"] = types.SimpleNamespace(adventure_notice=lambda: next(messages, ""))
        self.ns["qqtAdventureNoticeBuiltins"] = types.SimpleNamespace(
            qqtReceiveCombineBatch=self.ns["qqtReceiveCombineBatch"])
        for name in ("qqtReceiveFriendTrack", "qqtReceiveSpectator", "qqtReceiveAdventureProgress", "qqtReceiveAdventureTier"):
            self.ns[name] = lambda *args: 0
        self.ns["qqtDrainAdventureNotices"]()

    @contextlib.contextmanager
    def activate(self):
        original = sys.modules.get("qqtfeatures")
        sys.modules["qqtfeatures"] = self.module
        try:
            yield self
        finally:
            if original is None:
                sys.modules.pop("qqtfeatures", None)
            else:
                sys.modules["qqtfeatures"] = original

    def reset_whisper(self, player, name):
        self.whisper = player
        if self.flip_on_whisper_reset:
            self.account = 20002
        self.trace.append({"api": "reset_whisper", "account": self.account})

    def section_chat(self, route, command):
        # /kinchat off is recorded separately; this harness does not assert
        # its internal legacy parser timing or send a real network packet.
        if command == "/kinchat off":
            self.kin = 0
            self.trace.append({"api": "legacy_kin_selector", "command": command})
            return
        classification = self.native.classify(command, whisper=self.whisper, kin=self.kin)
        self.trace.append({"api": "ordinary_SectionChat", "command": command,
                           "account": self.account, "production_classification": classification})

    def send_feature(self, in_room, command):
        allowed = self.native.allowed(command)
        self.trace.append({"api": "feature_command", "command": command,
                           "account": self.account, "allowed": allowed})
        if self.fail_send or not allowed:
            return 0
        classification = self.native.dispatch(command, whisper=self.whisper, kin=self.kin)
        self.trace[-1]["production_classification"] = classification
        return int(classification == 1)

    def start(self):
        with self.activate():
            self.ns["qqtCombineStart"]()


def inspect_archive(path, expected=None):
    """Read actual member bytes; manifest labels alone never mean inclusion."""
    path = pathlib.Path(path)
    expected = expected or {}
    output = {"path": str(path.resolve()), "level": "package_bytes_only",
              "members": [], "errors": []}
    seen = set()
    with zipfile.ZipFile(path) as archive:
        for info in archive.infolist():
            name = info.filename.replace("\\", "/")
            parts = pathlib.PurePosixPath(name).parts
            if name.startswith("/") or ".." in parts or (parts and ":" in parts[0]) or name in seen:
                output["errors"].append({"member": name, "reason": "unsafe_or_duplicate_member"})
            seen.add(name)
        for name, wanted_sha in expected.items():
            try:
                digest = hashlib.sha256()
                with archive.open(name) as stream:
                    for block in iter(lambda: stream.read(1024 * 1024), b""):
                        digest.update(block)
                actual = digest.hexdigest()
                output["members"].append({"member": name, "sha256": actual,
                                          "matches_expected": actual == wanted_sha})
                if actual != wanted_sha:
                    output["errors"].append({"member": name, "reason": "hash_mismatch"})
            except (KeyError, zipfile.BadZipFile) as error:
                output["errors"].append({"member": name, "reason": type(error).__name__})
    output["inventory_count"] = len(seen)
    output["checked_expected_count"] = len(expected)
    output["gameplay_pass"] = False
    return output


def source_manifest(root):
    root = pathlib.Path(root)
    return [{"path": rel, "bytes": (root / rel).stat().st_size,
             "sha256": sha256((root / rel).read_bytes())} for rel in ROUTING_FILES]


def routing_observation(root):
    root = pathlib.Path(root).resolve()
    before = source_manifest(root)
    with tempfile.TemporaryDirectory(prefix="qqt-web-routing-") as directory:
        native = NativeFunctions(root, directory)
        normal = RoutingFixture(root, native)
        normal.start()
        race = RoutingFixture(root, native)
        race.switch_before_control_send = True
        race.start()
        output = {
            "source_root": str(root), "source_files": before,
            "level": "executed_production_function_bodies_with_game_api_doubles",
            "runtime": "Linux C++17 and Python 3; Python long mapped to int",
            "build": native.build,
            "normal_combine_trace": normal.trace,
            "account_switch_trace": race.trace,
            "combine_allowlisted": native.allowed("/qqt combine 31001 2 " + "a" * 32),
            "ordinary_typed_command_classification": native.classify("/qqt combine 31001 2 " + "a" * 32),
            "source_unchanged": before == source_manifest(root),
            "windows_game_tested": False, "python23_tested": False,
            "network_tested": False, "real_player_data_used": False,
        }
    return output


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-root", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--client-zip")
    parser.add_argument("--expected-members", help="JSON map of exact ZIP member -> SHA256")
    args = parser.parse_args()
    report = {"schema_version": 1, "routing": routing_observation(args.source_root),
              "full_functional_acceptance": "NOT_RUN"}
    if args.client_zip:
        expected = json.loads(pathlib.Path(args.expected_members).read_text()) if args.expected_members else {}
        report["archive"] = inspect_archive(args.client_zip, expected)
    pathlib.Path(args.output).write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"report": args.output, "combine_allowlisted": report["routing"]["combine_allowlisted"],
                      "full_functional_acceptance": report["full_functional_acceptance"]}, ensure_ascii=False))


if __name__ == "__main__":
    main()
