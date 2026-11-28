"""Fail-closed target guard for the private movement probe (fixture-testable).

This module is the small decision layer used by ``run.py``'s movement
scenarios.  It performs no Win32 call, opens no process and posts no message
by itself: the caller injects the already-verified desktop/process/window
probes and the already-bound ``PostMessageW`` wrapper.  The synthetic test
``private_input_guard_test.py`` drives it with fakes only; it never starts a
Client, server or helper.

Rules enforced here (every WM_KEYDOWN and WM_KEYUP):

* the calling thread is on the verified owned, non-input desktop and on the
  same desktop that was pinned before the case;
* the already-open case process (same PID + image path + creation FILETIME)
  is still alive -- no other Client is resolved or accepted;
* the cached HWND still exists, still belongs to that PID, still lives on the
  pinned window thread and desktop, is still ``QQTangWinClass`` and its
  registered ANSI class procedure is still ``0x623800`` (read with
  ``GetClassLongPtrA(GCLP_WNDPROC)`` by the caller; the Unicode getter may
  return an opaque handle and is never compared);
* only the cached HWND is ever posted to; a vanished target fails closed and
  the cached HWND is never re-resolved to a new window;
* movement is claimed only from a real local-actor position delta (>= 0.5 px),
  never from PostMessageW success;
* sleeps and message counts are bounded and respect the case deadline and an
  injected stop callable; pressed keys are released in a ``finally`` path only
  while the same target stays provable.

No SetForegroundWindow / SetActiveWindow / AttachThreadInput / SwitchDesktop /
SetThreadDesktop / SendInput / keybd_event / mouse_event / BlockInput call is
made by this module, and the static test asserts it.
"""
from __future__ import annotations

import math
import os
from pathlib import Path
import time

SCHEMA = 'qqt-peer-private-input-guard-v1'
MOVEMENT_SCENARIOS = ('move-probe', 'move-loop', 'stop-turn')
MIN_DISPLACEMENT_PX = 0.5
DEFAULT_MAX_EVENTS = 48
DEFAULT_MAX_HOLD_MS = 2000
SLEEP_SLICE_MS = 50
QA_ADMISSION_SCHEMA = 'qqt-root-qa-renderer-admission-v1'
QA_PURPOSE = 'private-renderer-exploration'


class InputGuardRefusal(RuntimeError):
    """Refused private input; ``.reason`` and ``.report`` carry the evidence."""

    def __init__(self, reason, report):
        super().__init__('private input refused: %s' % reason)
        self.reason = reason
        self.report = report


def _norm_path(value):
    if value is None:
        return None
    return os.path.normcase(os.path.normpath(str(value)))


def displacement_px(before, after):
    """Euclidean distance between two sampled local-actor positions."""
    return math.hypot(float(after['x']) - float(before['x']),
                      float(after['y']) - float(before['y']))


def movement_verdict(before, after, threshold=MIN_DISPLACEMENT_PX):
    """A key only counts as movement when the real actor position moved."""
    delta = displacement_px(before, after)
    return {'delta_px': round(delta, 3), 'threshold_px': float(threshold),
            'moved': delta >= float(threshold),
            'source': 'local_actor_position_readback'}


def _desktop_reasons(desktop, expected_name=None):
    reasons = []
    if not isinstance(desktop, dict):
        return ['desktop_identity_missing']
    if desktop.get('verified') is not True:
        reasons.append('desktop_identity_unverified')
    if desktop.get('current_desktop_owned') is not True:
        reasons.append('desktop_not_this_own_prefix')
    if desktop.get('input_distinct') is not True:
        reasons.append('desktop_not_distinct_from_input')
    if desktop.get('window_station_is_winsta0') is not True:
        reasons.append('desktop_is_not_winsta0')
    current = str(desktop.get('current_desktop') or '')
    input_name = str(desktop.get('input_desktop') or '')
    if not current:
        reasons.append('current_desktop_unknown')
    if not input_name:
        reasons.append('input_desktop_unknown')
    if current and input_name and current.casefold() == input_name.casefold():
        reasons.append('current_desktop_is_input')
    if desktop.get('expected_name_matches') is False:
        reasons.append('expected_desktop_name_mismatch')
    if expected_name and current and current.casefold() != str(expected_name).casefold():
        reasons.append('current_desktop_differs_from_expected_name')
    return reasons


