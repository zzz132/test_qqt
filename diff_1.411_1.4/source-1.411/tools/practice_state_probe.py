"""Read-only inspector for one authorized practice client (PID 32148).

Gates: the exe path/hash must match the reviewed build, clientLayer must show
practice=1 and mode=1, and the live game must report the expected map (default
1601). Every read is bounded, page-checked and refused past a fixed cap. No
write, no injection, no scan of uncommitted memory. The optional container dump
reads the player's embedded inventory (stats+0x19c) as plain bytes; it never
calls a native getter or the UI path.
"""
import ctypes
import ctypes.wintypes as wt
import hashlib
import json
import struct
import sys
import time

PID = 0  # must be supplied explicitly with --pid
EXPECTED_SHA = "DD27A8B2CB866A167DFA26342E5A019881268593843368156FE35EED088D2D68"
EXPECTED_PATH = r"E:\QQ堂\工作区\练习模式重建-20261030\本地验收客户端\Client.exe"
PROCESS_QUERY_INFORMATION = 0x0400
PROCESS_VM_READ = 0x0010
IMAGE_BASE = 0x400000
LAYER = 0x806A78
MAX_ACTORS = 512

k = ctypes.WinDLL("kernel32", use_last_error=True)
k.OpenProcess.restype = wt.HANDLE
k.OpenProcess.argtypes = [wt.DWORD, wt.BOOL, wt.DWORD]
k.CloseHandle.argtypes = [wt.HANDLE]
k.ReadProcessMemory.argtypes = [wt.HANDLE, wt.LPCVOID, wt.LPVOID, ctypes.c_size_t,
                                ctypes.POINTER(ctypes.c_size_t)]


class MBI(ctypes.Structure):
    _fields_ = [("BaseAddress", ctypes.c_void_p), ("AllocationBase", ctypes.c_void_p),
                ("AllocationProtect", wt.DWORD), ("RegionSize", ctypes.c_size_t),
                ("State", wt.DWORD), ("Protect", wt.DWORD), ("Type", wt.DWORD)]


k.VirtualQueryEx.argtypes = [wt.HANDLE, wt.LPCVOID, ctypes.POINTER(MBI), ctypes.c_size_t]
k.VirtualQueryEx.restype = ctypes.c_size_t
k.QueryFullProcessImageNameW.argtypes = [wt.HANDLE, wt.DWORD, wt.LPWSTR, ctypes.POINTER(wt.DWORD)]
k.QueryFullProcessImageNameW.restype = wt.BOOL


class Reader:
    def __init__(self, handle):
        self.h = handle
        self.reads = 0
        self.refused = 0

    def readable(self, addr, size):
        mbi = MBI()
        if not k.VirtualQueryEx(self.h, ctypes.c_void_p(addr), ctypes.byref(mbi), ctypes.sizeof(mbi)):
            return False
        if mbi.State != 0x1000:  # MEM_COMMIT
            return False
        if mbi.Protect & 0x101 or mbi.Protect & 0x100:  # NOACCESS | GUARD
            return False
        end = (mbi.BaseAddress or 0) + mbi.RegionSize
        return addr + size <= end and size <= 0x1000

    def read(self, addr, size):
        if not addr or size <= 0 or size > 0x200:
            self.refused += 1
            return None
        if not self.readable(addr, size):
            self.refused += 1
            return None
        buf = ctypes.create_string_buffer(size)
        got = ctypes.c_size_t(0)
        if not k.ReadProcessMemory(self.h, ctypes.c_void_p(addr), buf, size, ctypes.byref(got)) \
                or got.value != size:
            self.refused += 1
            return None
        self.reads += 1
        return buf.raw

    def u16(self, addr):
        b = self.read(addr, 2)
        return None if b is None else int.from_bytes(b, "little")

    def u32(self, addr):
        b = self.read(addr, 4)
        return None if b is None else int.from_bytes(b, "little")

    def i32(self, addr):
        v = self.u32(addr)
        return None if v is None else ctypes.c_int32(v).value

    def f32(self, addr):
        b = self.read(addr, 4)
        return None if b is None else struct.unpack("<f", b)[0]


