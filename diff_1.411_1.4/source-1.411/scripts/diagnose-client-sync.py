"""Bounded, read-only Windows client sampling. No injection or packet sending.

Example: python diagnose-client-sync.py --pid 1234 --output samples.jsonl
The process must be Client.exe. Defaults: five seconds per sample, 30 minutes.
Pending counts are instantaneous native send records, NOT loss or latency.
No payload, login key, dump, account file, or general process memory is saved.
"""
import argparse
import ctypes as C
from ctypes import wintypes as W
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import struct
import time

PPP_SHA = '62daf8340b35d30946714960cddfde3e12c51c2e5ab873667539c62e13c3005a'
PEER_BASE, PEER_STRIDE, PENDING_COUNT = 0x88, 0x4b28, 0x448c
MAX_PENDING = 4096
READ_ACCESS = 0x0400 | 0x0010  # QUERY_INFORMATION | VM_READ, no mutation rights.
SCAN_BYTES, SCAN_SECONDS = 16 * 1024 * 1024, .10


def u32(data):
    return struct.unpack('<I', data)[0]


def valid_controller(read, controller, base):
    """Require both interface vtables and two embedded peer vtables."""
    if controller < 0x10000 or controller >= 0xfffd0000:
        return False
    for offset, rva in ((0, 0xd214), (4, 0xd1ec),
                        (PEER_BASE, 0xd4f0), (PEER_BASE + PEER_STRIDE, 0xd4f0)):
        value = read(controller + offset, 4)
        if value is None or u32(value) != base + rva:
            return False
    return True


def peer_counts(read, controller, base):
    if not valid_controller(read, controller, base):
        return None
    peers = []
    for index in range(8):
        address = controller + PEER_BASE + index * PEER_STRIDE
        before = read(address + 0x460, 12)
        count = read(address + PENDING_COUNT, 4)
        after = read(address + 0x460, 12)
        vtable = read(address, 4)
        if (before is None or count is None or before != after or vtable is None
                or u32(vtable) != base + 0xd4f0):
            peers.append({'slot': index, 'status': 'unstable_or_unreadable'})
            continue
        state, uin, player = struct.unpack('<IIH', before[:10])
        pending = u32(count)
        peers.append(dict(slot=index, state=state, player_id=player,
                          active=bool(uin and player not in (0, 0xffff)),
                          pending_send_records=pending if pending <= MAX_PENDING else None,
                          status='sampled' if pending <= MAX_PENDING else 'invalid_count'))
    # A room transition can invalidate the cached object while reading it.
    return peers if valid_controller(read, controller, base) else None


def scan_controller(read, regions, base, start, clock=time.monotonic,
                    byte_budget=SCAN_BYTES, time_budget=SCAN_SECONDS):
    pattern = struct.pack('<I', base + 0xd214)
    scanned, deadline, cursor = 0, clock() + time_budget, start
    for address, size, readable in regions(start):
        cursor = max(address, start)
        if not readable:
            cursor = address + size
            if clock() >= deadline:
                return None, cursor, scanned
            continue
        while cursor < address + size:
            if scanned >= byte_budget or clock() >= deadline:
                return None, cursor, scanned
            length = min(64 * 1024, address + size - cursor, byte_budget - scanned)
            block = read(cursor, length)
            scanned += length
            if block is not None:
                pos = block.find(pattern)
                while pos >= 0:
                    if clock() >= deadline:
                        return None, cursor, scanned
                    candidate = cursor + pos
                    if candidate % 4 == 0 and valid_controller(read, candidate, base):
                        return candidate, cursor + length, scanned
                    pos = block.find(pattern, pos + 1)
            cursor += length
    return None, 0x10000, scanned


class MemoryInfo(C.Structure):
    _fields_ = [('BaseAddress', C.c_void_p), ('AllocationBase', C.c_void_p),
                ('AllocationProtect', W.DWORD), ('PartitionId', W.WORD),
                ('RegionSize', C.c_size_t), ('State', W.DWORD),
                ('Protect', W.DWORD), ('Type', W.DWORD)]


class ModuleInfo(C.Structure):
    _fields_ = [('base', C.c_void_p), ('size', W.DWORD), ('entry', C.c_void_p)]


class ProcessMemory(C.Structure):
    _fields_ = [('cb', W.DWORD), ('faults', W.DWORD)] + [
        (name, C.c_size_t) for name in ('peak_working', 'working', 'peak_paged',
        'paged', 'peak_nonpaged', 'nonpaged', 'pagefile', 'peak_pagefile', 'private')]


