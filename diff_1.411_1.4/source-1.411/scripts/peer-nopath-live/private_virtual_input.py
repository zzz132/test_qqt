"""Strict offline driver for the QA-only private direction input pyd.

The real adapter starts unbound: before the first arm, ``installed`` may be 0
(the poll is installed by the arm call), ``same_binding`` is 0 and
``expected_actor_id`` is 0.  ``samples``/``zero_samples`` are process-lifetime
cumulative counters, so a hold is proven by a *delta* (samples up, zero
unchanged) and a release is proven by the zero counter rising after the
release, never by ``samples > 0``.  After a completed release the adapter is
again unbound: ``armed``/``active``/``release_pending``/``same_binding`` are 0
and ``expected_actor_id`` is 0.

This module never touches a process by itself.  The caller injects the already
verified Py2.3 helper call (``runner``), a target re-proof (``verify_target``)
and the real native position read (``read_position``).  Holds are bounded by
the native TTL window minus real elapsed/RPC time; a direction that may have
been delivered is always released while the same target still proves, within a
fixed cleanup reserve, and never by extending the case deadline.
"""
from __future__ import annotations

import ast
import math
import time

SCHEMA = 'qqt-qa-private-virtual-input-v1'
MASK_BITS = {'left': 1, 'right': 2, 'up': 4, 'down': 8}
TTL_MIN_MS = 1
TTL_MAX_MS = 2000
DEFAULT_TTL_MS = 400
MIN_DISPLACEMENT_PX = 1.0
STOP_OBSERVE_MS = 500
MAX_TOTAL_HOLD_MS = 6000
# Never sleep into the final part of the native TTL window; the RPC that
# follows the sleep must still observe an active, same-binding direction.
WINDOW_RESERVE_MS = 60
MIN_ACTIVE_WINDOW_MS = 80
# Release is a zero write, but the device buffer is only consumed by the next
# native poll.  Confirm that consumption in bounded polls before claiming a
# release or observing the stop.
RELEASE_CONFIRM_TIMEOUT_MS = 600
RELEASE_CONFIRM_SLICE_MS = 50
RELEASE_TOTAL_BOUND_MS = 800
CLEANUP_RESERVE_MS = 500
STATUS_FIELDS = (
    'installed', 'armed', 'active', 'release_pending', 'last_code',
    'context_code', 'same_binding', 'sequence', 'mask', 'ttl_ms',
    'expected_actor_id', 'actor_id', 'ui_thread_id', 'scene_generation_low',
    'scene_generation_high', 'remaining_ms', 'refusals', 'releases', 'samples',
    'zero_samples', 'arm_clock', 'last_poll_clock', 'codes_packed')
ARM_FIELDS = ('ok', 'code', 'sequence', 'active', 'remaining_ms', 'installed')
CODE_OK = 0


class VirtualInputRefusal(RuntimeError):
    def __init__(self, reason, report=None):
        super().__init__('QA virtual input refused: %s' % reason)
        self.reason = reason
        self.report = report or {}


def is_qa_input_kind(admission):
    return bool(isinstance(admission, dict)
                and admission.get('pyd_kind') == 'v2-private-input-qa-root-build')


def flag_admission_errors(args, admission):
    """Explicit --qa-virtual-input gate; refuses old pairs and vice versa."""
    wanted = bool(getattr(args, 'qa_virtual_input', False))
    scenario = getattr(args, 'scenario', 'passive')
    reasons = []
    if wanted:
        if not is_qa_input_kind(admission):
            reasons.append('qa_virtual_input_requires_private_input_pyd_admission')
        if scenario not in ('move-probe', 'move-loop', 'stop-turn'):
            reasons.append('qa_virtual_input_requires_movement_scenario')
    elif is_qa_input_kind(admission):
        reasons.append('private_input_pyd_requires_explicit_qa_virtual_input')
    return reasons


def validate_arm_args(mask, ttl_ms, actor_id):
    try:
        mask, ttl_ms, actor_id = int(mask), int(ttl_ms), int(actor_id)
    except (TypeError, ValueError):
        raise VirtualInputRefusal('non_integer_arm_arguments')
    if not 0 <= mask <= 15:
        raise VirtualInputRefusal('mask_outside_0_15')
    if not TTL_MIN_MS <= ttl_ms <= TTL_MAX_MS:
        raise VirtualInputRefusal('ttl_outside_1_2000')
    if actor_id <= 0 or actor_id > 0xffff:
        raise VirtualInputRefusal('actor_id_outside_u16')
    return {'mask': mask, 'ttl_ms': ttl_ms, 'actor_id': actor_id}