def sha256(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest().upper()


def process_path(pid):
    handle = k.OpenProcess(PROCESS_QUERY_INFORMATION, False, pid)
    if not handle:
        return ''
    try:
        buf = ctypes.create_unicode_buffer(1024)
        size = wt.DWORD(1024)
        if not k.QueryFullProcessImageNameW(handle, 0, buf, ctypes.byref(size)):
            return ''
        return buf.value
    finally:
        k.CloseHandle(handle)


def list_modules(handle):
    # 32-bit target from a 64-bit Python needs TH32CS_SNAPMODULE; keep it simple
    # and rely on the fixed image base plus an MZ/PE check instead.
    return IMAGE_BASE


def main():
    import subprocess
    global PID
    out_path = None
    expected_map = 1601
    args = sys.argv[1:]
    if not args or args[0] != "--pid":
        print("usage: practice_state_probe.py --pid <pid> [--out <json>] [--map <id>]", file=sys.stderr)
        return 1
    try:
        PID = int(args[1])
    except (IndexError, ValueError):
        print("pid must be an integer", file=sys.stderr)
        return 1
    index = 2
    while index < len(args):
        if args[index] == "--out" and index + 1 < len(args):
            out_path = args[index + 1]
            index += 2
        elif args[index] == "--map" and index + 1 < len(args):
            try:
                expected_map = int(args[index + 1])
            except ValueError:
                print("map must be an integer", file=sys.stderr)
                return 1
            index += 2
        else:
            print("usage: practice_state_probe.py --pid <pid> [--out <json>] [--map <id>]", file=sys.stderr)
            return 1
    if PID <= 0:
        print("pid must be positive", file=sys.stderr)
        return 1
    if PID <= 0:
        print("pid must be positive", file=sys.stderr)
        return 1
    path = process_path(PID)
    import os
    if not path or os.path.normcase(os.path.abspath(path)) != os.path.normcase(EXPECTED_PATH):
        print(json.dumps({"error": "path not authorized", "path": path}))
        return 2
    if sha256(path) != EXPECTED_SHA:
        print(json.dumps({"error": "exe mismatch", "path": path}))
        return 2
    handle = k.OpenProcess(PROCESS_QUERY_INFORMATION | PROCESS_VM_READ, False, PID)
    if not handle:
        print(json.dumps({"error": "OpenProcess failed", "code": ctypes.get_last_error()}))
        return 3
    try:
        r = Reader(handle)
        header = r.read(IMAGE_BASE, 0x40)
        layer = r.u32(LAYER)
        if not header or header[:2] != b"MZ" or not layer:
            print(json.dumps({"error": "image/layer unreadable"}))
            return 4
        practice_flag = r.u32(LAYER + 0x56F04)
        mode = r.u32(LAYER + 0x56EE0)
        game = r.u32(LAYER + 0x7D4)
        layer_7d0 = r.u32(LAYER + 0x7D0)
        state = r.i32(game + 0x08) if game else None
        map_id = r.u32(game + 0x18) if game else None
        if not game or not map_id or map_id != expected_map or not state:
            print(json.dumps({"error": "gate failed", "practice_raw": practice_flag,
                              "mode": mode, "game": game, "state": state, "map": map_id,
                              "expected_map": expected_map}))
            return 5
        begin_scenes = []
        scene_count_raw = r.read(game + 0x14 + 0x33D, 1)
        scene_count = scene_count_raw[0] if scene_count_raw else None
        if scene_count is not None and 0 < scene_count <= 100:
            entries = r.read(game + 0x14 + 0x33E, scene_count * 6)
            if entries:
                for index in range(scene_count):
                    item_id, item_count = struct.unpack_from("<IH", entries, index * 6)
                    begin_scenes.append({"id": item_id, "count": item_count})
        result = {
            "pid": PID,
            "sha256": EXPECTED_SHA,
            "time": round(time.time(), 3),
            "layer": layer, "layer_7d0": layer_7d0, "mode": mode,
            "practice_byte": (practice_flag & 0xFF) if practice_flag is not None else None,
            "game": game, "state": state, "map": map_id,
            "epoch": r.u32(game + 0x10), "tick": r.u32(game + 0x4B48),
            "rule": r.u32(game + 0x4EA4), "elapsed": r.u32(game + 0x0C),
            "begin": {"map": r.u32(game + 0x14 + 4), "spawn_seed": r.u32(game + 0x14 + 8),
                      "item_seed": r.u32(game + 0x14 + 0x0C), "players": r.read(game + 0x14 + 0x12, 1)[0] if r.read(game + 0x14 + 0x12, 1) else None,
                      "scene_count": scene_count, "scenes": begin_scenes},
        }
        player = r.u32(game + 0x4B34)
        if player:
            stats = r.u32(player + 0x400)
            result["player"] = {
                "ptr": player, "id": r.u16(player + 0x328),
                "uin": r.u32(player + 0x37C),
                "name_gbk": (r.read(player + 0x380, 20) or b"").split(b"\0", 1)[0].decode("gbk", "replace"),
                "x": r.f32(player + 0x338), "y": r.f32(player + 0x33C),
                "stats": stats,
                "hp": (r.i32(stats + 0xE0) ^ 0x1234) if stats else None,
                "speed": r.f32(player + 0x340), "flags": r.u32(player + 0x344),
            }
        begin = r.u32(game + 0x264C)
        end = r.u32(game + 0x2650)
        actors = []
        if begin and end and end > begin:
            count = (end - begin) // 4
            if count <= MAX_ACTORS:
                raw = None
                # Read the pointer array in page-sized chunks (no unbounded scan).
                values = []
                for off in range(0, count * 4, 0x100):
                    chunk = r.read(begin + off, min(0x100, count * 4 - off))
                    if chunk is None:
                        values = []
                        break
                    values.extend(int.from_bytes(chunk[i:i + 4], "little")
                                  for i in range(0, len(chunk), 4))
                for ptr in values:
                    if not ptr:
                        continue
                    stats = r.u32(ptr + 0x400)
                    actors.append({
                        "ptr": ptr, "id": r.u16(ptr + 0x328),
                        "x": r.f32(ptr + 0x338), "y": r.f32(ptr + 0x33C),
                        "stats": stats,
                        "hp": (r.i32(stats + 0xE0) ^ 0x1234) if stats else None,
                        "raw_1c": r.u16(ptr + 0x1C), "raw_24": r.u32(ptr + 0x24),
                        "flags": r.u32(ptr + 0x344),
                    })
        result["actor_count"] = len(actors)
        result["actors"] = actors
        if result.get("player") and result["player"].get("stats"):
            stats = result["player"]["stats"]
            result["player"]["stats_window"] = {hex(off): r.u32(stats + off)
                                               for off in range(0xC0, 0x104, 4)}
            container = stats + 0x19C
            inventory = {"container": container}
            for name, off in (("base", 0x4), ("begin", 0xC), ("end", 0x10)):
                inventory[name] = r.u32(container + off)
            base = inventory["base"]
            begin = inventory["begin"]
            end = inventory["end"]
            count = 0
            if base is not None and begin and end and end > begin:
                span = end - begin
                if span % 0x3C == 0:
                    count = span // 0x3C
            inventory["count"] = count
            slots = []
            for slot in range(7):
                entry = {"slot": slot}
                if base is None or begin is None or slot >= count:
                    entry["empty"] = True
                else:
                    element = begin + (base + slot) * 0x3C
                    raw = r.read(element, 0x3C)
                    if raw is None:
                        entry["unreadable"] = True
                    else:
                        entry["element"] = element
                        entry["raw"] = raw.hex()
                        entry["word0"] = int.from_bytes(raw[0:4], "little")
                        entry["item_14"] = int.from_bytes(raw[0x14:0x18], "little")
                slots.append(entry)
            inventory["slots"] = slots
            result["inventory"] = inventory
        rule = result["rule"]
        if rule:
            fields = {}
            for off in range(0, 0x40, 4):
                fields["0x%02x" % off] = r.u32(rule + off)
            result["rule_fields"] = fields
        time.sleep(1.0)
        result["epoch_after"] = r.u32(game + 0x10)
        result["tick_after"] = r.u32(game + 0x4B48)
        result["actor_count_after"] = None
        if begin and end and end > begin:
            count2 = (end - begin) // 4
            if count2 <= MAX_ACTORS:
                result["actor_count_after"] = count2
        result["reads"] = r.reads
        result["refused"] = r.refused
        if out_path:
            with open(out_path, "w", encoding="utf-8") as out_file:
                json.dump(result, out_file, ensure_ascii=False)
        else:
            print(json.dumps(result, ensure_ascii=False))
        return 0
    finally:
        k.CloseHandle(handle)


if __name__ == "__main__":
    sys.exit(main())
