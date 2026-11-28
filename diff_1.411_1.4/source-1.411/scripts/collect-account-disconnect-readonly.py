"""Bounded account-scoped log tail; only writes a new redirected-client file.

No server changes, database access, network requests or game packet capture.
Missing events are not evidence that a session remained connected.
"""
import argparse
import collections
import ctypes
import json
import math
import os
from pathlib import Path
import re
import time

OUTPUT_ROOT = Path(r"\\tsclient\U")
CAP = 8 * 1024 * 1024
RESERVE = 8192
CHUNK = 2 * 1024 * 1024
FIELDS = ("time", "level", "event", "connection_id", "account_id",
          "target_account_id", "room_id", "game_id", "network", "reject_reason")


def utc():
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def inside(root, path):
    return Path(path).resolve().is_relative_to(Path(root).resolve())


def shared_read(path, root):
    """FILE_SHARE_DELETE keeps the observer from blocking log rotation."""
    import msvcrt
    from ctypes import wintypes as w
    k = ctypes.WinDLL("kernel32", use_last_error=True)
    k.CreateFileW.argtypes = [w.LPCWSTR, w.DWORD, w.DWORD, ctypes.c_void_p,
                             w.DWORD, w.DWORD, w.HANDLE]
    k.CreateFileW.restype = w.HANDLE
    k.CloseHandle.argtypes = [w.HANDLE]
    k.GetFinalPathNameByHandleW.argtypes = [w.HANDLE, w.LPWSTR, w.DWORD, w.DWORD]
    h = k.CreateFileW(str(path), 0x80000000, 7, None, 3, 0x80, None)
    if h == ctypes.c_void_p(-1).value:
        raise OSError(ctypes.get_last_error(), "log open failed")
    try:
        name = ctypes.create_unicode_buffer(32768)
        n = k.GetFinalPathNameByHandleW(h, name, len(name), 0)
        if not n or n >= len(name):
            raise OSError("log final path unknown")
        final = name.value
        if final.startswith("\\\\?\\"):
            final = final[4:]
        if not inside(root, final):
            raise ValueError("log handle escapes server root")
        fd = msvcrt.open_osfhandle(h, os.O_RDONLY | os.O_BINARY)
        h = None
        return os.fdopen(fd, "rb")
    finally:
        if h is not None:
            k.CloseHandle(h)


class Full(Exception):
    pass


