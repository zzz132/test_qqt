"""Bound memory use while verifying every preserved HD capture, including failures."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


def digest(path):
    checksum = hashlib.sha256()
    with path.open('rb') as stream:
        for block in iter(lambda: stream.read(1024*1024), b''):
            checksum.update(block)
    return checksum.hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('root', type=Path)
    p.add_argument('--parts', type=Path, required=True, help='Separate worker report directory; safely resumable')
    p.add_argument('--output', type=Path, required=True)
    p.add_argument('--batch-size', type=int, default=75)
    p.add_argument('--worker', type=Path, help='Alternative capture verifier; its hash is pinned in the worker snapshot')
    a = p.parse_args()
    root = a.root.resolve(strict=True)
    parts = a.parts.resolve()
    if a.output.exists() or not 1 <= a.batch_size <= 100:
        raise ValueError('Use a new final report and a bounded batch size')
    worker = a.worker.resolve(strict=True) if a.worker else Path(__file__).with_name('verify-logical-hd-sidecars.py')
    snapshot = {name: digest(root/name) for name in ('inputs.json', 'provenance.json', 'engine.log', 'jobs.bin',
                                                   'GFX.dll', 'd3d8.dll', 'res/qqt-hd/index.bin')}
    snapshot['worker_sha256'] = digest(worker)
    if (root/'gfx-geometry-trace.jsonl').exists():
        snapshot['gfx-geometry-trace.jsonl'] = digest(root/'gfx-geometry-trace.jsonl')
    snapshot['batch_size'] = a.batch_size
    parts.mkdir(parents=True, exist_ok=True)
    stamp = parts/'snapshot.json'
    if stamp.exists():
        if json.loads(stamp.read_text(encoding='utf-8')) != snapshot:
            raise ValueError('Preserved verification inputs changed; choose new worker directory')
    else:
        if any(parts.iterdir()):
            raise ValueError('Do not reuse an unrelated nonempty directory')
        stamp.write_text(json.dumps(snapshot, indent=2)+'\n', encoding='utf-8')
    rows = json.loads((root/'inputs.json').read_text(encoding='utf-8'))
    results = []
    first = None
    reports = []
    environment = dict(os.environ, OPENBLAS_NUM_THREADS='1', OMP_NUM_THREADS='1')
    for start in range(0, len(rows), a.batch_size):
        stop = min(start+a.batch_size, len(rows))
        path = parts/f'{start:04}-{stop:04}.json'
        if not path.exists():
            process = subprocess.run([sys.executable, str(worker), str(root), '--range', str(start), str(stop),
                                      '--output', str(path)], env=environment, check=False)
            if process.returncode not in (0, 1) or not path.exists():
                raise RuntimeError('Worker did not produce a complete report; preserve captures and resume later')
        report = json.loads(path.read_text(encoding='utf-8'))
        if report['verification_range'] != [start, stop] or [r['number'] for r in report['results']] != list(range(start, stop)):
            raise ValueError('Worker result range is incomplete or inconsistent')
        for result in report['results']:
            capture = root/'captures'/f"{result['number']:04}.png"
            if digest(capture) != result['capture_sha256']:
                raise ValueError('Preserved capture changed')
        if first is None:
            first = report
        results.extend(report['results'])
        reports.append(dict(path=str(path), sha256=digest(path)))
        print(json.dumps(dict(checked=len(results), failed=sum(not r['passed'] for r in results))), flush=True)
    if len(results) != len(rows) or first is None:
        raise ValueError('No complete verification results')
    first.update(verification_range=[0, len(rows)], unique_uploads=len(results),
                 logical_frames=sum(len(r['aliases']) for r in results), passed=sum(r['passed'] for r in results),
                 failed=sum(not r['passed'] for r in results), results=results,
                 failures=[r for r in results if not r['passed']], verification_workers=len(reports),
                 compared_pixels=sum(r['pixel_check']['compared_pixels'] for r in results),
                 verification_snapshot=snapshot, worker_reports=reports, integration_ready=False)
    a.output.parent.mkdir(parents=True, exist_ok=True)
    a.output.write_text(json.dumps(first, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    if first['failed']:
        raise SystemExit(1)


if __name__ == '__main__':
    main()