class WindowsProcess:
    def __init__(self, pid):
        if os.name != 'nt' or C.sizeof(C.c_void_p) != 8:
            raise RuntimeError('Requires 64-bit Python on Windows')
        self.k = C.WinDLL('kernel32', use_last_error=True)
        self.p = C.WinDLL('psapi', use_last_error=True)
        self.user = C.WinDLL('user32', use_last_error=True)
        self.k.OpenProcess.argtypes = [W.DWORD, W.BOOL, W.DWORD]
        self.k.OpenProcess.restype = W.HANDLE
        self.k.CloseHandle.argtypes = [W.HANDLE]
        self.k.ReadProcessMemory.argtypes = [W.HANDLE, C.c_void_p, C.c_void_p, C.c_size_t, C.POINTER(C.c_size_t)]
        self.k.VirtualQueryEx.argtypes = [W.HANDLE, C.c_void_p, C.POINTER(MemoryInfo), C.c_size_t]
        self.k.VirtualQueryEx.restype = C.c_size_t
        self.k.GetExitCodeProcess.argtypes = [W.HANDLE, C.POINTER(W.DWORD)]
        self.k.QueryFullProcessImageNameW.argtypes = [W.HANDLE, W.DWORD, W.LPWSTR, C.POINTER(W.DWORD)]
        self.k.GetProcessTimes.argtypes = [W.HANDLE] + [C.POINTER(W.FILETIME)] * 4
        self.k.GetProcessHandleCount.argtypes = [W.HANDLE, C.POINTER(W.DWORD)]
        self.p.GetProcessMemoryInfo.argtypes = [W.HANDLE, C.POINTER(ProcessMemory), W.DWORD]
        self.p.EnumProcessModulesEx.argtypes = [W.HANDLE, C.POINTER(W.HMODULE), W.DWORD, C.POINTER(W.DWORD), W.DWORD]
        self.p.GetModuleFileNameExW.argtypes = [W.HANDLE, W.HMODULE, W.LPWSTR, W.DWORD]
        self.p.GetModuleInformation.argtypes = [W.HANDLE, W.HMODULE, C.POINTER(ModuleInfo), W.DWORD]
        self.user.GetGuiResources.argtypes = [W.HANDLE, W.DWORD]
        self.user.GetGuiResources.restype = W.DWORD
        self.handle = self.k.OpenProcess(READ_ACCESS, False, pid)
        if not self.handle:
            raise C.WinError(C.get_last_error())
        try:
            path, size = C.create_unicode_buffer(32768), W.DWORD(32768)
            if not self.k.QueryFullProcessImageNameW(self.handle, 0, path, C.byref(size)):
                raise C.WinError(C.get_last_error())
            self.path = Path(path.value).resolve()
            times = [W.FILETIME() for _ in range(4)]
            if not self.k.GetProcessTimes(self.handle, *[C.byref(t) for t in times]):
                raise C.WinError(C.get_last_error())
            self.created_filetime = (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime
        except BaseException:
            self.close()
            raise

    def close(self):
        if self.handle:
            self.k.CloseHandle(self.handle)
            self.handle = None

    def read(self, address, size):
        buf, got = C.create_string_buffer(size), C.c_size_t()
        if not self.k.ReadProcessMemory(self.handle, address, buf, size, C.byref(got)) or got.value != size:
            return None
        return buf.raw

    def alive(self):
        code = W.DWORD()
        return bool(self.k.GetExitCodeProcess(self.handle, C.byref(code)) and code.value == 259)

    def regions(self, start):
        cursor = start
        while cursor < 0xfffd0000:
            info = MemoryInfo()
            if not self.k.VirtualQueryEx(self.handle, cursor, C.byref(info), C.sizeof(info)):
                break
            address, length = info.BaseAddress or 0, info.RegionSize
            if not length or address + length <= cursor:
                break
            # Private, committed, non-executable read/write heap pages only.
            yield address, length, (info.State == 0x1000 and info.Type == 0x20000
                                    and info.Protect == 0x04)
            cursor = address + length

    def modules(self):
        items, needed = (W.HMODULE * 1024)(), W.DWORD()
        if not self.p.EnumProcessModulesEx(self.handle, items, C.sizeof(items), C.byref(needed), 3):
            raise C.WinError(C.get_last_error())
        if needed.value > C.sizeof(items):
            raise RuntimeError('Module list exceeds diagnostic bound')
        result = []
        for handle in items[:needed.value // C.sizeof(W.HMODULE)]:
            path, info = C.create_unicode_buffer(32768), ModuleInfo()
            if (self.p.GetModuleFileNameExW(self.handle, handle, path, len(path))
                    and self.p.GetModuleInformation(self.handle, handle, C.byref(info), C.sizeof(info))):
                result.append((Path(path.value).resolve(), info.base, info.size))
        return result

    def metrics(self):
        mem = ProcessMemory(cb=C.sizeof(ProcessMemory))
        if not self.p.GetProcessMemoryInfo(self.handle, C.byref(mem), mem.cb):
            raise C.WinError(C.get_last_error())
        times = [W.FILETIME() for _ in range(4)]
        if not self.k.GetProcessTimes(self.handle, *[C.byref(t) for t in times]):
            raise C.WinError(C.get_last_error())
        ticks = lambda t: (t.dwHighDateTime << 32) | t.dwLowDateTime
        count = W.DWORD()
        handles = count.value if self.k.GetProcessHandleCount(self.handle, C.byref(count)) else None
        return dict(private_bytes=mem.private, working_set_bytes=mem.working,
                    page_faults_cumulative=mem.faults, handles=handles,
                    gdi_objects=self.user.GetGuiResources(self.handle, 0),
                    user_objects=self.user.GetGuiResources(self.handle, 1),
                    process_created_filetime=ticks(times[0]),
                    cpu_seconds=(ticks(times[2]) + ticks(times[3])) / 10000000)


def native_binding(process):
    for path, base, size in process.modules():
        if path.name.lower() != 'qqtppp.dll':
            continue
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        result = dict(status='unsupported_module', path=str(path), sha256=digest)
        if digest != PPP_SHA or size < 0xe000:
            return None, result
        # Pending routine signature has no absolute pointers and survives ASLR.
        raw = path.read_bytes()
        pe = u32(raw[0x3c:0x40])
        sections, optional = struct.unpack_from('<H', raw, pe + 6)[0], struct.unpack_from('<H', raw, pe + 20)[0]
        for i in range(sections):
            at = pe + 24 + optional + i * 40
            virtual_size, rva, raw_size, raw_at = struct.unpack_from('<IIII', raw, at + 8)
            if rva <= 0x5407 and 0x5407 + 24 <= rva + min(virtual_size, raw_size):
                expected = raw[raw_at + 0x5407 - rva:raw_at + 0x5407 - rva + 24]
                if process.read(base + 0x5407, 24) == expected:
                    result['status'] = 'pinned_native_send_counter'
                    retry = process.read(base + 0x547d, 12)
                    original_retry = bytes.fromhex('81f9b80b00000f82af000000')
                    result['retry_comparison'] = ('original_3000ms' if retry == original_retry
                                                  else 'modified_not_identified')
                    return base, result
        result['status'] = 'runtime_signature_mismatch'
        return None, result
    return None, {'status': 'module_not_loaded'}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--pid', required=True, type=int)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--seconds', type=float, default=1800)
    parser.add_argument('--interval', type=float, default=5)
    args = parser.parse_args()
    if not (0 < args.seconds <= 7200 and 5 <= args.interval <= 60 and args.pid > 0):
        parser.error('seconds: (0,7200], interval: [5,60], pid > 0')
    process = WindowsProcess(args.pid)
    try:
        if process.path.name.lower() != 'client.exe':
            raise ValueError('Only an explicitly selected Client.exe may be sampled')
        args.output.parent.mkdir(parents=True, exist_ok=True)
        # Exclusive creation: never replace a previous capture.
        with args.output.open('x', encoding='utf8') as output:
            def emit(record):
                record['utc'] = datetime.now(timezone.utc).isoformat()
                output.write(json.dumps(record, ensure_ascii=False) + '\n')
                output.flush()
            emit(dict(event='start', pid=args.pid, executable=str(process.path),
                      interval=args.interval, seconds=args.seconds, access_mask=READ_ACCESS,
                      limitations='Pending send count is not loss/RTT/receive backlog; snapshots are non-atomic. No injection or network traffic.'))
            for path, _, _ in process.modules():
                if path.name.lower() in ('client.exe', 'qqtfeatures.pyd', 'd3d8.dll', 'qqtsection.dll'):
                    emit(dict(event='module', path=str(path), bytes=path.stat().st_size,
                              sha256=hashlib.sha256(path.read_bytes()).hexdigest()))
            begin = time.monotonic()
            previous, controller, base = None, None, None
            cursor, next_scan, next_bind = 0x10000, begin, begin
            stopped = 'duration_reached'
            try:
                while time.monotonic() - begin < args.seconds:
                    if not process.alive():
                        stopped = 'process_exited'
                        break
                    now = time.monotonic()
                    if base is None and now >= next_bind:
                        base, binding = native_binding(process)
                        emit(dict(event='binding', **binding))
                        next_bind = now + 60
                    record = process.metrics()
                    record.update(event='sample', elapsed_seconds=now - begin)
                    if previous is not None:
                        delta = now - previous[0]
                        record['cpu_percent_of_one_core'] = max(0, (record['cpu_seconds'] - previous[1]) * 100 / delta)
                    previous = now, record['cpu_seconds']
                    if base is not None:
                        if controller is not None and not valid_controller(process.read, controller, base):
                            controller = None
                        if controller is None and now >= next_scan:
                            controller, cursor, scanned = scan_controller(process.read, process.regions, base, cursor)
                            record['scan_bytes'] = scanned
                            next_scan = now + 30
                        record['peers'] = peer_counts(process.read, controller, base) if controller is not None else None
                    record['collector_ms'] = (time.monotonic() - now) * 1000
                    emit(record)
                    time.sleep(max(0, min(args.interval - (time.monotonic() - now),
                                         args.seconds - (time.monotonic() - begin))))
            except KeyboardInterrupt:
                stopped = 'operator_stopped'
            except Exception as error:
                stopped = 'collector_error'
                emit(dict(event='error', error_type=type(error).__name__, detail=str(error)))
                raise
            finally:
                emit(dict(event='end', reason=stopped, elapsed_seconds=time.monotonic() - begin))
    finally:
        process.close()


if __name__ == '__main__':
    main()
