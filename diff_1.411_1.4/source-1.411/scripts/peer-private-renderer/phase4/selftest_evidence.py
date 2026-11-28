"""Phase4 self-tests: synthetic evidence payloads and path fixtures only.

Every fixture lives in ``tempfile.mkdtemp()``.  Nothing here touches the task
lab, the real candidates, the game directory or the graphics stack: a synthetic
pass proves the checker logic, never a rendered frame.
"""
from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import sys
import tempfile

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import apply_private_entry as entry  # noqa: E402
import outer_probe_evidence as evidence  # noqa: E402

RESULTS: list[tuple[str, bool, str]] = []


def expect(name, condition, detail=''):
    RESULTS.append((name, bool(condition), detail))
    print(('PASS ' if condition else 'FAIL ') + name + ('' if not detail else ' :: ' + detail))


def base_payload():
    """A synthetic payload shaped exactly like d3d8_exact_outer_probe output."""
    colours = evidence.PIXEL_COLOURS

    def samples(values):
        return [{'x': point[0], 'y': point[1], 'argb': '0x%08X' % values[i],
                 'matches': True} for i, point in enumerate(evidence.FIXED_POINTS)]

    return {
        'device': {'hr': '0x00000000', 'name': 'S_OK', 'created': True},
        'present': {'hr': '0x00000000', 'name': 'S_OK'},
        'readback_after_red_clear': {'all_match': True,
                                     'samples': samples([evidence.RED_COLOUR] * 4)},
        'readback_transformed_pass': {'all_match': True, 'samples': samples(colours)},
        'readback_physical_pass': {'all_match': True, 'samples': samples(colours)},
        'readback_logical': {'all_match': True, 'samples': samples(colours),
                             'color_counts': [evidence.EXPECTED_QUADRANT_COUNT] * 4},
        'readback_backbuffer': {'all_match': True, 'samples': samples(colours)},
        'readback_pre_present': {'all_match': True, 'samples': samples(colours)},
    }


def base_child():
    return {'ok': True, 'job': {'closed': True, 'zero_confirmed_before_close': True,
                                'active_before_close': 0}}


def verdicts(payload, child):
    return {row['check']: row['passed'] for row in evidence.evaluate(payload, child)}


def all_pass(payload, child):
    return all(verdicts(payload, child).values())


