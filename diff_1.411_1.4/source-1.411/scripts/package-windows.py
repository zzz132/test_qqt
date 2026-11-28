"""Stable Windows entry point for qqt-release; standard library only.

Build only the pinned, published commit in a clean owned worktree. Existing
qqt-release remains responsible for every build, asset, installer and smoke
gate. Never merge, stash, reset, push, install, deploy or delete old packages.
"""
import argparse
from contextlib import contextmanager, redirect_stdout, redirect_stderr
from datetime import datetime, timezone
import importlib.util
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import uuid

ROOT = Path(__file__).resolve().parents[1]
BACKEND = Path('.agents/skills/qqt-release/scripts/release.py')
TOOLS = ('go', 'seven_zip', 'amd64_cc', 'x86_cxx', 'iscc', 'innounp')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def git(repo, *args, binary=False):
    result = subprocess.check_output(
        ['git', '-c', 'safe.directory=' + str(repo), '-C', str(repo), *args],
        stderr=subprocess.PIPE)
    return result if binary else result.decode('utf-8', 'replace').strip()


def load_backend(repo):
    spec = importlib.util.spec_from_file_location('qqt_packaging_backend', repo / BACKEND)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


@contextmanager
def safe_git_environment(*repos):
    # Process-only Git settings, including the backend's child processes.
    previous_count = os.environ.get('GIT_CONFIG_COUNT')
    first = int(previous_count or '0')
    require(0 <= first <= 128, 'Invalid process Git configuration count')
    previous = {'GIT_CONFIG_COUNT': previous_count}
    try:
        for index, repo in enumerate(repos, start=first):
            for field, value in (('KEY', 'safe.directory'), ('VALUE', str(repo))):
                key = f'GIT_CONFIG_{field}_{index}'
                previous[key] = os.environ.get(key)
                os.environ[key] = value
        os.environ['GIT_CONFIG_COUNT'] = str(first + len(repos))
        yield
    finally:
        for key, value in previous.items():
            if value is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = value


def committed(repo, source, relative):
    return git(repo, 'show', source + ':' + relative, binary=True)


def inspect_versions(repo, source, config):
    version = committed(repo, source, 'VERSION').decode('utf-8-sig').strip()
    require(re.fullmatch(r'\d+\.\d+(?:\.\d+){0,2}', version), 'Invalid source VERSION')
    native = committed(repo, source, 'internal/launchercompat/version.go').decode('utf-8-sig')
    found = re.search(r'const\s+CurrentVersion\s+uint32\s*=\s*(\d+)\b', native)
    require(found, 'Cannot read launcher compatibility from pinned source')
    compatibility = int(found.group(1))
    for name in ('server-directory-local-ui', 'server-directory-local-ui-linux-amd64',
                 'server-directory-local-ui-linux-arm64'):
        server = json.loads(committed(repo, source, 'configs/' + name + '.json').decode('utf-8-sig'))
        require(server['client_compatibility']['minimum_launcher_version'] == compatibility,
                'Client/server compatibility mismatch: ' + name)
    build = int(committed(repo, source, 'CLIENT_BUILD').decode('utf-8-sig').strip())
    require(1 <= build <= 99, 'Invalid source CLIENT_BUILD')
    values = {'version': version, 'compatibility': compatibility, 'client_build': build}
    for key, actual in values.items():
        expected = config.get('expected_' + key)
        require(expected is None or expected == actual,
                'Pinned ' + key + ' differs from configured expectation: ' + str(actual))
    return values


