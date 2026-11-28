"""Pure evaluation of the exact-pair outer probe evidence.

No ctypes, no desktop import, no lab access: every function here takes a parsed
JSON payload (or ``None``) and returns pass/fail rows, so the same rules can be
unit-tested on synthetic payloads in a temporary directory.

These checks are the *only* place where the probe's pixel/device/present/job
values become a verdict.  A colour appearing somewhere, or a colour count alone,
is never accepted as a fixed-point pass.
"""
from __future__ import annotations

# Fixed logical sample points, 50 px away from the 400/300 quadrant seams.
FIXED_POINTS = ((200, 150), (600, 150), (200, 450), (600, 450))
# Quadrant colours in the same order as kColors in the probe.
PIXEL_COLOURS = (0xFF2020E0, 0xFF20E020, 0xFFE02020, 0xFFE0E0E0)
RED_COLOUR = 0xFFFF0000
# 400x300 = 120000 pixels per quadrant at the 800x600 logical proxy.
EXPECTED_QUADRANT_COUNT = 120000

HR_SECTIONS = (
    ('red_clear', 'readback_after_red_clear', RED_COLOUR),
    ('transformed_logical', 'readback_transformed_pass', None),
    ('physical_space', 'readback_physical_pass', None),
    ('logical_proxy', 'readback_logical', None),
    ('backbuffer', 'readback_backbuffer', None),
    ('pre_present', 'readback_pre_present', None),
)


def parse_argb(value):
    """Accept "0xFF2020E0" or an int; anything else is None (a failure)."""
    if isinstance(value, bool) or value is None:
        return None
    if isinstance(value, int):
        return value
    if isinstance(value, str):
        try:
            return int(value.strip(), 16)
        except ValueError:
            return None
    return None


def _section(payload, key):
    value = (payload or {}).get(key)
    return value if isinstance(value, dict) else None


def fixed_points_ok(section, colours=PIXEL_COLOURS):
    """Strict four-point contract: coordinates, ARGB and per-point match flag."""
    if not isinstance(section, dict):
        return False, {'reason': 'section missing'}
    if len(colours) != len(FIXED_POINTS):
        return False, {'reason': 'expected colour list must have four entries'}
    if section.get('all_match') is not True:
        return False, {'reason': 'all_match is not true',
                       'all_match': section.get('all_match')}
    samples = section.get('samples')
    if not isinstance(samples, list) or len(samples) != len(FIXED_POINTS):
        return False, {'reason': 'samples missing or not exactly four',
                       'samples': len(samples) if isinstance(samples, list) else samples}
    for index, sample in enumerate(samples):
        if not isinstance(sample, dict):
            return False, {'reason': 'sample %d is not an object' % index}
        expected_x, expected_y = FIXED_POINTS[index]
        if sample.get('x') != expected_x or sample.get('y') != expected_y:
            return False, {'reason': 'sample %d coordinate mismatch' % index,
                           'x': sample.get('x'), 'y': sample.get('y'),
                           'expected': [expected_x, expected_y]}
        argb = parse_argb(sample.get('argb'))
        if argb is None or (argb & 0x00FFFFFF) != (colours[index] & 0x00FFFFFF):
            return False, {'reason': 'sample %d colour mismatch' % index,
                           'argb': sample.get('argb'),
                           'expected': '0x%08X' % colours[index]}
        if sample.get('matches') is not True:
            return False, {'reason': 'sample %d match flag not true' % index,
                           'matches': sample.get('matches')}
    return True, {'points': [list(point) for point in FIXED_POINTS],
                  'colours': ['0x%08X' % colour for colour in colours]}


def quadrant_counts_ok(section, expected=EXPECTED_QUADRANT_COUNT):
    """Strict per-colour counts on the logical proxy frame."""
    if not isinstance(section, dict):
        return False, {'reason': 'section missing'}
    counts = section.get('color_counts')
    if not isinstance(counts, list) or len(counts) != 4:
        return False, {'reason': 'color_counts missing or not four',
                       'color_counts': counts}
    for index, value in enumerate(counts):
        if isinstance(value, bool) or not isinstance(value, int) or value != expected:
            return False, {'reason': 'colour %d count is not %d' % (index, expected),
                           'value': value}
    return True, {'color_counts': counts, 'expected_each': expected}


