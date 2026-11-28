"""Run only an extracted release server, with private data and loopback ports.

No game client, launcher GUI, live database, or TAS process is opened. The only
process started here is stopped through its PID-specific Windows stop event.
All generated files stay under --output. The extracted package is read-only.
"""
import argparse
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import sqlite3
import subprocess
import sys
import time
import traceback
import urllib.request


def require(value, message):
    if not value:
        raise RuntimeError(message)


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8-sig"))


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def digest(path):
    with path.open("rb") as stream:
        result = hashlib.file_digest(stream, "sha256")
    return result.hexdigest()


def snapshot(root):
    return {p.relative_to(root).as_posix(): digest(p)
            for p in root.rglob("*") if p.is_file()}


def resolve_package_path(base, value, package):
    path = (base / value).resolve() if not Path(value).is_absolute() else Path(value).resolve()
    require(path.is_relative_to(package), f"package input escapes package: {path}")
    require(path.exists(), f"missing package input: {path}")
    return str(path)


def json_events(path):
    if not path.exists():
        return []
    result = []
    for line in path.read_text(encoding="utf-8", errors="replace").splitlines():
        try:
            value = json.loads(line)
            if isinstance(value, dict):
                result.append(value)
        except json.JSONDecodeError:
            pass
    return result


def loaded_modules(pid):
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel.K32EnumProcessModules.argtypes = [wintypes.HANDLE, ctypes.POINTER(wintypes.HMODULE), wintypes.DWORD, ctypes.POINTER(wintypes.DWORD)]
    kernel.K32EnumProcessModules.restype = wintypes.BOOL
    kernel.K32GetModuleFileNameExW.argtypes = [wintypes.HANDLE, wintypes.HMODULE, wintypes.LPWSTR, wintypes.DWORD]
    kernel.K32GetModuleFileNameExW.restype = wintypes.DWORD
    handle = kernel.OpenProcess(0x0400 | 0x0010, False, pid)
    require(handle, f"OpenProcess own QA PID failed: {ctypes.get_last_error()}")
    try:
        modules = (wintypes.HMODULE * 4096)()
        size = wintypes.DWORD()
        require(kernel.K32EnumProcessModules(handle, modules, ctypes.sizeof(modules), ctypes.byref(size)), "EnumProcessModules failed")
        require(size.value <= ctypes.sizeof(modules), "module list buffer exhausted")
        result = []
        for module in modules[:size.value // ctypes.sizeof(wintypes.HMODULE)]:
            name = ctypes.create_unicode_buffer(32768)
            require(kernel.K32GetModuleFileNameExW(handle, module, name, len(name)), "module path lookup failed")
            result.append(str(Path(name.value).resolve()))
        return result
    finally:
        kernel.CloseHandle(handle)


def signal_own_stop(pid):
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.OpenEventW.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.LPCWSTR]
    kernel.OpenEventW.restype = wintypes.HANDLE
    kernel.SetEvent.argtypes = [wintypes.HANDLE]
    kernel.SetEvent.restype = wintypes.BOOL
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    name = rf"Local\QQTangLocalServerStop-{pid}"
    handle = kernel.OpenEventW(0x0002, False, name)
    require(handle, f"OpenEvent own QA PID failed: {ctypes.get_last_error()}")
    try:
        require(kernel.SetEvent(handle), f"SetEvent failed: {ctypes.get_last_error()}")
    finally:
        kernel.CloseHandle(handle)
    return name


def request_json(base, path):
    # Avoid any inherited HTTP proxy; every request is explicitly loopback.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(base + path, timeout=10) as response:
        require(response.status == 200, f"GET {path} returned {response.status}")
        return json.loads(response.read().decode("utf-8"))