def movement_admission(scenario, *, qa_admission, desktop, deadline_text=None):
    """Pure admission decision for move-probe/move-loop/stop-turn.

    ``passive`` needs no QA admission.  A movement scenario is admitted only
    for an issued Root QA renderer admission (``ROOT-QA-ADMISSION.json`` parsed
    by ``qa_renderer.load_admission``) on a verified owned non-input desktop,
    with an explicit bounded deadline.  Default/unknown desktops and movement
    without a QA admission stay refused.
    """
    if scenario == 'passive':
        return {'schema': SCHEMA + '-admission', 'scenario': scenario,
                'mode': 'passive', 'allowed': True, 'reasons': [],
                'qa_admission': None, 'desktop': desktop.get('current_desktop')
                if isinstance(desktop, dict) else None}
    reasons = []
    if scenario not in MOVEMENT_SCENARIOS:
        reasons.append('unknown_scenario')
    if not isinstance(qa_admission, dict):
        reasons.append('movement_requires_issued_root_qa_admission')
    else:
        if qa_admission.get('schema') != QA_ADMISSION_SCHEMA:
            reasons.append('qa_admission_schema_mismatch')
        if qa_admission.get('purpose') != QA_PURPOSE:
            reasons.append('qa_admission_purpose_mismatch')
        approval = qa_admission.get('approval')
        if not isinstance(approval, dict):
            reasons.append('qa_admission_approval_missing')
        else:
            if approval.get('authority') != 'Root':
                reasons.append('qa_admission_not_root_authority')
            if approval.get('scope') != 'private-desktop-qa-only':
                reasons.append('qa_admission_scope_mismatch')
            if approval.get('product_install') is not False:
                reasons.append('qa_admission_product_install_not_false')
            if approval.get('ds_pair_review_is_not_authority') is not True:
                reasons.append('qa_admission_ds_review_authority_invalid')
        if not qa_admission.get('admission_path') or not qa_admission.get(
                'admission_sha256'):
            reasons.append('qa_admission_receipt_missing')
    reasons.extend(_desktop_reasons(desktop))
    if not deadline_text:
        reasons.append('movement_requires_explicit_deadline')
    return {'schema': SCHEMA + '-admission', 'scenario': scenario,
            'mode': 'movement', 'allowed': not reasons, 'reasons': reasons,
            'qa_admission': ({key: qa_admission.get(key) for key in
                              ('admission_path', 'admission_sha256',
                               'pyd_kind', 'pyd_sha256', 'core_sha256')}
                             if isinstance(qa_admission, dict) else None),
            'desktop': (desktop.get('current_desktop')
                        if isinstance(desktop, dict) else None),
            'deadline': deadline_text}


class TargetPin:
    """Immutable identity of the one window/process this case may post to."""

    __slots__ = ('role', 'pid', 'created_filetime', 'client_path', 'hwnd',
                 'window_thread_id', 'main_thread_id', 'desktop_name',
                 'window_class', 'window_proc')

    def __init__(self, role, pid, created_filetime, client_path, hwnd,
                 window_thread_id, desktop_name, *, main_thread_id=None,
                 window_class='QQTangWinClass', window_proc=0x623800):
        self.role = str(role)
        self.pid = int(pid)
        self.created_filetime = int(created_filetime)
        self.client_path = str(client_path)
        self.hwnd = int(hwnd)
        self.window_thread_id = int(window_thread_id)
        self.main_thread_id = (int(main_thread_id)
                               if main_thread_id is not None else None)
        self.desktop_name = str(desktop_name)
        self.window_class = str(window_class)
        self.window_proc = int(window_proc)

    def as_dict(self):
        return {'role': self.role, 'pid': self.pid,
                'created_filetime': self.created_filetime,
                'client_path': self.client_path, 'hwnd': self.hwnd,
                'window_thread_id': self.window_thread_id,
                'main_thread_id': self.main_thread_id,
                'desktop': self.desktop_name,
                'window_class': self.window_class,
                'window_proc': hex(self.window_proc)}


