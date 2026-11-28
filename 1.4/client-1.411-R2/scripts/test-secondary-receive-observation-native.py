"""C15/C16 ordinary-receipt qualification using pinned Client instructions.

Compile secondary-receive-observation-native.cpp against each source version.
The common pinned native harness owns every object; no process is opened.
All CLI inputs are the shared harness's --client/--crt/--deps/--baseline/
--candidate/--output paths. Baseline is C15, candidate C16. Do not pass C12.
"""
from pathlib import Path
import importlib.util
import hashlib
import json

path = Path(__file__).with_name('test-secondary-single-observation-native.py')
spec = importlib.util.spec_from_file_location('secondary_native_harness', path)
harness = importlib.util.module_from_spec(spec)
spec.loader.exec_module(harness)
args = harness.args

results = []
for module, fixed in ((args.baseline, False), (args.candidate, True)):
    # No packet and no serial change: actual native count0 branch, redirected
    # to the same production observation wrapper as the installed bridge.
    result = harness.run(module, 0, queued=0, steps=24, local_target_x=20,
                         native_endpoint_x=500, observe_plain=True)
    assert result['sites'] == {'plain_advance_call': 25}, result['sites']
    assert all(r['serial'] == r['before_serial'] == 100 and r['queue_after'] == 0 and
               not r['ordinary_candidate'] for r in result['rows'])
    if fixed:
        assert all(r['authority_tick'] == 1000 and not r['mode_changes'] and not r['mode']
                   for r in result['rows'])
        assert all(abs(r['x'] - (100 - (r['now'] - 1000) * .16)) < .002 for r in result['rows'])
    else:
        assert all(r['authority_tick'] == r['now'] for r in result['rows'])
        assert result['rows'][-1]['mode_changes'] >= 4
    result['case'] = 'no_packet_native_Continuous'
    results.append(result)

    # Real gap commit changes XY but a three-new-node queue has no proved
    # sole candidate. Native XY alone must not manufacture qualification.
    result = harness.run(module, 2, queued=3, event_x=120, steps=1)
    row = result['rows'][0]
    assert row['serial'] != row['before_serial'] and row['native'] == [120.0, 100.0]
    assert not row['ordinary_candidate'] and not result['sites'].get('normal_hook')
    assert row['authority_tick'] == (1000 if fixed else row['now'])
    result['case'] = 'unproved_multi_new_gap_XY'
    results.append(result)

for params in (dict(gap=1), dict(gap=2), dict(gap=3, queued=2, retained=True)):
    result = harness.run(args.candidate, **params)
    assert all(r['authority_tick'] == r['now'] for r in result['rows'])
    assert result['rows'][-1]['mode_changes'] > 0, 'Proved outside receipt never started correction'
    result['case'] = 'proved_new_ordinary_consumption'
    results.append(result)

report = dict(cases=results, count=len(results),
    client_sha256=harness.PIN, crt_sha256=hashlib.sha256(harness.CRT.read_bytes()).hexdigest(),
    baseline_helper_sha256=hashlib.sha256(args.baseline.read_bytes()).hexdigest(),
    candidate_helper_sha256=hashlib.sha256(args.candidate.read_bytes()).hexdigest(),
    script_sha256=hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
    shared_harness_sha256=hashlib.sha256(path.read_bytes()).hexdigest(),
    instruction_limit_per_call=200000,
    limitations=['Owned open finder/map, not live collision/AI acceptance.',
                 'Native selector/commit/plain advance and compiled production wrappers execute.',
                 'No serial-only/XY-only receipt inference; C15 remains an expected failing baseline.',
                 'New real ordinary packets may still cause repeated correction; this does not prove complete smoothness.'])
with args.output.open('x', encoding='utf8') as file:
    json.dump(report, file, indent=2);file.write('\n')
print(json.dumps(dict(passed=True, cases=len(results), output=str(args.output))))