class Tail:
    def __init__(self, stream, account, log, root, cap=CAP):
        self.stream, self.account, self.log, self.root = stream, str(account), log, root
        self.cap, self.bytes = cap, 0
        self.files = collections.OrderedDict()
        self.connections = collections.OrderedDict()
        self.pending = collections.deque(maxlen=256)
        self.udp = collections.Counter()
        self.gaps, self.events, self.evictions, self.unattributed = 0, 0, 0, 0
        self.first, self.last = None, None
        self.started, self.closed, self.pending_evictions = False, False, 0

    def write(self, row, final=False):
        data = (json.dumps(row, ensure_ascii=False, separators=(",", ":")) + "\n").encode("utf-8")
        if self.bytes + len(data) > self.cap - (0 if final else RESERVE):
            raise Full()
        self.stream.write(data)
        self.stream.flush()
        self.bytes += len(data)

    def gap(self, reason, **info):
        self.gaps += 1
        self.write(dict(kind="gap", utc=utc(), reason=reason, **info))

    def clean(self, row):
        result = {}
        for key in FIELDS:
            value = row.get(key)
            if value is None or not isinstance(value, (str, int, bool, float)):
                continue
            if key in ("account_id", "target_account_id") and str(value) != self.account:
                continue
            result[key] = value[:160] if isinstance(value, str) else value
        # Keep bounded result codes, never copy free text, addresses or secrets.
        code = row.get("result", "")
        if isinstance(code, str) and re.fullmatch(r"[a-zA-Z0-9_.-]{1,100}", code):
            if not re.search(r"(?i)password|token|secret|proof|nonce|auth", code):
                result["result"] = code
        err = str(row.get("error_context", "")).lower()
        if err:
            result["error_classes"] = [s for s in ("timeout", "reset", "closed", "eof", "deadline", "broken pipe", "denied") if s in err]
        return result

    def emit(self, row):
        self.write(dict(kind="event", **self.clean(row)))
        self.events += 1

    def handle(self, row):
        if not isinstance(row, dict):
            self.gap("non_object_record")
            return
        stamp = row.get("time")
        if isinstance(stamp, str):
            self.first = self.first or stamp
            self.last = stamp
        account = str(row.get("account_id", ""))
        related = account == self.account or str(row.get("target_account_id", "")) == self.account
        cid = str(row.get("connection_id", ""))[:160]
        event = str(row.get("event", ""))[:160]
        if row.get("network") == "udp" or cid.startswith("udp-"):
            if related:
                self.udp[event if event in self.udp or len(self.udp) < 32 else "other"] += 1
            return
        if account == self.account and cid:
            self.connections[cid] = True
            self.connections.move_to_end(cid)
            if len(self.connections) > 512:
                self.connections.popitem(last=False)
                self.evictions += 1
            matching = [r for r in self.pending if r.get("connection_id") == cid]
            self.pending = collections.deque((r for r in self.pending if r.get("connection_id") != cid), maxlen=256)
            for old in matching:
                self.emit(old)
        if related or (cid in self.connections and account in ("", self.account)):
            self.emit(row)
        elif cid and not account and ("connection" in event or event.startswith("tcp_")):
            self.unattributed += 1
            self.pending_evictions += len(self.pending) == self.pending.maxlen
            self.pending.append(self.clean(row))

    def poll(self):
        try:
            probe = shared_read(self.log, self.root)
        except OSError as error:
            self.gap("log_open_unknown", error_type=type(error).__name__)
            return
        st = os.fstat(probe.fileno())
        uid = (st.st_dev, st.st_ino)
        if uid in self.files:
            probe.close()
        else:
            if self.started:
                try:
                    with shared_read(Path(str(self.log)+".1"), self.root) as previous:
                        pst = os.fstat(previous.fileno())
                        if (pst.st_dev, pst.st_ino) not in self.files:
                            self.gap("rotation_chain_gap", note="An intervening generation may be unobserved")
                except OSError:
                    self.gap("rotation_chain_unknown")
            if len(self.files) == 4:
                _, old = self.files.popitem(last=False)
                self.gap("reader_backlog_evicted", unread=max(0, os.fstat(old[0].fileno()).st_size-old[0].tell()))
                old[0].close()
            # Existing history is excluded. Newly rotated files start at zero;
            # retained share-delete handles drain old tails even after unlink.
            if not self.started:
                probe.seek(0, 2)
            offset = probe.tell()
            probe.seek(max(0, offset-32))
            anchor = probe.read(offset-probe.tell())
            self.files[uid] = [probe, b"", anchor]
        self.started = True
        for key, item in list(self.files.items()):
            f, partial, anchor = item
            size, offset = os.fstat(f.fileno()).st_size, f.tell()
            if size < offset:
                self.gap("log_truncated", unread=offset-size)
                f.seek(0)
                partial = b""
                item[2] = b""
            elif anchor:
                f.seek(offset-len(anchor))
                if f.read(len(anchor)) != anchor:
                    self.gap("copytruncate_or_prefix_replaced")
                    f.seek(0)
                    partial = b""
                    item[2] = b""
            data = f.read(CHUNK)
            if data:
                item[2] = data[-32:]
            parts = (partial + data).split(b"\n")
            item[1] = parts.pop()
            for line in parts:
                if len(line) > 65536:
                    self.gap("oversized_record", skipped_bytes=len(line))
                    continue
                try:
                    self.handle(json.loads(line))
                except (ValueError, UnicodeError):
                    self.gap("invalid_record")
            if len(item[1]) > 65536:
                self.gap("partial_record_overflow", skipped_bytes=len(item[1]))
                item[1] = b""
            if key != uid and f.tell() >= os.fstat(f.fileno()).st_size:
                if item[1]:
                    self.gap("rotated_partial_record", skipped_bytes=len(item[1]))
                f.close()
                del self.files[key]

    def beat(self):
        self.write(dict(kind="heartbeat", utc=utc(), events=self.events, udp_counts=dict(self.udp),
                        gaps=self.gaps, known_connections=len(self.connections), connection_evictions=self.evictions,
                        pending_evictions=self.pending_evictions,
                        unattributed=self.unattributed, first_log_time=self.first, last_log_time=self.last,
                        note="Pre-start connections may be unattributed; no events is not proof of no disconnect."))
        self.udp.clear()

    def close(self, reason):
        if self.closed:
            return
        pending_bytes = sum(len(item[1]) for item in self.files.values())
        for f, _, _ in self.files.values():
            f.close()
        self.files.clear()
        self.write(dict(kind="end", utc=utc(), reason=reason, events=self.events, gaps=self.gaps,
                        first_log_time=self.first, last_log_time=self.last,
                        incomplete_line_bytes=pending_bytes,
                        note="No events is not proof of no disconnect."), final=True)
        self.closed = True