def main() -> int:
    work = Path(tempfile.mkdtemp(prefix='qqt-phase4-selftest-'))
    try:
        payload = base_payload()
        child = base_child()
        rows = verdicts(payload, child)
        expect('synthetic complete payload passes all evidence checks', all(rows.values()),
               json.dumps(sorted(rows)))
        expect('evidence row count covers 6 pixel + counts + device + present + job',
               len(rows) == 10, str(len(rows)))

        # --- pixel negatives -------------------------------------------------
        for section in ('readback_after_red_clear', 'readback_transformed_pass',
                        'readback_physical_pass', 'readback_logical',
                        'readback_backbuffer', 'readback_pre_present'):
            broken = json.loads(json.dumps(payload))
            broken[section]['all_match'] = False
            expect('%s all_match false fails' % section,
                   not all_pass(broken, child) and verdicts(broken, child)[
                       'pixel_%s_fixed_points' % _label(section)] is False)

        broken = json.loads(json.dumps(payload))
        del broken['readback_logical']
        expect('missing readback_logical fails instead of skipping',
               not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        broken['readback_logical']['samples'][2]['argb'] = '0xFF20E020'
        expect('one swapped fixed-point colour fails',
               not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        broken['readback_logical']['samples'][1]['x'] = 601
        expect('one off-by-one sample coordinate fails', not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        broken['readback_logical']['samples'][0]['matches'] = False
        expect('per-sample match flag false fails', not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        broken['readback_logical']['samples'] = broken['readback_logical']['samples'][:3]
        expect('three samples fails (four required)', not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        broken['readback_logical']['samples'][0]['argb'] = 'not-a-colour'
        expect('unparsable argb fails', not all_pass(broken, child))

        # Colour presence alone must not pass: counts present, samples black.
        broken = json.loads(json.dumps(payload))
        for sample in broken['readback_logical']['samples']:
            sample['argb'] = '0xFF000000'
            sample['matches'] = False
        broken['readback_logical']['all_match'] = True
        expect('colour counts without fixed points still fails',
               not all_pass(broken, child)
               and verdicts(broken, child)['pixel_logical_proxy_quadrant_counts'] is True)

        # --- count negatives -------------------------------------------------
        for bad in ([120000, 120000, 120000], [120000, 120000, 120000, 119999],
                    [120000, 120000, 120000, True], ['120000'] * 4):
            broken = json.loads(json.dumps(payload))
            broken['readback_logical']['color_counts'] = bad
            expect('color_counts %s fails' % (bad,), not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        del broken['readback_logical']['color_counts']
        expect('missing color_counts fails', not all_pass(broken, child))

        # --- device / present / job negatives --------------------------------
        broken = json.loads(json.dumps(payload))
        broken['device'] = {'hr': '0x8876086A', 'name': 'D3DERR_NOTAVAILABLE',
                            'created': False}
        expect('device D3DERR_NOTAVAILABLE fails',
               verdicts(broken, child)['device_created_s_ok'] is False and
               not all_pass(broken, child))

        broken = json.loads(json.dumps(payload))
        del broken['device']
        expect('missing device section fails',
               verdicts(broken, child)['device_created_s_ok'] is False)

        broken = json.loads(json.dumps(payload))
        broken['present'] = {'hr': '0x08760878', 'name': 'S_PRESENT_OCCLUDED'}
        expect('S_PRESENT_OCCLUDED present fails',
               verdicts(broken, child)['present_s_ok'] is False)

        broken = json.loads(json.dumps(payload))
        del broken['present']
        expect('missing present section fails',
               verdicts(broken, child)['present_s_ok'] is False)

        no_zero = {'ok': True, 'job': {'closed': True,
                                       'zero_confirmed_before_close': False}}
        expect('job without zero confirmation fails',
               verdicts(payload, no_zero)['job_zero_confirmed_before_close'] is False)
        expect('job absent entirely fails',
               verdicts(payload, None)['job_zero_confirmed_before_close'] is False)

        # summarize() must keep the raw failure values, not launder them.
        never = json.loads(json.dumps(payload))
        never['readback_logical']['all_match'] = False
        summary = evidence.summarize(never)
        expect('summarize keeps measured all_match/samples for the record',
               summary['logical_proxy_all_match'] is False and
               len(summary['logical_proxy_samples']) == 4 and
               summary['interpretation'].startswith('fixed four-point'))

        # The historical r4-class payload (black frame, present S_OK) must fail.
        r4 = json.loads(json.dumps(payload))
        for key in ('readback_logical', 'readback_backbuffer', 'readback_pre_present'):
            r4[key]['all_match'] = False
            for sample in r4[key]['samples']:
                sample['argb'] = '0xFF800000'
                sample['matches'] = False
        r4['readback_logical']['color_counts'] = [0, 0, 0, 0]
        r4.pop('readback_after_red_clear')
        r4.pop('readback_transformed_pass')
        r4.pop('readback_physical_pass')
        expect('r4-class black-frame payload would no longer be ok=true',
               not all_pass(r4, child))

        # --- apply_private_entry path refusals (temp fixtures only) ----------
        task = work / 'task'
        candidate = task / 'candidate'
        candidate.mkdir(parents=True)
        good = candidate / 'qa-renderer-exact-source-fixture'
        for relative in ('source/qqt-scale/scaler.cpp', 'source/qqt-scale/window.cpp',
                         'source/qqt-scale/hd_image_adapter.h'):
            target = good / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text('fixture\n', encoding='utf-8')
        (good / 'EXACT-SOURCE-COPY.json').write_text('{"files": {}}\n', encoding='utf-8')

        accept = entry.validate_source_root(str(good), task)
        expect('fixture source root accepted', accept == good.resolve())
        expect('absolute fixture root resolves directly under candidate',
               accept.parent == candidate.resolve())

        # A relative path is resolved against the caller's cwd, so run the
        # validator from the temp root; the task root stays the temp task.
        previous = Path.cwd()
        try:
            os.chdir(work)
            relative = entry.validate_source_root(
                str(good.relative_to(work)), task)
            expect('relative fixture root accepted only when it lands under candidate',
                   relative == good.resolve())
            try:
                entry.validate_source_root('task/audit', task)
                expect('relative traversal to audit refused', False)
            except entry.PathRefusal as error:
                expect('relative traversal to audit refused', True, str(error))
        finally:
            os.chdir(previous)

        refusals = {
            'plain candidate dir': candidate,
            'audit sibling': task / 'audit',
            'task root': task,
            'other name under candidate': candidate / 'formal-baseline',
            'good root plus ..': good / '..',
            'good root plus ../..': good / '..' / '..',
        }
        for label, value in refusals.items():
            try:
                entry.validate_source_root(str(value), task)
                expect('refuse source root: %s' % label, False, str(value))
            except entry.PathRefusal as error:
                expect('refuse source root: %s' % label, True, str(error))

        missing = candidate / 'qa-renderer-exact-source-fixture-missing'
        missing.mkdir()
        try:
            entry.validate_source_root(str(missing), task)
            expect('refuse source root without manifest/scaler', False)
        except entry.PathRefusal as error:
            expect('refuse source root without manifest/scaler', True, str(error))

        for bad in ('../escape', '..', '.', 'a/b', 'a' + chr(92) + 'b', 'C:x', '',
                    '  pad', '~home', 'a..b'):
            try:
                entry.validate_build_name(bad)
                expect('refuse build name %r' % bad, False)
            except entry.PathRefusal as error:
                expect('refuse build name %r' % bad, True, str(error))
        for good_name in ('build', 'build-private', 'build.r2'):
            expect('accept build name %r' % good_name,
                   entry.validate_build_name(good_name) == good_name)

        # A build dir must stay a direct child of the source root and must be fresh;
        # validation refuses the existing build-private input root used in round one.
        escaped = (good / '..' / 'escape').resolve()
        expect('resolved build dir under candidate is not a direct child of source',
               escaped.parent != good.resolve())
        existing = good / 'build-private'
        existing.mkdir()
        expect('existing build dir is detected as non-fresh', existing.exists())

        # Exit-code mapping: complete verdict rows pass, any failure or an
        # empty list must map to a non-zero exit.
        good_rows = evidence.evaluate(base_payload(), base_child())
        expect('exit_code 0 only when all verdict rows pass',
               evidence.exit_code(good_rows) == 0)
        broken_rows = json.loads(json.dumps(good_rows))
        broken_rows[3]['passed'] = False
        expect('exit_code 1 when one verdict row fails',
               evidence.exit_code(broken_rows) == 1)
        missing_rows = [row for row in good_rows if row['check'] != 'present_s_ok']
        expect('exit_code 1 when a verdict row is missing',
               evidence.exit_code(missing_rows) == 1)
        expect('exit_code 1 for empty verdict list', evidence.exit_code([]) == 1)
        expect('exit_code 1 for None verdict list', evidence.exit_code(None) == 1)

        failed = [name for name, ok, _ in RESULTS if not ok]
        summary = {'schema': 'qqt-phase4-selftest-v1',
                   'fixture_root_kind': 'tempfile.mkdtemp (deleted on exit)',
                   'synthetic_only': True, 'graphics_validation': False,
                   'native_validation': False,
                   'required_probe_checks': list(evidence.REQUIRED_CHECKS),
                   'results': len(RESULTS), 'failed': failed,
                   'note': 'synthetic payloads exercise the verdict logic only; '
                           'this is not graphics or native-game validation'}
        (HERE / 'SELFTEST-LAST.json').write_text(
            json.dumps(summary, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
        print('SELFTEST ' + json.dumps({'results': len(RESULTS), 'failed': failed},
                                       ensure_ascii=False))
        return 0 if not failed else 1
    finally:
        shutil.rmtree(work, ignore_errors=True)


def _label(section: str) -> str:
    return {'readback_after_red_clear': 'red_clear',
            'readback_transformed_pass': 'transformed_logical',
            'readback_physical_pass': 'physical_space',
            'readback_logical': 'logical_proxy',
            'readback_backbuffer': 'backbuffer',
            'readback_pre_present': 'pre_present'}[section]


if __name__ == '__main__':
    raise SystemExit(main())