def prepare_config(package, output):
    source = package / "configs/server-directory-local-ui.json"
    base = source.parent
    config = read_json(source)
    config["client_root"] = resolve_package_path(base, config["client_root"], package)
    for name in ("adventure_rules_path", "role_rules_path", "equipment_seeds_path", "combine_recipes_path", "break_egg_rewards_path", "item_image_aliases_path"):
        if config.get(name):
            config[name] = resolve_package_path(base, config[name], package)
    config["database_path"] = str(output / "data/qa.sqlite")
    config["capture_root"] = str(output / "captures")
    config["log_file"] = str(output / "logs/server.jsonl")
    config["gm_auth_path"] = str(output / "gm-auth.json")
    config["gm_settings_path"] = str(output / "gm-settings.json")
    source_settings = base / source_value(source, "gm_settings_path", "gm-settings.json")
    require(source_settings.exists(), "missing package GM settings")
    write_json(output / "gm-settings.json", read_json(source_settings))
    if config.get("chat_filter_path") or (base / "chat-filter.json").exists():
        chat = Path(resolve_package_path(base, config.get("chat_filter_path", "chat-filter.json"), package))
        write_json(output / "chat-filter.json", read_json(chat))
        config["chat_filter_path"] = str(output / "chat-filter.json")
    config["network_settings_path"] = str(output / "network.json")
    write_json(output / "network.json", dict(schema_version=3, mode="local", server_ip="127.0.0.1", client_server_ip="127.0.0.1", gm_remote=False))
    ai = config.get("competitive_ai", {})
    require(ai.get("enabled") and ai.get("backend") == "onnxruntime", "release must enable ONNX backend")
    ai["model_path"] = resolve_package_path(base, ai["model_path"], package)
    ai["metadata_path"] = resolve_package_path(base, ai.get("metadata_path") or str(ai["model_path"]) + ".json", package)
    dll = package / "runtime/onnxruntime/windows-amd64/onnxruntime.dll"
    ai["shared_library_path"] = resolve_package_path(base, str(dll), package)
    reservations = []
    ports = {}
    def reserve(network, old_port):
        key = (network, old_port)
        if key not in ports:
            reservation = socket.socket(socket.AF_INET, socket.SOCK_DGRAM if network == "udp" else socket.SOCK_STREAM)
            reservation.bind(("127.0.0.1", 0))
            reservations.append(reservation)
            ports[key] = reservation.getsockname()[1]
        return ports[key]
    for listener in config["listeners"]:
        old_port = int(listener["address"].rsplit(":", 1)[1])
        network = listener["network"]
        require(network in ("tcp", "udp"), f"unknown listener network {network}")
        listener["address"] = f"127.0.0.1:{reserve(network, old_port)}"
    hall = config["directory_hall"]
    for name in ("server_ip", "shop_server_ip", "deal_server_ip"):
        hall[name] = "127.0.0.1"
    for name in ("server_port", "shop_server_port", "deal_server_port"):
        if hall.get(name):
            hall[name] = reserve("tcp", hall[name])
    for name in ("server_udp_port", "shop_server_udp_port", "deal_server_udp_port"):
        if hall.get(name):
            hall[name] = reserve("udp", hall[name])
    config["gm_http_address"] = f"127.0.0.1:{reserve('tcp', 'gm')}"
    # This listener is separate from listeners[] and must not retain the
    # packaged 18101 port while a local test server is already using it.
    if config.get("activity_content_http_address"):
        config["activity_content_http_address"] = f"127.0.0.1:{reserve('tcp', 'activity-content')}"
    for name in ("database_path", "capture_root", "log_file", "gm_auth_path", "gm_settings_path", "network_settings_path", "chat_filter_path"):
        if config.get(name):
            require(Path(config[name]).resolve().is_relative_to(output), f"writable path escapes fixture: {name}")
    path = output / "server-config.json"
    write_json(path, config)
    return path, config, reservations


def source_value(path, name, default):
    return read_json(path).get(name) or default


