"""Bounded, shared-handle JSONL tail. No production data is written."""
import collections
import ctypes
import json
import os
from pathlib import Path


def shared_open(path):
    if os.name != 'nt':
        return open(path, 'rb', buffering=0)
    import msvcrt
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    create = kernel.CreateFileW
    create.argtypes = [ctypes.c_wchar_p, ctypes.c_uint32, ctypes.c_uint32,
                      ctypes.c_void_p, ctypes.c_uint32, ctypes.c_uint32, ctypes.c_void_p]
    create.restype = ctypes.c_void_p
    handle = create(str(path), 0x80000000, 1 | 2 | 4, None, 3, 0x80, None)
    if handle == ctypes.c_void_p(-1).value:
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        fd = msvcrt.open_osfhandle(handle, os.O_RDONLY | os.O_BINARY)
    except BaseException:
        kernel.CloseHandle.argtypes = [ctypes.c_void_p]
        kernel.CloseHandle(handle)
        raise
    return os.fdopen(fd, 'rb', buffering=0)


def identity(stat):
    return stat.st_dev, stat.st_ino


class Tail:
    MAX_BYTES = 1024 * 1024
    MAX_LINES = 4096
    MAX_LINE = 256 * 1024
    MAX_BACKUPS = 64

    def __init__(self, logpath):
        self.path = Path(logpath)
        self.queue = collections.deque()
        self.current = None
        self.closed = False
        self.started = False
        self.counters = dict(bytes=0, lines=0, json_errors=0, gaps=0,
                             rotations=0, truncations=0, missing_polls=0,
                             io_errors=0, oversized_lines=0, incomplete_lines=0)
        try:
            self.current = self._open(self.path)
            self.current['file'].seek(0, 2)
            self.current['offset'] = self.current['file'].tell()
            self.started = True
        except FileNotFoundError:
            pass

    def _open(self, path):
        stream = shared_open(path)
        return dict(file=stream, ident=identity(os.fstat(stream.fileno())),
                    offset=0, buffer=b'', discarding=False)

    def _drop_partial(self, entry):
        if entry['buffer'] or entry['discarding']:
            self.counters['incomplete_lines'] += 1
            self.counters['gaps'] += 1

    def _discover(self):
        """Pin available intervening files before consuming any of them."""
        try:
            active = identity(self.path.stat())
        except FileNotFoundError:
            self.counters['missing_polls'] += 1
            return False
        old = self.current['ident']
        if active == old:
            return False
        self.counters['rotations'] += 1
        found = None
        for index in range(1, self.MAX_BACKUPS + 1):
            try:
                if identity(Path(str(self.path) + '.' + str(index)).stat()) == old:
                    found = index
                    break
            except FileNotFoundError:
                pass
        if found is None:
            self.counters['gaps'] += 1
            paths = [self.path]
        else:
            paths = [Path(str(self.path) + '.' + str(i)) for i in range(found-1, 0, -1)] + [self.path]
        ids = {old}
        for path in paths:
            try:
                entry = self._open(path)
            except FileNotFoundError:
                self.counters['gaps'] += 1
                continue
            if entry['ident'] in ids:
                entry['file'].close()
                self.counters['gaps'] += 1
                continue
            ids.add(entry['ident'])
            self.queue.append(entry)
        return bool(self.queue)

    def poll(self):
        if self.closed:
            return []
        output, budget, line_budget = [], self.MAX_BYTES, self.MAX_LINES
        try:
            if self.current is None:
                try:
                    self.current = self._open(self.path)
                    self.started = True  # absent at construction: read from byte zero
                except FileNotFoundError:
                    self.counters['missing_polls'] += 1
                    return []
            while budget > 0 and line_budget > 0:
                entry = self.current
                size = os.fstat(entry['file'].fileno()).st_size
                if size < entry['offset']:
                    self.counters['truncations'] += 1
                    self.counters['gaps'] += 1
                    entry['file'].seek(0)
                    entry.update(offset=0, buffer=b'', discarding=False)
                while b'\n' in entry['buffer'] and line_budget > 0:
                    raw, entry['buffer'] = entry['buffer'].split(b'\n', 1)
                    line_budget -= 1
                    self.counters['lines'] += 1
                    if entry['discarding'] or len(raw) > self.MAX_LINE:
                        if not entry['discarding']:
                            self.counters['oversized_lines'] += 1
                            self.counters['gaps'] += 1
                        entry['discarding'] = False
                        continue
                    try:
                        value = json.loads(raw)
                        if not isinstance(value, dict):
                            raise ValueError()
                    except (ValueError, UnicodeError):
                        self.counters['json_errors'] += 1
                        continue
                    output.append(value)
                if line_budget == 0:
                    break
                if len(entry['buffer']) > self.MAX_LINE:
                    entry['buffer'] = b''
                    if not entry['discarding']:
                        self.counters['oversized_lines'] += 1
                        self.counters['gaps'] += 1
                    entry['discarding'] = True
                data = entry['file'].read(min(65536, budget))
                if data:
                    entry['offset'] += len(data)
                    self.counters['bytes'] += len(data)
                    budget -= len(data)
                    entry['buffer'] += data
                    continue
                if not self.queue and not self._discover():
                    break
                self._drop_partial(entry)
                entry['file'].close()
                self.current = self.queue.popleft()
        except OSError:
            self.counters['io_errors'] += 1
        return output

    def health(self):
        return dict(self.counters, closed=self.closed, started=self.started,
                    pending_segments=len(self.queue),
                    buffered_bytes=len(self.current['buffer']) if self.current else 0,
                    batch_max_bytes=self.MAX_BYTES, batch_max_lines=self.MAX_LINES)

    def close(self):
        if self.closed:
            return
        self.closed = True
        for entry in ([self.current] if self.current else []) + list(self.queue):
            entry['file'].close()
        self.queue.clear()
