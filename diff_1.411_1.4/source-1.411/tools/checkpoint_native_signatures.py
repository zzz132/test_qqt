#!/usr/bin/env python3
"""Bounded static checks for the practice checkpoint's native contracts.

This does not run the game. It verifies the exact client build has the
instruction windows and call-site counts the runtime patch scanner relies on.
"""
import argparse
import hashlib
import json
import struct
import sys

BASE = 0x400000


def load(path):
    data = open(path, "rb").read()
    e_lfanew = struct.unpack_from("<I", data, 0x3C)[0]
    nsec = struct.unpack_from("<H", data, e_lfanew + 6)[0]
    optsize = struct.unpack_from("<H", data, e_lfanew + 20)[0]
    opt = e_lfanew + 24
    image_size = struct.unpack_from("<I", data, opt + 56)[0]
    sections = []
    for i in range(nsec):
        off = opt + optsize + i * 40
        vsize, vaddr, rawsize, rawptr = struct.unpack_from("<IIII", data, off + 8)
        sections.append((vaddr, max(vsize, rawsize), rawptr, rawsize))
    return data, image_size, sections


def va2off(va, sections):
    rva = va - BASE
    for vaddr, span, rawptr, rawsize in sections:
        if vaddr <= rva < vaddr + span:
            off = rawptr + (rva - vaddr)
            if off < rawptr + rawsize:
                return off
    return None


def bytes_at(data, va, size, sections):
    off = va2off(va, sections)
    if off is None or off + size > len(data):
        return None
    return data[off:off + size]


def u32(data, va, sections):
    raw = bytes_at(data, va, 4, sections)
    return None if raw is None else struct.unpack("<I", raw)[0]


def scan_calls(data, target, sections, executable_only=True):
    hits = []
    for vaddr, span, rawptr, rawsize in sections:
        end = min(span, rawsize)
        start = 0
        while start + 5 <= end:
            pos = data.find(b"\xe8", rawptr + start, rawptr + end - 4)
            if pos < 0:
                break
            rel = struct.unpack_from("<i", data, pos + 1)[0]
            va = BASE + vaddr + (pos - rawptr)
            if (va + 5 + rel) & 0xFFFFFFFF == target:
                hits.append(va)
            start = pos - rawptr + 1
    return hits


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("client")
    ap.add_argument("--json", default="")
    args = ap.parse_args()
    data, image_size, sections = load(args.client)
    checks = []

    def check(name, va, expected, size=None):
        actual = bytes_at(data, va, size or len(expected), sections)
        ok = actual == expected
        checks.append({"name": name, "va": hex(va), "ok": ok,
                       "actual": actual.hex() if actual else None,
                       "expected": expected.hex()})
        return ok

    check("live_start_prologue", 0x5a2093,
          bytes.fromhex("83 ec 64 8b 45 08 53 56 57"))
    check("live_start_ret4", 0x5a2384, bytes.fromhex("c2 04 00"))
    check("scene_tick_clock_add", 0x5b8009,
          bytes.fromhex("53 56 57 8b 7c 24 10 8b f1 01 be 38 38 00 00"))
    check("scene_tick_ret4", 0x5b81fb, bytes.fromhex("c2 04 00"))
    check("bubble_lookup", 0x5d3bd3,
          bytes.fromhex("55 8b ec 0f b7 45 08 56 8b f1 0f b7 4d 0c"))
    check("item_lookup", 0x5d9b59,
          bytes.fromhex("55 8b ec 56 8b f1 66 8b 4d 08"))
    check("practice_flag_setter", 0x490c92,
          bytes.fromhex("88 88 04 6f 05 00"))
    check("seed_call_site", 0x5c8434,
          bytes.fromhex("ff 15 04 1f 86 00 89 46 10"))
    check("game_tick_dispatch", 0x5c8703,
          bytes.fromhex("83 79 08 01 ff 74 24 04 75 07"))
    check("recorder_append_prologue", 0x5a2f4c,
          bytes.fromhex("55 8b ec 81 ec 3c 03 00 00 56 8b f1"))
    check("recorder_append_ret8", 0x5a30fd, bytes.fromhex("c2 08 00"))

    host_calls = scan_calls(data, 0x87960b, sections)
    append_calls = scan_calls(data, 0x5a2f4c, sections)
    move_calls = []
    for site in append_calls:
        for back in range(5, 25):
            prev = bytes_at(data, site - back, 5, sections)
            if prev == bytes.fromhex("68 a2 0f 00 00"):
                move_calls.append(site)
                break
    result = {
        "client": args.client,
        "size": len(data),
        "sha256": hashlib.sha256(data).hexdigest(),
        "image_size": hex(image_size),
        "checks": checks,
        "host_call_sites": [hex(x) for x in host_calls],
        "host_call_count": len(host_calls),
        "append_call_count": len(append_calls),
        "move_call_sites": [hex(x) for x in move_calls],
        "move_call_count": len(move_calls),
        "passed": all(c["ok"] for c in checks) and len(host_calls) > 0 and len(move_calls) >= 1,
    }
    text = json.dumps(result, indent=2, ensure_ascii=False)
    print(text)
    if args.json:
        open(args.json, "w", encoding="utf-8").write(text)
    return 0 if result["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())