def plan(config, source=None, backend=None):
    repo = Path(config['source_path']).resolve()
    require(git(repo, 'rev-parse', '--show-toplevel').replace('\\', '/').casefold() ==
            repo.as_posix().casefold(), 'source_path must be a Git worktree root')
    source = source or git(repo, 'rev-parse', 'HEAD')
    require(re.fullmatch(r'[0-9a-f]{40}', source), 'Use a complete 40-character source SHA')
    require(git(repo, 'rev-parse', '--verify', source + '^{commit}') == source,
            'Pinned commit is not available locally; fetch it explicitly first')
    backend = backend or load_backend(repo)
    controller = Path(config.get('controller_path', str(repo))).resolve()
    controller_source = config.get('controller_source', source)
    require(controller == ROOT or controller == repo, 'Invalid packaging controller path')
    require(re.fullmatch(r'[0-9a-f]{40}', controller_source), 'Invalid controller SHA')
    require(not git(controller, 'diff', controller_source, '--', BACKEND.as_posix()),
            'Release backend differs from the pinned commit')
    with safe_git_environment(repo):
        backend.assert_remote(repo, source, config)
    backend.package_kinds(config) if hasattr(backend, 'package_kinds') else None
    backend.checked_activity_content_url(config)
    versions = inspect_versions(repo, source, config)
    hd_root = Path(config['hd_root']).resolve()
    if hd_root.is_relative_to(repo):
        relative = (hd_root.relative_to(repo) / 'res/qqt-hd/index.bin').as_posix()
        hd_hash = hashlib.sha256(committed(repo, source, relative)).hexdigest()
    else:
        hd_hash = backend.digest(hd_root / 'res/qqt-hd/index.bin')
    require(hd_hash == config['hd_index_sha256'], 'Approved HD index differs from the pinned input')
    for name in TOOLS:
        require(Path(config[name]).is_file(), 'Missing tool: ' + name + ' = ' + config[name])
    require(shutil.which(config['powershell']) is not None, 'PowerShell unavailable')
    backend.checked_purple_exclusions(config)
    clean_here = git(repo, 'rev-parse', 'HEAD') == source and not git(repo, 'status', '--porcelain')
    cache = Path(config.get('source_cache', str(Path(config['latest']).parent / '.qqt-packaging-sources'))).resolve()
    snapshot = repo if clean_here else cache / source[:12]
    require(snapshot == repo or snapshot.resolve().is_relative_to(cache), 'Invalid source cache path')
    return {'status': 'ready_to_package', 'source': source, 'source_repository': str(repo),
            'build_source': str(snapshot), 'source_cache': str(cache),
            'isolated_source_needed': not clean_here, 'output': str(Path(config['latest']).resolve()),
            'server_ip': config['server_ip'], 'release_channel': config.get('release_channel', 'default'),
            'package_scope': 'client' if config.get('client_only') else 'server' if config.get('server_only') else 'paired',
            'source_branch': config.get('source_branch', 'main'),
            'source_branch_head': config.get('source_branch_head', source),
            'historical_source': source != config.get('source_branch_head', source), **versions,
            'note': 'Read-only preparation check; build/installers/smoke have not run.'}