def target_verdict(pin, observed):
    """Compare live observations with the pinned identity; fail closed."""
    reasons = []
    desktop = (observed or {}).get('desktop')
    reasons.extend(_desktop_reasons(desktop))
    current = (desktop or {}).get('current_desktop')
    if current and str(current).casefold() != pin.desktop_name.casefold():
        reasons.append('desktop_changed_since_pin')
    process = (observed or {}).get('process')
    if not isinstance(process, dict):
        reasons.append('process_identity_missing')
    else:
        if process.get('alive') is not True:
            reasons.append('process_not_alive')
        if _norm_path(process.get('path')) != _norm_path(pin.client_path):
            reasons.append('process_path_mismatch')
        if int(process.get('created_filetime') or 0) != pin.created_filetime:
            reasons.append('process_creation_time_mismatch')
    window = (observed or {}).get('window')
    if not isinstance(window, dict):
        reasons.append('window_identity_missing')
    else:
        if window.get('exists') is not True:
            reasons.append('window_missing')
        if int(window.get('hwnd') or 0) != pin.hwnd:
            reasons.append('window_hwnd_changed')
        if int(window.get('pid') or 0) != pin.pid:
            reasons.append('window_owner_pid_mismatch')
        if int(window.get('thread_id') or 0) != pin.window_thread_id:
            reasons.append('window_thread_changed')
        if window.get('class') != pin.window_class:
            reasons.append('window_class_mismatch')
        if int(window.get('registered_class_proc') or 0) != pin.window_proc:
            reasons.append('window_registered_class_proc_mismatch')
        thread_desktop = window.get('thread_desktop')
        if not thread_desktop:
            reasons.append('window_thread_desktop_unknown')
        elif str(thread_desktop).casefold() != pin.desktop_name.casefold():
            reasons.append('window_thread_desktop_mismatch')
    return {'ok': not reasons, 'reasons': reasons, 'observed': observed,
            'pin': pin.as_dict()}