def _ints(text, count, label):
    try:
        value = ast.literal_eval(str(text).strip())
    except (ValueError, SyntaxError):
        raise VirtualInputRefusal('%s_result_not_a_tuple' % label)
    if not isinstance(value, (tuple, list)) or len(value) != count:
        raise VirtualInputRefusal('%s_result_arity_invalid' % label)
    result = []
    for item in value:
        if isinstance(item, bool) or not isinstance(item, int):
            raise VirtualInputRefusal('%s_result_not_integers' % label)
        result.append(int(item))
    return result


def _int32(value):
    value = int(value) & 0xffffffff
    return value - 0x100000000 if value & 0x80000000 else value


def parse_arm_result(text):
    values = _ints(text, len(ARM_FIELDS), 'arm')
    if values[0] not in (0, 1) or values[1] < 0 or values[1] > 21:
        raise VirtualInputRefusal('arm_result_out_of_contract')
    parsed = dict(zip(ARM_FIELDS, values))
    parsed['ok'] = values[0] == 1 and values[1] == CODE_OK
    return parsed


def parse_status_result(text):
    values = _ints(text, len(STATUS_FIELDS), 'status')
    status = dict(zip(STATUS_FIELDS, values))
    for name in ('scene_generation_low', 'scene_generation_high'):
        status[name] = _int32(status[name])
    status['scene_generation'] = ((status['scene_generation_low'] & 0xffffffff)
                                  | ((status['scene_generation_high'] & 0xffffffff)
                                     << 32))
    return status


def initial_verdict(status, *, expected_actor_id):
    """Pre-arm state contract: unbound is expected, real context is required."""
    reasons = []
    if status.get('context_code') != 0:
        reasons.append('context_code_%d' % status.get('context_code', -1))
    if status.get('actor_id') != expected_actor_id:
        reasons.append('actor_id_mismatch')
    if int(status.get('scene_generation', 0)) == 0:
        reasons.append('context_revision_zero')
    if status.get('same_binding') not in (0, 1):
        reasons.append('same_binding_invalid')
    return {'ok': not reasons, 'reasons': reasons,
            'installed': status.get('installed'),
            'same_binding': status.get('same_binding')}


def bound_verdict(status, *, expected_actor_id, scene_generation, arm,
                  sample_before, zero_before):
    """One status sample taken while a direction is expected to be active.

    Counters are cumulative: the sample must show a strict samples delta and an
    unchanged zero counter relative to the hold baseline, and the arm identity
    (sequence/mask/TTL/generation/expected actor) must still match.
    """
    reasons = []
    if status.get('installed') != 1:
        reasons.append('poll_not_installed')
    if status.get('context_code') != 0:
        reasons.append('context_code_%d' % status.get('context_code', -1))
    if status.get('same_binding') != 1:
        reasons.append('context_binding_lost')
    if status.get('active') != 1:
        reasons.append('direction_not_active')
    if status.get('actor_id') != expected_actor_id:
        reasons.append('actor_id_changed')
    if status.get('expected_actor_id') != expected_actor_id:
        reasons.append('arm_actor_id_changed')
    if int(status.get('scene_generation', 0)) != int(scene_generation):
        reasons.append('context_revision_changed')
    if arm is not None:
        if status.get('sequence') != arm.get('sequence'):
            reasons.append('sequence_mismatch')
        if status.get('mask') != arm.get('mask'):
            reasons.append('mask_mismatch')
        if status.get('ttl_ms') != arm.get('ttl_ms'):
            reasons.append('ttl_mismatch')
    if int(status.get('samples', 0)) <= int(sample_before):
        reasons.append('no_new_device_sample')
    if int(status.get('zero_samples', 0)) != int(zero_before):
        reasons.append('unexpected_zero_sample')
    return {'ok': not reasons, 'reasons': reasons,
            'samples': status.get('samples'),
            'zero_samples': status.get('zero_samples')}