def device_ok(payload):
    device = _section(payload, 'device') or {}
    hr = parse_argb(device.get('hr'))
    ok = device.get('created') is True and hr is not None and (hr & 0xFFFFFFFF) == 0
    return ok, {'created': device.get('created'), 'hr': device.get('hr'),
                'name': device.get('name')}


def present_ok(payload):
    present = _section(payload, 'present') or {}
    hr = parse_argb(present.get('hr'))
    ok = hr is not None and (hr & 0xFFFFFFFF) == 0
    return ok, {'hr': present.get('hr'), 'name': present.get('name')}


def job_zero_ok(child):
    job = (child or {}).get('job') or {}
    ok = job.get('closed') is True and job.get('zero_confirmed_before_close') is True
    return ok, {'closed': job.get('closed'),
                'zero_confirmed_before_close': job.get('zero_confirmed_before_close'),
                'active_before_close': job.get('active_before_close')}


def evaluate(payload, child):
    """Return the ordered pass/fail rows that decide the probe exit code."""
    rows = []

    def add(name, result, detail=None):
        passed, info = result
        rows.append({'check': name, 'passed': bool(passed),
                     'detail': detail if detail is not None else info})

    for label, key, colour in HR_SECTIONS:
        if colour is None:
            add('pixel_%s_fixed_points' % label, fixed_points_ok(_section(payload, key)))
        else:
            add('pixel_%s_fixed_points' % label,
                fixed_points_ok(_section(payload, key), (colour,) * len(FIXED_POINTS)))
    add('pixel_logical_proxy_quadrant_counts', quadrant_counts_ok(_section(payload,
                                                                           'readback_logical')))
    add('device_created_s_ok', device_ok(payload))
    add('present_s_ok', present_ok(payload))
    add('job_zero_confirmed_before_close', job_zero_ok(child))
    return rows


REQUIRED_CHECKS = (
    'pixel_red_clear_fixed_points',
    'pixel_transformed_logical_fixed_points',
    'pixel_physical_space_fixed_points',
    'pixel_logical_proxy_fixed_points',
    'pixel_backbuffer_fixed_points',
    'pixel_pre_present_fixed_points',
    'pixel_logical_proxy_quadrant_counts',
    'device_created_s_ok',
    'present_s_ok',
    'job_zero_confirmed_before_close',
)


def exit_code(rows, required=REQUIRED_CHECKS):
    """0 only when every required check is present and every row passed.

    A dropped/renamed evidence row is a failure, not an absent verdict, so a
    partially written driver cannot exit 0.
    """
    rows = [row for row in (rows or []) if isinstance(row, dict)]
    passed = {row.get('check') for row in rows if row.get('passed') is True}
    if not all(name in passed for name in required):
        return 1
    return 0 if all(row.get('passed') is True for row in rows) and rows else 1


def summarize(payload, child=None):
    """Keep the recorded pixel evidence, including explicit failure values."""
    def section(key):
        return _section(payload, key) or {}

    read_logical = section('readback_logical')
    read_back = section('readback_backbuffer')
    read_pre = section('readback_pre_present')
    read_red = section('readback_after_red_clear')
    read_phys = section('readback_physical_pass')
    read_tx = section('readback_transformed_pass')
    return {
        'red_clear_all_match': read_red.get('all_match'),
        'red_clear_samples': read_red.get('samples'),
        'transformed_logical_all_match': read_tx.get('all_match'),
        'transformed_logical_samples': read_tx.get('samples'),
        'physical_space_all_match': read_phys.get('all_match'),
        'physical_space_samples': read_phys.get('samples'),
        'logical_proxy_all_match': read_logical.get('all_match'),
        'logical_proxy_samples': read_logical.get('samples'),
        'logical_proxy_counts': read_logical.get('color_counts'),
        'pre_present_all_match': read_pre.get('all_match'),
        'pre_present_samples': read_pre.get('samples'),
        'backbuffer_all_match': read_back.get('all_match'),
        'backbuffer_samples': read_back.get('samples'),
        'device': section('device'),
        'present_hr': section('present').get('hr'),
        'present_name': section('present').get('name'),
        'job': (child or {}).get('job'),
        'interpretation': 'fixed four-point readback through the exact source logical proxy '
                          '(GetRenderTarget -> CopyRects), a plain backbuffer control, a '
                          'red-clear control and both vertex-space passes; colour presence or '
                          'a count alone is never accepted as a pixel pass',
    }