def prepare_client_catalog_overlay(client_root, commodity_ini, output):
    """Read-only data hardlinks avoid copying a whole release for one INI.

    The replaced INI is never hardlinked, so writing it cannot change the
    original package. The server only reads these client-data dependencies.
    """
    destination = output / "client-catalog-overlay"
    require(not destination.exists(), "catalog overlay already exists")
    for source in client_root.rglob("*"):
        relative = source.relative_to(client_root)
        target = destination / relative
        if source.is_dir():
            target.mkdir(parents=True, exist_ok=True)
        elif source.is_file() and relative.as_posix().casefold() != "config/commodity.ini":
            target.parent.mkdir(parents=True, exist_ok=True)
            os.link(source, target)
    target = destination / "config/Commodity.ini"
    require(not target.exists(), "original Commodity.ini was incorrectly linked")
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(commodity_ini, target)
    return destination


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--extracted", required=True, type=Path)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--timeout", type=int, default=90)
    parser.add_argument("--server-exe", type=Path, help="Read-only hotfix executable; package dependencies stay unchanged")
    parser.add_argument("--expected-server-sha256", help="Required hash when testing a hotfix executable")
    parser.add_argument("--commodity-ini", type=Path, help="Read-only generated catalog paired with the hotfix")
    parser.add_argument("--expected-commodity-sha256", help="Required hash when testing a replacement catalog")
    args = parser.parse_args()
    require(os.name == "nt", "Windows package smoke requires Windows")
    extraction = args.extracted.resolve()
    output = args.output.resolve()
    require(not output.is_relative_to(extraction), "output must be outside package extraction")
    require(not output.exists(), "use a fresh output directory")
    output.mkdir(parents=True)
    summary = dict(status="failed", started_utc=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), fixture=str(output), extraction=str(extraction))
    process = None
    baseline = None
    package = None
    reservations = []
    stdout = None
    stderr = None
    try:
        candidates = list(extraction.rglob("runtime/bin/qqt-server-local.exe"))
        require(len(candidates) == 1, f"need exactly one packaged server exe, found {len(candidates)}")
        executable = candidates[0].resolve()
        package = executable.parents[2]
        if args.server_exe:
            executable = args.server_exe.resolve()
            require(executable.name == "qqt-server-local.exe" and executable.is_file(), "invalid hotfix executable")
            require(args.expected_server_sha256 and digest(executable) == args.expected_server_sha256.lower(), "hotfix executable hash mismatch")
        summary.update(package=str(package), executable=str(executable), executable_sha256=digest(executable))
        baseline = snapshot(package)
        config_path, config, reservations = prepare_config(package, output)
        if args.commodity_ini:
            catalog = args.commodity_ini.resolve()
            require(catalog.is_file() and args.expected_commodity_sha256 and digest(catalog) == args.expected_commodity_sha256.lower(), "hotfix catalog hash mismatch")
            config["client_root"] = str(prepare_client_catalog_overlay(Path(config["client_root"]), catalog, output))
            write_json(config_path, config)
            summary["commodity_ini_sha256"] = digest(catalog)
        stdout_path = output / "stdout.jsonl"
        stderr_path = output / "stderr.txt"
        stdout = stdout_path.open("wb")
        stderr = stderr_path.open("wb")
        for reservation in reservations:
            reservation.close()
        reservations.clear()
        process = subprocess.Popen([str(executable), "-config", str(config_path)], cwd=str(output), stdin=subprocess.DEVNULL, stdout=stdout, stderr=stderr, creationflags=subprocess.CREATE_NO_WINDOW)
        summary["qa_pid"] = process.pid
        deadline = time.monotonic() + args.timeout
        ready = None
        while time.monotonic() < deadline:
            require(process.poll() is None, f"QA server exited before ready ({process.returncode}): {stderr_path.read_text(encoding='utf-8', errors='replace')[:1200]}")
            ready = next((event for event in json_events(stdout_path) if event.get("event") == "server_ready"), None)
            if ready:
                break
            time.sleep(0.2)
        require(ready, "server_ready timeout")
        addresses = ready.get("addresses", [])
        require(len(addresses) >= len(config["listeners"]), "missing bound listener")
        for entry in addresses:
            require(entry["address"].split(":")[0] == "127.0.0.1", f"non-loopback listener: {entry}")
        require(not ready.get("session_path") or Path(ready["session_path"]).resolve().is_relative_to(output), "capture session escaped fixture")
        summary["ready"] = ready
        if config.get("activity_content_http_address"):
            content = next((entry for entry in addresses if entry.get("name") == "activity-content-http"), None)
            require(content and content["address"] == config["activity_content_http_address"], "isolated activity content listener missing or mismatched")
            summary["activity_content"] = content
        modules = loaded_modules(process.pid)
        dll = Path(config["competitive_ai"]["shared_library_path"])
        require(str(dll).casefold() in {path.casefold() for path in modules}, "packaged ONNX DLL was not actually loaded")
        # Production logs flush in batches. Readiness precedes the next flush;
        # wait for its already-emitted startup event instead of assuming that
        # server_ready means the buffered JSONL has immediately reached disk.
        ai = None
        while time.monotonic() < deadline:
            ai = next((event for event in json_events(Path(config["log_file"])) if event.get("event") == "competitive_ai_backend_loaded"), None)
            if ai:
                break
            require(process.poll() is None, "QA server exited while waiting for buffered backend log")
            time.sleep(0.2)
        require(ai and ai.get("result") == "onnxruntime", "ONNX backend success event missing")
        summary["onnx"] = dict(loaded_library=str(dll), model=config["competitive_ai"]["model_path"], model_sha256=digest(Path(config["competitive_ai"]["model_path"])), backend_event=ai)
        base = "http://" + config["gm_http_address"]
        health = request_json(base, "/gm/api/health")
        require(health.get("ok") and health.get("item_count", 0) > 0 and health.get("pet_type_count", 0) > 0, "static GM catalogs empty")
        ranks = request_json(base, "/gm/api/rankings?limit=10")
        for key in ("adventure", "yesterday_points", "yesterday_courage"):
            require(isinstance(ranks.get(key), list), f"ranking {key} missing")
        require(ranks.get("timezone") == "Asia/Shanghai" and ranks.get("limit") == 10, "ranking timezone/limit mismatch")
        require(ranks.get("history_available") is False, "new fixture must not claim complete yesterday history")
        require(not ranks["yesterday_points"] and not ranks["yesterday_courage"], "fresh fixture fabricated yesterday increases")
        bans = request_json(base, "/gm/api/ip-bans")
        require(bans.get("entries") == [], "fresh fixture has unexpected IP ban")
        online = request_json(base, "/gm/api/online-users")
        require(online.get("count") == 0, "unexpected game session in isolated fixture")
        summary["gm"] = dict(base=base, access_policy="existing loopback local GM policy", health=health, rankings=ranks, ip_bans=bans, online_users=online)
        summary["stop_event"] = signal_own_stop(process.pid)
        process.wait(timeout=20)
        require(process.returncode == 0, f"normal stop returned {process.returncode}")
        summary["exit_code"] = process.returncode
        connection = sqlite3.connect(Path(config["database_path"]).as_uri() + "?mode=ro", uri=True)
        try:
            integrity = connection.execute("PRAGMA integrity_check").fetchone()[0]
            require(integrity == "ok", f"fixture SQLite integrity: {integrity}")
            tables = [row[0] for row in connection.execute("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")]
        finally:
            connection.close()
        summary["sqlite"] = dict(path=config["database_path"], integrity=integrity, tables=tables)
        summary["status"] = "passed"
    except Exception as error:
        summary["error"] = str(error)
        summary["traceback"] = traceback.format_exc()
    finally:
        for reservation in reservations:
            reservation.close()
        if process and process.poll() is None:
            try:
                summary["cleanup_stop_event"] = signal_own_stop(process.pid)
                process.wait(timeout=20)
            except Exception as error:
                summary["cleanup_error"] = str(error)
                process.terminate()  # Only the Popen-owned QA process.
                process.wait(timeout=10)
                summary["status"] = "failed"
        for stream in (stdout, stderr):
            if stream:
                stream.close()
        if package and baseline is not None:
            final = snapshot(package)
            summary["package_unchanged"] = baseline == final
            summary["package_files_checked"] = len(baseline)
            if baseline != final:
                summary["status"] = "failed"
                summary["package_changed_files"] = sorted(key for key in baseline.keys() | final.keys() if baseline.get(key) != final.get(key))
        summary["finished_utc"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        write_json(output / "summary.json", summary)
    print(json.dumps(dict(status=summary["status"], summary=str(output / "summary.json"), error=summary.get("error")), ensure_ascii=False))
    return 0 if summary["status"] == "passed" else 1


if __name__ == "__main__":
    sys.exit(main())