def output_path(value, server_root, share=OUTPUT_ROOT):
    path = Path(value)
    if not path.parent.is_dir() or not inside(share, path.parent) or inside(server_root, path.parent):
        raise ValueError("Output must be under the existing redirected client share")
    if path.exists() or path.is_symlink():
        raise ValueError("Output must be a new regular file")
    return path


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--root", default=r"E:\Games\QQTang-Server", type=Path)
    p.add_argument("--account", required=True)
    p.add_argument("--output", required=True)
    p.add_argument("--seconds", default=14400, type=float)
    a = p.parse_args()
    if os.name != "nt" or not a.account.isdecimal() or not 0 < int(a.account) <= 0xffffffff:
        p.error("Windows and a valid uint32 account are required")
    if not math.isfinite(a.seconds) or not 0 < a.seconds <= 14400:
        p.error("Observation must be >0 and <=14400 seconds")
    root = a.root.resolve(strict=True)
    config = root / "configs/server-directory-local-ui.json"
    if not inside(root, config) or config.stat().st_size > 65536:
        p.error("Config path/size rejected")
    cfg = json.loads(config.read_text("utf-8-sig"))
    configured = Path(cfg["log_file"])
    candidates = [configured] if configured.is_absolute() else [config.parent/configured, root/configured]
    log = next((f for f in candidates if f.is_file() and inside(root, f)), None)
    if log is None:
        p.error("Configured log is unavailable inside the server root")
    out = output_path(a.output, root)
    with out.open("xb") as stream:
        tail = Tail(stream, a.account, log, root)
        reason = "duration_limit"
        deadline, beat = time.monotonic()+a.seconds, time.monotonic()
        try:
            tail.write(dict(kind="start", utc=utc(), account=a.account, seconds=a.seconds, max_bytes=CAP,
                            mode="from_eof", note="Read-only; pre-start history and connection identities are not covered."))
            while time.monotonic() < deadline:
                if out.with_suffix(".stop").exists():
                    reason = "operator_stop"
                    break
                tail.poll()
                if time.monotonic() >= beat:
                    tail.beat()
                    beat = time.monotonic()+10
                time.sleep(min(2, max(0, deadline-time.monotonic())))
        except Full:
            reason = "capacity_limit"
        except (OSError, ValueError, KeyboardInterrupt) as error:
            reason = "error_"+type(error).__name__
        finally:
            tail.close(reason)


if __name__ == "__main__":
    main()