@contextmanager
def source_lease(cache, source):
    cache.mkdir(parents=True, exist_ok=True)
    lock = cache / (source + '.lock')
    try:
        fd = os.open(lock, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    except FileExistsError:
        raise ValueError('This source is already being prepared/built; inspect ' + str(lock)) from None
    try:
        with os.fdopen(fd, 'w', encoding='ascii') as stream:
            stream.write(str(os.getpid()) + '\n')
        yield
    finally:
        # Only our own exclusive lock file, never a directory or old batch.
        lock.unlink()


def prepare_source(prepared, backend):
    repo, target = Path(prepared['source_repository']), Path(prepared['build_source'])
    source = prepared['source']
    if prepared['isolated_source_needed']:
        cache = Path(prepared['source_cache'])
        backend.no_reparse(cache)
        backend.no_reparse(target)
        marker = cache / (source + '.owner.json')
        common = git(repo, 'rev-parse', '--path-format=absolute', '--git-common-dir')
        expected = {'schema': 1, 'source': source, 'git_common_dir': common, 'path': str(target)}
        if target.exists():
            require(marker.is_file() and backend.read(marker) == expected,
                    'Existing source directory is not owned by this entry point: ' + str(target))
            require(git(target, 'rev-parse', '--path-format=absolute', '--git-common-dir') == common,
                    'Cached source belongs to another repository')
        else:
            require(not marker.exists(), 'Incomplete prior source preparation; inspect ' + str(marker))
            git(repo, 'worktree', 'add', '--detach', str(target), source)
            backend.write(marker, expected)
    with safe_git_environment(target):
        backend.assert_source(target, source)
    return target


def frozen_config(base, repo, snapshot):
    result = dict(base, source_path=str(snapshot))
    # Rebase only source-contained public inputs; retain external tool and
    # approved resource pins verbatim. Do not recompute approval hashes.
    for key in ('hd_root', 'iscc'):
        value = Path(base[key]).resolve()
        if value.is_relative_to(repo):
            result[key] = str(snapshot / value.relative_to(repo))
    return result


def execute(config, source=None, check_only=False, backend=None):
    backend_override = backend
    backend = backend or load_backend(Path(config.get('controller_path', config['source_path'])).resolve())
    prepared = plan(config, source, backend)
    if check_only:
        return prepared
    cache = Path(prepared['source_cache'])
    with source_lease(cache, prepared['source']):
        snapshot = prepare_source(prepared, backend)
        active = backend_override or load_backend(Path(config.get('controller_path', str(snapshot))).resolve())
        frozen = frozen_config(config, Path(prepared['source_repository']), snapshot)
        controller = Path(prepared['output']) / 'packaging-runs' / (
            datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ') + '-' + uuid.uuid4().hex[:6])
        controller.mkdir(parents=True)
        active.write(controller / 'plan.json', prepared)
        active.write(controller / 'config.json', frozen)
        log = controller / 'entry.log'
        console = sys.stdout
        original_run = getattr(active, 'run', None)
        if original_run is not None:
            def progress_run(argv, cwd, log, env=None):
                print('Running ' + Path(log).name + ' -> ' + str(log), file=console, flush=True)
                return original_run(argv, cwd, log, env)
            active.run = progress_run
        print('Pinned source: ' + prepared['source'], flush=True)
        print('Packaging log: ' + str(log), flush=True)
        try:
            with safe_git_environment(snapshot), log.open('w', encoding='utf-8') as stream:
                with redirect_stdout(stream), redirect_stderr(stream):
                    result = active.pack(frozen, prepared['source'], False)
            result = dict(result, entry_log=str(log), build_source=str(snapshot))
            active.write(controller / 'result.json', result)
            return result
        except Exception as exc:
            active.write(controller / 'result.json', {'status': 'failed', 'source': prepared['source'],
                                                     'error': str(exc), 'entry_log': str(log)})
            raise ValueError('Packaging failed; retained source, artifacts and logs: ' + str(log)) from exc
        finally:
            if original_run is not None:
                active.run = original_run


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path)
    parser.add_argument('--source')
    parser.add_argument('--check-only', action='store_true')
    scope = parser.add_mutually_exclusive_group()
    scope.add_argument('--client-only', action='store_true')
    scope.add_argument('--server-only', action='store_true')
    parser.add_argument('--verify', type=Path, help='Recheck an existing delivery receipt')
    args = parser.parse_args(argv)
    try:
        if args.verify:
            result = load_backend(ROOT).verify_receipt(args.verify)
        else:
            require(args.config is not None, '--config is required for preparation/packaging')
            config = json.loads(args.config.read_text(encoding='utf-8-sig'))
            if args.client_only:
                config.update(client_only=True, server_only=False)
            if args.server_only:
                config.update(server_only=True, client_only=False)
            result = execute(config, args.source, args.check_only)
        print(json.dumps(result, ensure_ascii=False))
        return 0
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as exc:
        print(json.dumps({'status': 'failed', 'error': str(exc)}, ensure_ascii=False))
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
