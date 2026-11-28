"""One authorised account, one server-observed game. Outputs aggregate evidence only."""
import argparse
import ctypes
import datetime as dt
import json
import os
from pathlib import Path
import tempfile
import time
import uuid
from contextlib import closing

import store
from tail import Tail
from timeline import Timeline


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat(timespec="microseconds")


def publish(path, value):
    fd, name = tempfile.mkstemp(dir=path.parent, prefix=".state-", suffix=".tmp")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            json.dump(value, handle, ensure_ascii=False, separators=(",", ":"), allow_nan=False)
        # A brief external reader can hold the old name open on Windows.
        for attempt in range(8):
            try:
                os.replace(name, path)
                break
            except PermissionError:
                if attempt == 7:
                    raise
                time.sleep(.04)
    finally:
        Path(name).unlink(missing_ok=True)


class ProcessCounters:
    """Public Windows process counters. CPU is expressed in logical cores."""
    def __init__(self, pid):
        self.handle = None
        self.prev = None
        self.samples = 0
        self.cpu_time = self.wall_time = self.peak = 0.
        if os.name == "nt" and pid:
            self.k = ctypes.WinDLL("kernel32", use_last_error=True)
            self.k.OpenProcess.argtypes = [ctypes.c_uint32, ctypes.c_int, ctypes.c_uint32]
            self.k.OpenProcess.restype = ctypes.c_void_p
            self.k.WaitForSingleObject.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
            self.k.WaitForSingleObject.restype = ctypes.c_uint32
            self.k.GetProcessTimes.argtypes = [ctypes.c_void_p] + [ctypes.c_void_p] * 4
            self.k.CloseHandle.argtypes = [ctypes.c_void_p]
            self.handle = self.k.OpenProcess(0x100000 | 0x1000, 0, pid)

    def exited(self):
        return bool(self.handle and self.k.WaitForSingleObject(self.handle, 0) == 0)

    def sample(self, mono):
        if not self.handle:
            return
        counters = [ctypes.c_uint64() for _ in range(4)]
        if self.k.GetProcessTimes(self.handle, *(ctypes.byref(v) for v in counters)):
            current = (counters[2].value + counters[3].value) / 1e7
            if self.prev:
                elapsed = mono - self.prev[0]
                used = current - self.prev[1]
                if elapsed > 0 and used >= 0:
                    self.cpu_time += used
                    self.wall_time += elapsed
                    self.peak = max(self.peak, used / elapsed)
                    self.samples += 1
            self.prev = (mono, current)

    def summary(self):
        return {"scope": "game_server_process_during_observed_match", "samples": self.samples,
                "mean_cpu_cores": round(self.cpu_time/self.wall_time, 3) if self.wall_time else None,
                "peak_cpu_cores": round(self.peak, 3) if self.samples else None}

    def close(self):
        if self.handle:
            self.k.CloseHandle(self.handle)
            self.handle = None


def disposition(snapshot, receipt, age_from_end, age_from_receipt, exited):
    if snapshot["completed"] and receipt.get("status") == "final":
        return "finished", "room_completed_and_target_settled"
    if snapshot["terminal"] and snapshot["terminal_reason"] != "whole_match_completion":
        return "partial", snapshot["terminal_reason"]
    if snapshot["completed"] and age_from_end is not None and age_from_end >= 45:
        return "partial", "room_completed_target_settlement_unverified"
    # The server does not always log the room completion. A competitive receipt
    # or a winning final adventure ledger proves the account finished its run.
    if age_from_receipt is not None and age_from_receipt >= 20:
        if receipt.get("status") == "final" and (
                receipt.get("mode") == "competitive" or receipt.get("won") is True):
            return "finished", "target_settled_room_completion_unobserved"
    if exited:
        return "partial", "observed_server_process_exited"
    return snapshot["phase"], None


def observe(log, database, directory, uin, run_id, pid):
    directory = Path(directory)
    directory.mkdir(exist_ok=False)
    out = directory / "state.json"
    armed = utc()
    state = {"schema": "qqt-one-game-v1", "run_id": run_id, "armed_utc": armed,
             "phase": "arming", "updated_utc": armed}
    publish(out, state)
    try:
        if not Path(log).is_file():
            raise FileNotFoundError("LOG_UNAVAILABLE")
        with closing(Tail(log)) as tail, closing(ProcessCounters(pid)) as metrics:
            if not tail.started:
                raise FileNotFoundError("LOG_UNAVAILABLE")
            initial = store.opening(database, uin)
            tracker = Timeline(uin, armed)
            pending = {"status": "pending"}
            next_db = next_cpu = next_publish = 0.
            end_seen = receipt_seen = manual_end = None
            recovery = {}
            last_phase = None
            while True:
                rows = tail.poll()
                for row in rows:
                    tracker.feed(row)
                snap = tracker.snapshot()
                now = time.monotonic()
                if snap["game_id"] and now >= next_cpu:
                    metrics.sample(now)
                    next_cpu = now + 2
                if snap["completed"] and end_seen is None:
                    end_seen = now
                if manual_end is None and (directory/"operator-ended.flag").is_file():
                    manual_end, next_db = now, now
                if now >= next_db:
                    if snap["game_id"]:
                        pending = store.ledger(database, uin, snap["game_id"], armed, initial, snap.get("mode"))
                    else:
                        recovery = store.discover_settlements(database, uin, armed, initial)
                        if recovery.get("status") == "confirmed" and len(recovery["candidates"]) == 1:
                            pending = recovery["candidates"][0]
                    if pending.get("status") == "final" and receipt_seen is None:
                        receipt_seen = now
                    next_db = now + (3 if manual_end is not None or snap["completed"] or snap["phase"] == "settling" else 12)
                phase, reason = disposition(snap, pending,
                    now-end_seen if end_seen is not None else None,
                    now-receipt_seen if receipt_seen is not None else None, metrics.exited())
                if not snap["game_id"] and pending.get("status") == "final":
                    phase, reason = "partial", "target_settled_without_observed_scene_start"
                elif not reason and manual_end is not None and now-manual_end >= 12:
                    phase, reason = "partial", "operator_reported_end_unconfirmed_room_completion"
                if now >= next_publish or phase != last_phase or reason is not None:
                    health = tail.health()
                    if recovery and not snap["game_id"]:
                        health["settlement_discovery_status"] = recovery.get("status")
                        health["fresh_target_reward_events"] = recovery.get("fresh_events")
                    state.update(phase=phase, reason=reason, updated_utc=utc(), timeline=snap,
                        ledger=pending, coverage=health, server_metrics=metrics.summary(),
                        account_baseline_status=initial.get("status"))
                    publish(out, state)
                    last_phase, next_publish = phase, now + 3
                if reason is not None:
                    return
                time.sleep(.05 if len(rows) >= tail.MAX_LINES else .30)
    except Exception as exc:
        state.update(phase="partial" if state.get("timeline", {}).get("game_id") else "error",
                     reason="collector_" + type(exc).__name__, updated_utc=utc())
        publish(out, state)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--log", required=True)
    parser.add_argument("--db", required=True)
    parser.add_argument("--root", required=True)
    parser.add_argument("--uin", required=True, type=int)
    parser.add_argument("--run-id", required=True)
    parser.add_argument("--pid", required=True, type=int)
    args = parser.parse_args()
    if str(uuid.UUID(args.run_id)) != args.run_id or not 0 < args.uin < 2**32 or args.pid < 1:
        parser.error("invalid observation identity")
    observe(args.log, args.db, Path(args.root)/args.run_id, args.uin, args.run_id, args.pid)


if __name__ == "__main__":
    main()