def released_verdict(status, *, expected_actor_id, scene_generation,
                     zero_before, sequence_min=None):
    """Post-release state: unbound again, with the zero write consumed."""
    reasons = []
    if status.get('installed') != 1:
        reasons.append('poll_not_installed')
    if status.get('context_code') != 0:
        reasons.append('context_code_%d' % status.get('context_code', -1))
    if status.get('actor_id') != expected_actor_id:
        reasons.append('actor_id_changed')
    if int(status.get('scene_generation', 0)) != int(scene_generation):
        reasons.append('context_revision_changed')
    if status.get('armed') != 0:
        reasons.append('still_armed')
    if status.get('active') != 0:
        reasons.append('still_active')
    if status.get('release_pending') != 0:
        reasons.append('release_pending')
    if status.get('same_binding') != 0:
        reasons.append('binding_not_cleared')
    if status.get('expected_actor_id') != 0:
        reasons.append('expected_actor_not_cleared')
    if status.get('mask') != 0 or status.get('ttl_ms') != 0:
        reasons.append('arm_fields_not_cleared')
    if int(status.get('zero_samples', 0)) < int(zero_before) + 1:
        reasons.append('release_zero_not_consumed')
    if sequence_min is not None and int(status.get('sequence', 0)) < int(sequence_min):
        reasons.append('sequence_moved_back')
    return {'ok': not reasons, 'reasons': reasons,
            'zero_samples': status.get('zero_samples'),
            'release_pending': status.get('release_pending')}


def displacement(before, after):
    return math.hypot(float(after['x']) - float(before['x']),
                      float(after['y']) - float(before['y']))


def movement_verdict(before, after, threshold=MIN_DISPLACEMENT_PX):
    delta = displacement(before, after)
    return {'delta_px': round(delta, 3), 'threshold_px': float(threshold),
            'moved': delta >= float(threshold),
            'actor_id_before': before.get('actor_id'),
            'actor_id_after': after.get('actor_id'),
            'source': 'native_local_actor_position'}


