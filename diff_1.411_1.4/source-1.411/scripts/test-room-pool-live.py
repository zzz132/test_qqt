"""Run a released Windows server and TCP room probe in a fresh private fixture.

The package is read only. All listeners are random loopback ports and all data
is private to --output. Never start a GUI/client, access a live DB, or stop a
process that this script did not create.
"""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import time

spec = importlib.util.spec_from_file_location('package_smoke', Path(__file__).with_name('smoke-server-package.py'))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--package', type=Path, required=True)
    parser.add_argument('--probe', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--rooms', type=int, default=400)
    args = parser.parse_args()
    package, probe, output = args.package.resolve(), args.probe.resolve(), args.output.resolve()
    smoke.require(os.name == 'nt', 'Windows server package required')
    smoke.require(2 <= args.rooms <= 400 and probe.is_file(), 'need probe executable and room count 2..400')
    smoke.require(not output.exists() and not output.is_relative_to(package), 'use a new output directory outside the package')
    output.mkdir(parents=True)
    executable = package / 'runtime/bin/qqt-server-local.exe'
    smoke.require(executable.is_file(), 'released server executable missing')
    baseline = smoke.snapshot(package)
    config_path, config, reservations = smoke.prepare_config(package, output)
    config['welcome_gift']['enabled'] = False
    settings_path = Path(config['gm_settings_path'])
    settings = smoke.read_json(settings_path)
    settings['client_registration_enabled'] = True
    settings['registration_mode'] = 'direct'
    settings['registration_ip_limit'] = 401
    smoke.write_json(settings_path, settings)
    smoke.write_json(config_path, config)
    summary = {'status': 'failed', 'rooms': args.rooms, 'server_sha256': smoke.digest(executable),
               'source_revision': smoke.read_json(package / 'release-manifest.json')['source_revision']}
    process = None
    try:
        with (output / 'server-stdout.jsonl').open('wb') as stdout, (output / 'server-stderr.txt').open('wb') as stderr:
            for reservation in reservations:
                reservation.close()
            reservations.clear()
            process = subprocess.Popen([str(executable), '-config', str(config_path)], cwd=output,
                                       stdin=subprocess.DEVNULL, stdout=stdout, stderr=stderr,
                                       creationflags=subprocess.CREATE_NO_WINDOW)
            summary['qa_pid'] = process.pid
            ready = None
            deadline = time.monotonic() + 90
            while time.monotonic() < deadline:
                smoke.require(process.poll() is None, 'fixture server stopped before readiness')
                ready = next((item for item in smoke.json_events(output / 'server-stdout.jsonl') if item.get('event') == 'server_ready'), None)
                if ready:
                    break
                time.sleep(0.2)
            smoke.require(ready, 'server readiness timeout')
            addresses = ready['addresses']
            smoke.require(all(item['address'].startswith('127.0.0.1:') for item in addresses), 'every listener must be loopback')
            address = next(item['address'] for item in addresses if item['name'] == 'directory-game-capture')
            summary['game_address'] = address
            print('isolated server ready; running real TCP room probe', flush=True)
            with (output / 'probe-stdout.txt').open('wb') as probe_out, (output / 'probe-stderr.txt').open('wb') as probe_err:
                result = subprocess.run([str(probe), '-address', address, '-isolated-fixture', '-rooms', str(args.rooms),
                                         '-out', str(output / 'tcp-room-report.json')], cwd=output,
                                        stdin=subprocess.DEVNULL, stdout=probe_out, stderr=probe_err,
                                        creationflags=subprocess.CREATE_NO_WINDOW, timeout=600)
            summary['probe_exit_code'] = result.returncode
            smoke.require(result.returncode == 0, (output / 'probe-stderr.txt').read_text(encoding='utf-8', errors='replace'))
            summary['tcp_report'] = smoke.read_json(output / 'tcp-room-report.json')
            summary['status'] = 'passed'
    finally:
        for reservation in reservations:
            reservation.close()
        if process is not None and process.poll() is None:
            summary['stop_event'] = smoke.signal_own_stop(process.pid)
            process.wait(timeout=30)
        if process is not None:
            summary['server_exit_code'] = process.returncode
        summary['package_files_unchanged'] = smoke.snapshot(package) == baseline
        smoke.write_json(output / 'summary.json', summary)
        smoke.require(summary['package_files_unchanged'], 'read-only release package changed')
    smoke.require(summary['status'] == 'passed' and summary['server_exit_code'] == 0, 'fixture did not finish normally')
    print(json.dumps(summary, ensure_ascii=False))


if __name__ == '__main__':
    main()