class GuardedTarget:
    """Bounded, verified WM_KEYDOWN/WM_KEYUP channel for one pinned target."""

    def __init__(self, pin, *, verify, post, clock=time.monotonic,
                 sleep=time.sleep, deadline=None, stop=None,
                 max_events=DEFAULT_MAX_EVENTS,
                 max_hold_ms=DEFAULT_MAX_HOLD_MS,
                 threshold=MIN_DISPLACEMENT_PX):
        self.pin = pin
        self._verify = verify
        self._post = post
        self.clock = clock
        self.sleep = sleep
        self.deadline = deadline
        self.stop = stop
        self.max_events = int(max_events)
        self.max_hold_ms = int(max_hold_ms)
        self.threshold = float(threshold)
        self.started = float(clock())
        self.pressed = []
        self.unreleased = []
        self.events = []
        self.verifications = []
        self.refusals = []

    # --- evidence ---------------------------------------------------------
    def _offset_ms(self):
        return int((self.clock() - self.started) * 1000)

    def summary(self):
        return {
            'schema': SCHEMA,
            'pin': self.pin.as_dict(),
            'events': list(self.events),
            'verifications': [{'step': row['step'],
                               'ok': row['verdict']['ok'],
                               'reasons': row['verdict']['reasons']}
                              for row in self.verifications],
            'pressed': list(self.pressed),
            'unreleased': list(self.unreleased),
            'refusals': list(self.refusals[-4:]),
            'counts': {'key_events': len(self.events),
                       'verifications': len(self.verifications)},
            'limits': {'max_events': self.max_events,
                       'max_hold_ms': self.max_hold_ms,
                       'threshold_px': self.threshold,
                       'deadline_set': self.deadline is not None,
                       'stop_wired': self.stop is not None},
            'rules': ('verified owned non-input desktop before every '
                      'WM_KEYDOWN/WM_KEYUP; pinned PID/path/creation time, '
                      'HWND, window thread desktop, QQTangWinClass and '
                      'registered class proc 0x623800; post only to the cached '
                      'HWND; release only while the same target stays proven'),
        }

    def _refuse(self, reason, step=None, enforce_stop=True):
        record = {'reason': reason, 'step': step,
                  'offset_ms': self._offset_ms()}
        self.refusals.append(record)
        raise InputGuardRefusal(reason, self.summary())

    def _check_stop(self, step):
        if self.stop is not None and self.stop():
            self._refuse('stop_requested_at_' + str(step), step)
        if self.deadline is not None and self.clock() >= self.deadline:
            self._refuse('deadline_reached_at_' + str(step), step)

    # --- verification -----------------------------------------------------
    def verify(self, step, *, enforce_stop=True):
        if enforce_stop:
            self._check_stop(step)
        try:
            observed = self._verify()
        except Exception as error:  # fail closed on any probe error
            self._refuse('identity_probe_failed_at_%s:%s' % (step, error), step)
        verdict = target_verdict(self.pin, observed)
        self.verifications.append({'step': step, 'verdict': verdict})
        if not verdict['ok']:
            self._refuse('target_unverified_at_%s:%s'
                         % (step, ','.join(verdict['reasons'])), step)
        return verdict

    # --- message posting --------------------------------------------------
    def _record(self, event, vk, detail=None, **extra):
        record = {'event': event, 'vk': int(vk),
                  'offset_ms': self._offset_ms(), 'pin_hwnd': self.pin.hwnd}
        if detail is not None:
            record['detail'] = detail
        record.update(extra)
        self.events.append(record)
        # Releases are safety posts and may exceed the press budget by at most
        # the pressed-key count; presses are budgeted before they are sent.
        return record

    def press(self, vk):
        self.verify('keydown_%d' % int(vk))
        if len(self.events) >= self.max_events:
            self._refuse('event_budget_exhausted', 'keydown_%d' % int(vk))
        try:
            ok, detail = self._post(int(vk), True)
        except BaseException:
            # The message may have been queued; keep it for the finally path.
            if int(vk) not in self.pressed:
                self.pressed.append(int(vk))
            raise
        if not ok:
            self._refuse('keydown_post_failed', 'keydown_%d' % int(vk))
        if int(vk) not in self.pressed:
            self.pressed.append(int(vk))
        self._record('keydown', vk, detail)
        return detail

    def release(self, vk, *, reason='keyup'):
        # A safety keyup is still attempted after the deadline/stop; the
        # identity gate above is what must stay provable.
        self.verify('keyup_%d' % int(vk), enforce_stop=False)
        ok, detail = self._post(int(vk), False)
        if not ok:
            self._refuse('keyup_post_failed', 'keyup_%d' % int(vk))
        if int(vk) in self.pressed:
            self.pressed.remove(int(vk))
        self._record('keyup', vk, detail, release_reason=reason)
        return detail

    def release_all(self, reason='finally'):
        """Best-effort keyups, each only while the same target is still proven."""
        results = []
        for vk in list(self.pressed):
            try:
                self.release(vk, reason=reason)
                results.append({'vk': vk, 'released': True, 'reason': reason})
            except BaseException as error:
                if vk not in self.unreleased:
                    self.unreleased.append(vk)
                results.append({'vk': vk, 'released': False, 'reason': reason,
                                'error': str(error)})
        return results

    # --- bounded, stop-aware hold ----------------------------------------
    def hold(self, millis, *, step='hold'):
        millis = int(millis)
        if millis < 0:
            self._refuse('negative_hold', step)
        if millis > self.max_hold_ms:
            self._refuse('hold_exceeds_budget_%dms' % self.max_hold_ms, step)
        self._check_stop(step)
        remaining = millis
        truncated = False
        if self.deadline is not None:
            left_ms = int((self.deadline - self.clock()) * 1000)
            if left_ms <= 0:
                self._refuse('deadline_reached_at_' + step, step)
            if left_ms < remaining:
                remaining = left_ms
                truncated = True
        while remaining > 0:
            slice_ms = min(remaining, SLEEP_SLICE_MS)
            self.sleep(slice_ms / 1000.0)
            remaining -= slice_ms
            if self.stop is not None and self.stop():
                self._refuse('stop_requested_at_' + step, step)
            if (self.deadline is not None and remaining > 0
                    and self.clock() >= self.deadline):
                self._refuse('deadline_reached_at_' + step, step)
        if truncated:
            # The requested hold was cut short by the case deadline.  Even if
            # the sliced sleep landed just before it, the plan is incomplete
            # and must not be reported as a complete pass.  The caller's
            # finally keyup path still runs, so the pressed key is released on
            # the same verified target.
            self._refuse('hold_truncated_by_deadline_at_' + step, step)
        return self._offset_ms()
