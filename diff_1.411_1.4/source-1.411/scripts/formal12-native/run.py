"""Replay frozen formal-1.2 native fixtures using this checkout's native sources.

Only newly compiled, owned fixtures execute. Product DLLs/PYDs only compile.
No game, server, account database, network or signing key is used.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
FIX = HERE / "fixtures"


def pin(path):
    data = path.read_bytes()
    return {"bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()}


def source_matches(path, row):
    data = path.read_bytes()
    if {"bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()} == {"bytes": row["bytes"], "sha256": row["sha256"]}:
        return True
    # Git's configured text checkout conversion may change CRLF/LF only.
    # No other byte, whitespace, identity or assertion change is admitted.
    canonical = data.replace(b"\r\n", b"\n")
    return b"\r" not in canonical and hashlib.sha256(canonical).hexdigest() == row["git_text_lf_sha256"]


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--compiler", type=Path, required=True)
    ap.add_argument("--output", type=Path, required=True,
                    help="New owned output below the checkout's workspace parent")
    ap.add_argument("--groups", default="turn,health,cache,own-directory,registry",
                    help="Comma-separated turn,health,cache,own-directory,registry,products,viewer")
    args = ap.parse_args()
    groups = set(args.groups.split(","))
    if groups - {"turn", "health", "cache", "own-directory", "registry", "products", "viewer"}:
        ap.error("unknown group")
    out = args.output.absolute()
    workspace = ROOT.parent
    if os.path.commonpath([str(workspace), str(out)]) != str(workspace):
        ap.error("output must stay inside this checkout's workspace parent")
    if out.exists():
        ap.error("output must not exist")
    for parent in out.parents:
        if parent.exists() and getattr(parent.lstat(), "st_file_attributes", 0) & 0x400:
            ap.error("output ancestors must not be reparse points")
    compiler = args.compiler.resolve(strict=True)
    out.mkdir(parents=True, exist_ok=False)
    (out / "tmp").mkdir()
    env = dict(os.environ, TEMP=str(out / "tmp"), TMP=str(out / "tmp"), PYTHONDONTWRITEBYTECODE="1")
    commands = []
    source_manifest = json.loads((HERE / "production-manifest.json").read_text("utf-8"))
    fixture_manifest = json.loads((HERE / "fixture-manifest.json").read_text("utf-8"))
    inputs = source_manifest["files"] + fixture_manifest["files"]
    for row in inputs:
        assert source_matches(ROOT / row["repository_relative"], row)
    actual_input_pins = [(ROOT / row["repository_relative"], pin(ROOT / row["repository_relative"])) for row in inputs]

    def run(name, argv, expected=0):
        start = time.perf_counter()
        proc = subprocess.run([str(x) for x in argv], cwd=out, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=90)
        so, se = out / (name + ".stdout"), out / (name + ".stderr")
        so.write_bytes(proc.stdout)
        se.write_bytes(proc.stderr)
        commands.append({"name": name, "argv": [str(x) for x in argv], "exit": proc.returncode,
                         "expected_exit": expected, "seconds": time.perf_counter() - start,
                         "stdout": {"path": str(so), **pin(so)}, "stderr": {"path": str(se), **pin(se)}})
        assert proc.returncode == expected, name + ": " + proc.stderr.decode("utf-8", "replace")[-2000:]

    common = [compiler, "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror", "-static"]

    def compile_fixture(name, source, extra=(), destination=None):
        exe = destination or out / (name + ".exe")
        dep = out / (name + ".d")
        run(name + "-compile", common + list(extra) + [source, "-MMD", "-MF", dep, "-o", exe])
        return exe

    status = "FAIL"
    error = None
    try:
        if "turn" in groups:
            # Four actual turn files, no test draw/queue functions in production.
            # Preserve the original include precedence: production four, aligned
            # fixture, then R3 draw seam. Never accidentally select retail hooks.
            prod = out / "turn-production"
            prod.mkdir()
            for name in ["turn_predict.cpp", "turn_receive.cpp", "turn_state.h", "turn_route_chase.h"]:
                (prod / name).write_bytes((ROOT / "native/qqt-features-adapted" / name).read_bytes())
            includes = ["-Wno-unused-function", "-I", prod, "-I", FIX / "turn", "-I", FIX / "turn-r3"]
            for name in ["cap_probe", "vector_budget_probe"]:
                exe = compile_fixture(name, FIX / "turn" / (name + ".cpp"), includes)
                run(name, [exe])
            for name, file, modes in [
                ("faithful", "faithful-caller-with-owned-queue.cpp", ["zero", "elapsed", "warp"]),
                ("commit", "commit-window-with-owned-queue-x86.cpp", ["cut", "unknown", "scope"]),
                ("next", "single-next-owned-x86.cpp", ["normal-wrap", "malformed", "unknown-fade", "lifetime", "freed"]),
            ]:
                exe = compile_fixture(name, FIX / "turn" / file, includes)
                for mode in modes:
                    run(name + "-" + mode, [exe, mode])
            for name in ["ordinary_rounded_chord_owned_x86", "ordinary_rounded_progress_owned_x86",
                         "frame-chord-owned-x86", "closed-boundary-owned-x86"]:
                exe = compile_fixture(name, FIX / "turn-r3" / (name + ".cpp"), includes)
                run(name, [exe])
        if "health" in groups:
            for name in ["runtime_health_state_test", "health_mixed_snapshot_contract_test"]:
                exe = compile_fixture(name, FIX / "memory-health" / (name + ".cpp"),
                                      ["-I", ROOT / "native/qqt-features", "-lbcrypt", "-luser32"])
                run(name, [exe])
        if "cache" in groups:
            exe = compile_fixture("cache", FIX / "measurement-cache/memory_catalog_measurement_cache_test.cpp",
                                  ["-I", ROOT / "native/qqt-features"])
            # Keep the original counterfactual failure, not an all-exits-zero claim.
            run("cache-legacy-expected-red", [exe, "--prefix-legacy"], 23)
            run("cache-current", [exe, "--prefix-current"])
            run("cache-controls", [exe, "--cache-controls"])
        if "registry" in groups:
            exe = compile_fixture("registry", FIX / "memory-registry/memory_patch_registry_v2_test.cpp",
                                  ["-I", ROOT / "native/qqt-features", "-lbcrypt", "-luser32"])
            run("registry", [exe])
        if "own-directory" in groups:
            own, outside = out / "own-root", out / "own-outside"
            own.mkdir()
            outside.mkdir()
            (own / "inner").mkdir()
            (own / "inside.txt").write_bytes(b"OWNED")
            (own / "inner/regular.txt").write_bytes(b"OWNED")
            (outside / "secret.bin").write_bytes(b"OWNED")
            include = out / "own-projection/candidate/native/qqt-features"
            include.mkdir(parents=True)
            (include / "memory_own_directory_io.h").write_bytes((ROOT / "native/qqt-features/memory_own_directory_io.h").read_bytes())
            # Exact owned NTFS junctions only, both point to the same own fixture.
            ps = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
            quote = lambda x: "'" + str(x).replace("'", "''") + "'"
            for leaf in ["leaf-junction", "parent-junction"]:
                body = "$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path " + quote(own / leaf) + " -Target " + quote(outside) + " | Out-Null"
                run("junction-" + leaf, [ps, "-NoProfile", "-NonInteractive", "-Command", body])
            exe = compile_fixture("own-scope", FIX / "own-directory/revision-r2/owned_scope_test.cpp",
                                  ["-municode", "-ffunction-sections", "-fdata-sections", "-Wl,--gc-sections",
                                   "-I", out / "own-projection"], own / "scope-test.exe")
            run("own-scope", [exe, outside / "secret.bin"])
        if "viewer" in groups:
            scale = ROOT / "native/qqt-scale"
            fixture = out / "qqtfeatures.pyd"
            run("viewer-fixture-compile", common + ["-shared", "-DUNICODE", "-D_UNICODE",
                 FIX / "viewer/fixture.cpp", "-o", fixture])
            text = (scale / "spectator_frame.h").read_text("utf-8")
            seam = "    const std::vector<uint32_t>& Pixels() const { return pixels_; }"
            assert text.count(seam) == 1
            header = out / "viewer-test-accessor.h"
            header.write_text(text.replace(seam, seam + "\n    IDirect3DTexture8* TestView() const { return view_; }"), "utf-8")
            overlay = out / "viewer-overlay.json"
            overlay.write_text(json.dumps({"version": 0, "case-sensitive": False, "use-external-names": False,
                 "roots": [{"type": "file", "name": (scale / "spectator_frame.h").as_posix(), "external-contents": header.as_posix()}]}), "utf-8")
            exe = compile_fixture("viewer", FIX / "viewer/gpu-a03.cpp",
                 ["-DUNICODE", "-D_UNICODE", "-municode", "-DQQT_SCALE_TEST", "-ivfsoverlay", overlay,
                  "-I", scale, "-luser32", "-lgdi32", "-lbcrypt", "-lole32"])
            run("viewer", [exe, fixture])
        if "products" in groups:
            release_build = (ROOT / "CLIENT_BUILD").read_text("utf-8-sig").strip()
            assert release_build.isdigit() and 1 <= int(release_build) <= 99
            for variant, source in [("predictor", "qqt-features-adapted"), ("default", "qqt-features")]:
                run("product-" + variant, common + ["-shared", "-DUNICODE", "-D_UNICODE",
                    "-DQQT_RELEASE_BUILD=" + release_build, ROOT / "native" / source / "features.cpp",
                    "-MMD", "-MF", out / (variant + ".d"), "-o", out / (variant + ".pyd"),
                    "-luser32", "-ladvapi32", "-lbcrypt", "-lws2_32", "-liphlpapi", "-lgdiplus", "-lole32", "-lgdi32"])
            scale = ROOT / "native/qqt-scale"
            for name, source in [("d3d8", "scaler.cpp"), ("qqtrender", "render_bridge.cpp")]:
                extra = [scale / "qqt-scale-mingw.def"] if name == "d3d8" else []
                run("product-" + name, common + ["-shared", "-DUNICODE", "-D_UNICODE", "-Wl,--kill-at",
                    "-I", scale / "third_party", scale / source, scale / "window.cpp"] + extra +
                    ["-MMD", "-MF", out / (name + ".d"), "-o", out / (name + (".dll" if name == "d3d8" else ".pyd")),
                     "-luser32", "-lgdi32", "-lole32", "-luuid", "-lbcrypt"])
        status = "PASS_OWNED_FIXTURES_AND_REQUESTED_BUILD_ONLY"
    except Exception as exc:
        error = type(exc).__name__ + ": " + str(exc)
        raise
    finally:
        unchanged = all(pin(path) == before for path, before in actual_input_pins)
        (out / "result.json").write_text(json.dumps({"status": status, "error": error, "groups": sorted(groups),
            "commands": commands, "inputs_unchanged": unchanged, "compiler": {"path": str(compiler), **pin(compiler)},
            "production_DLLs_loaded": False, "game_server_remote_or_private_key_used": False,
            "profile_qualified_or_memory_penalty_enabled": False}, ensure_ascii=False, indent=2) + "\n", "utf-8")
        assert unchanged, "source drift during fixture run"


if __name__ == "__main__":
    main()