def plan_scenario(scenario, ttl_ms=DEFAULT_TTL_MS):
    """Bounded chunk plan; every direction hold is at most ``ttl_ms``."""
    ttl = max(TTL_MIN_MS, min(int(ttl_ms), TTL_MAX_MS))
    pause = max(150, ttl // 2)
    pause = min(pause, TTL_MAX_MS)
    if scenario == 'move-probe':
        return [(MASK_BITS['left'], ttl), (MASK_BITS['right'], ttl),
                (MASK_BITS['up'], ttl), (MASK_BITS['down'], ttl)]
    if scenario == 'move-loop':
        # Out-and-back route for the QA PVE 1800 AABB: hold right 900 ms,
        # pause 200 ms, return left 900 ms, pause 200 ms.  hold() still splits
        # each 900 ms leg into the existing TTL-bounded chunks (3 x 300 ms at
        # the default probe TTL) with an explicit confirmed release per chunk.
        # A wall-blocked direction may show no delta; at least one leg must
        # move >= 1 px and the actor must stop after the final release.
        return [(MASK_BITS['right'], 900), (0, 200),
                (MASK_BITS['left'], 900), (0, 200)]
    if scenario == 'stop-turn':
        return [(MASK_BITS['left'], ttl), (0, pause),
                (MASK_BITS['right'], ttl), (0, pause),
                (MASK_BITS['up'], ttl), (0, pause),
                (MASK_BITS['down'], ttl), (0, pause)]
    return []


class VirtualInputSession:
    """One bounded virtual-direction session against a pinned native target."""

    def __init__(self, *, runner, verify_target, read_position,
                 expected_actor_id, scene_generation, clock=time.monotonic,
                 sleep=time.sleep, deadline=None, stop=None,
                 ttl_ms=DEFAULT_TTL_MS, threshold=MIN_DISPLACEMENT_PX):
        self.runner = runner
        self.verify_target = verify_target
        self.read_position = read_position
        self.expected_actor_id = int(expected_actor_id)
        self.scene_generation = int(scene_generation)
        self.clock = clock
        self.sleep = sleep
        self.deadline = deadline
        self.stop = stop
        self.ttl_ms = validate_arm_args(1, ttl_ms, self.expected_actor_id)['ttl_ms']
        self.threshold = float(threshold)
        self.armed = False
        self.armed_mask = 0
        self.arm_sequence = None
        self.delivery_maybe = False
        self.released = 0
        self.events = []
        self.unreleased = []
        self.last_status = None
        self.last_release_status = None
        self.last_release_zero_before = 0
        self.started = float(clock())

    # --- bounded primitives -------------------------------------------------
    def _offset_ms(self):
        return int((self.clock() - self.started) * 1000)

    def _refuse(self, reason, step):
        raise VirtualInputRefusal(reason, {'step': step,
                                           'events': self.events,
                                           'offset_ms': self._offset_ms()})

    def _check(self, step):
        if self.stop is not None and self.stop():
            self._refuse('stop_requested_at_' + str(step), step)
        if self.deadline is not None and self.clock() >= self.deadline:
            self._refuse('deadline_reached_at_' + str(step), step)

    def _release_window(self, step):
        """Bound the release/cleanup window; never extend the case deadline."""
        bound = self.clock() + RELEASE_TOTAL_BOUND_MS / 1000.0
        if self.deadline is not None:
            bound = min(bound, self.deadline - CLEANUP_RESERVE_MS / 1000.0)
        if self.clock() >= bound:
            self._refuse('no_cleanup_reserve_at_' + str(step), step)
        return bound

    def _prove(self, step):
        try:
            verdict = self.verify_target()
        except Exception as error:
            self._refuse('target_probe_failed_at_%s:%s' % (step, error), step)
        if not isinstance(verdict, dict) or verdict.get('ok') is not True:
            reasons = (verdict or {}).get('reasons') if isinstance(verdict, dict) else None
            self._refuse('target_unverified_at_%s:%r' % (step, reasons), step)

    def _sleep(self, millis, step):
        remaining = int(millis)
        while remaining > 0:
            self._check(step)
            slice_ms = min(remaining, 50)
            self.sleep(slice_ms / 1000.0)
            remaining -= slice_ms

    def _status_once(self):
        self._check('status')
        self._prove('status')
        status = parse_status_result(self.runner('status'))
        self.last_status = status
        self.events.append({'event': 'status', 'offset_ms': self._offset_ms(),
                            'samples': status['samples'],
                            'zero_samples': status['zero_samples'],
                            'active': status['active'],
                            'same_binding': status['same_binding'],
                            'scene_generation': status['scene_generation']})
        return status

    # --- public calls -------------------------------------------------------
    def status(self):
        return self._status_once()

    def initial(self):
        """Read and validate the real pre-arm context; bind the generation."""
        status = self._status_once()
        verdict = initial_verdict(status,
                                  expected_actor_id=self.expected_actor_id)
        if not verdict['ok']:
            self._refuse('initial_context_%s' % ','.join(verdict['reasons']),
                         'initial')
        if int(status.get('scene_generation', 0)) != self.scene_generation:
            self._refuse('scene_generation_mismatch', 'initial')
        self.last_release_status = status
        return status

    def arm(self, mask, ttl_ms=None):
        ttl_ms = self.ttl_ms if ttl_ms is None else ttl_ms
        args = validate_arm_args(mask, ttl_ms, self.expected_actor_id)
        self._check('arm_%d' % args['mask'])
        self._prove('arm_%d' % args['mask'])
        if self.armed:
            self._refuse('arm_while_previous_direction_active', 'arm')
        if args['mask']:
            # The native call may have been delivered even if the helper result
            # file/parse fails; track it so cleanup still releases.
            self.delivery_maybe = True
            self.armed = True
            self.armed_mask = args['mask']
        text = self.runner('arm_direction', args['mask'], args['ttl_ms'],
                           self.expected_actor_id)
        arm = parse_arm_result(text)
        self.events.append({'event': 'arm', 'offset_ms': self._offset_ms(),
                            'mask': args['mask'], 'ttl_ms': args['ttl_ms'],
                            'ok': arm['ok'], 'code': arm['code'],
                            'sequence': arm['sequence'], 'active': arm['active'],
                            'installed': arm['installed']})
        if not arm['ok']:
            self.armed = False
            self.armed_mask = 0
            self.delivery_maybe = False
            self._refuse('arm_refused_code_%d' % arm['code'], 'arm')
        if arm['installed'] != 1:
            self._refuse('poll_not_installed', 'arm')
        if args['mask'] == 0:
            self.armed = False
            self.delivery_maybe = False
            self.released += 1
        else:
            self.armed = True
            self.armed_mask = args['mask']
            self.arm_sequence = arm['sequence']
        arm['mask'] = args['mask']
        arm['ttl_ms_reported'] = arm['remaining_ms']
        return arm

    def _confirm_released(self, zero_before, sequence_min, bound):
        """Poll the real status until the zero release is consumed, bounded."""
        attempts = []
        while self.clock() < bound:
            status = self._status_once()
            verdict = released_verdict(
                status, expected_actor_id=self.expected_actor_id,
                scene_generation=self.scene_generation,
                zero_before=zero_before, sequence_min=sequence_min)
            attempts.append({'zero_samples': status['zero_samples'],
                             'release_pending': status['release_pending'],
                             'ok': verdict['ok'],
                             'reasons': verdict['reasons']})
            if verdict['ok']:
                self.last_release_status = status
                return {'ok': True, 'attempts': attempts}
            self.sleep(RELEASE_CONFIRM_SLICE_MS / 1000.0)
        return {'ok': False, 'attempts': attempts}

    def release(self):
        """Explicit release; only for the same still-proven target.

        An ``ok`` return only means the zero intent was accepted; the release is
        confirmed when the cumulative zero counter rises and the binding clears.
        """
        if not (self.armed or self.delivery_maybe):
            return None
        try:
            bound = self._release_window('release')
            self._prove('release')
        except VirtualInputRefusal:
            if self.armed_mask and self.armed_mask not in self.unreleased:
                self.unreleased.append(self.armed_mask)
            self.armed = False
            self.delivery_maybe = False
            raise
        zero_before = int((self.last_status or {}).get('zero_samples', 0))
        self.last_release_zero_before = zero_before
        sequence_min = self.arm_sequence
        delivered_mask = self.armed_mask
        arm = None
        text = None
        try:
            text = self.runner('arm_direction', 0, self.ttl_ms,
                               self.expected_actor_id)
        except BaseException as error:
            self.events.append({'event': 'release_result_unknown',
                                'offset_ms': self._offset_ms(),
                                'error': str(error)})
        self.armed = False
        self.delivery_maybe = False
        self.armed_mask = 0
        if text is not None:
            try:
                arm = parse_arm_result(text)
                self.events.append({'event': 'release',
                                    'offset_ms': self._offset_ms(),
                                    'mask': 0, 'ok': arm['ok'],
                                    'code': arm['code']})
            except VirtualInputRefusal as error:
                self.events.append({'event': 'release_parse_failed',
                                    'offset_ms': self._offset_ms(),
                                    'error': str(error)})
        confirm = self._confirm_released(zero_before, sequence_min, bound)
        self.events.append({'event': 'release_confirm', 'offset_ms':
                            self._offset_ms(), 'ok': confirm['ok'],
                            'attempts': len(confirm['attempts'])})
        if not confirm['ok']:
            if delivered_mask and delivered_mask not in self.unreleased:
                self.unreleased.append(delivered_mask)
            self._refuse('release_zero_not_consumed', 'release')
        self.released += 1
        return {'arm': arm, 'confirm': confirm}

    def hold(self, mask, hold_ms):
        """One direction hold, split into short TTL-bounded chunks."""
        hold_ms = int(hold_ms)
        if hold_ms <= 0 or hold_ms > MAX_TOTAL_HOLD_MS:
            self._refuse('hold_outside_1_%dms' % MAX_TOTAL_HOLD_MS, 'hold')
        self._check('hold')
        before = self.read_position()
        base = self._status_once()
        base_verdict = initial_verdict(base,
                                       expected_actor_id=self.expected_actor_id)
        if not base_verdict['ok'] or int(base['scene_generation']) != \
                self.scene_generation:
            self._refuse('hold_base_%s'
                         % ','.join(base_verdict['reasons']), 'hold_base')
        base_samples = int(base['samples'])
        base_zero = int(base['zero_samples'])
        chunks = []
        remaining = hold_ms
        elapsed_total = 0.0
        while remaining > 0:
            chunk = min(remaining, self.ttl_ms)
            self._check('hold_chunk')
            started = self.clock()
            self.arm(mask, chunk)
            try:
                status = self._status_once()
                elapsed = self.clock() - started
                elapsed_total += elapsed
                elapsed_ms = int(elapsed * 1000)
                verdict = bound_verdict(
                    status, expected_actor_id=self.expected_actor_id,
                    scene_generation=self.scene_generation,
                    arm={'sequence': self.arm_sequence, 'mask': mask,
                         'ttl_ms': chunk},
                    sample_before=base_samples, zero_before=base_zero)
                if not verdict['ok']:
                    self._refuse('hold_status_%s'
                                 % ','.join(verdict['reasons']), 'hold_sample')
                window_ms = int(status['remaining_ms'])
                if window_ms < MIN_ACTIVE_WINDOW_MS:
                    self._refuse('arm_window_exhausted_%dms' % window_ms,
                                 'hold_window')
                # Never sleep past the remaining native TTL minus the reserve,
                # and never beyond the chunk minus the real elapsed/RPC time.
                budget = min(window_ms, max(0, chunk - elapsed_ms))
                sleep_ms = max(0, budget - WINDOW_RESERVE_MS)
                if elapsed_ms + sleep_ms > chunk:
                    sleep_ms = max(0, chunk - elapsed_ms)
                if sleep_ms > 0:
                    self._sleep(sleep_ms, 'hold')
                after_status = self._status_once()
                verdict2 = bound_verdict(
                    after_status, expected_actor_id=self.expected_actor_id,
                    scene_generation=self.scene_generation,
                    arm={'sequence': self.arm_sequence, 'mask': mask,
                         'ttl_ms': chunk},
                    sample_before=base_samples, zero_before=base_zero)
                if not verdict2['ok']:
                    self._refuse('hold_after_%s'
                                 % ','.join(verdict2['reasons']), 'hold_after')
                chunks.append({'mask': mask, 'chunk_ms': chunk,
                               'rpc_elapsed_ms': elapsed_ms,
                               'sleep_ms': sleep_ms,
                               'samples_before': base_samples,
                               'samples_after': after_status['samples'],
                               'zero_before': base_zero,
                               'zero_after': after_status['zero_samples'],
                               'sequence': self.arm_sequence})
            finally:
                self.release()
            base_samples = int(self.last_release_status['samples'])
            base_zero = int(self.last_release_status['zero_samples'])
            remaining -= chunk
        after = self.read_position()
        verdict = movement_verdict(before, after, self.threshold)
        return {'mask': mask, 'hold_ms': hold_ms, 'chunks': chunks,
                'before': before, 'after': after,
                'rpc_elapsed_ms': int(elapsed_total * 1000), **verdict}

    def pause(self, millis):
        self._check('pause')
        self._sleep(int(millis), 'pause')
        return {'event': 'pause', 'position': self.read_position(),
                'offset_ms': self._offset_ms()}

    def run_scenario(self, scenario):
        plan = plan_scenario(scenario, self.ttl_ms)
        if not plan:
            self._refuse('unknown_scenario_%s' % (scenario,), 'plan')
        self.initial()
        before = self.read_position()
        if before.get('actor_id') != self.expected_actor_id:
            self._refuse('actor_id_changed_before_scenario', 'start')
        steps = []
        moved_any = False
        try:
            for mask, hold_ms in plan:
                if mask == 0:
                    steps.append({'event': 'pause', 'hold_ms': hold_ms,
                                  'detail': self.pause(hold_ms)})
                    continue
                step = self.hold(mask, hold_ms)
                steps.append({'event': 'hold', 'hold_ms': hold_ms,
                              'detail': step})
                moved_any = moved_any or step['moved']
        finally:
            if self.armed or self.delivery_maybe:
                self.release()
        # Stop observation is only taken after the zero release was consumed.
        stop_before = self.read_position()
        self._sleep(STOP_OBSERVE_MS, 'stop_observation')
        stop_after = self.read_position()
        stop = movement_verdict(stop_before, stop_after, self.threshold)
        final = self._status_once()
        verdict = released_verdict(
            final, expected_actor_id=self.expected_actor_id,
            scene_generation=self.scene_generation,
            zero_before=self.last_release_zero_before)
        if not verdict['ok']:
            self._refuse('final_status_%s' % ','.join(verdict['reasons']),
                         'final_status')
        result = {
            'schema': SCHEMA, 'scenario': scenario,
            'status': 'executed' if moved_any else 'input_unavailable',
            'expected_actor_id': self.expected_actor_id,
            'scene_generation': self.scene_generation,
            'released': self.released, 'unreleased': list(self.unreleased),
            'steps': steps, 'stop_observation': stop,
            'final_status': {name: final[name] for name in STATUS_FIELDS},
            'events': self.events,
            'limits': {'ttl_ms': self.ttl_ms,
                       'max_total_hold_ms': MAX_TOTAL_HOLD_MS,
                       'window_reserve_ms': WINDOW_RESERVE_MS,
                       'threshold_px': self.threshold,
                       'deadline_set': self.deadline is not None,
                       'stop_wired': self.stop is not None},
            'source': 'private_input_qa_device_buffer',
            'position_source': 'local_actor+0x338/+0x33C',
        }
        if stop['moved']:
            result['status'] = 'failed'
            result['error'] = 'local actor kept moving after confirmed release'
        if self.armed or self.delivery_maybe or self.unreleased:
            result['status'] = 'failed'
            result['error'] = 'direction was not released cleanly'
        return result
