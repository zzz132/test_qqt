"""Package the frozen formal-client composition for the secondary-route fix.

This is a thin wrapper around the reviewed full-installer recipe in
package-practice-bubble-assist-full.py. The original-art release is reused as
the hash-locked 20190-leaf input; only the two optional executable backups are
omitted, and exactly three player files are replaced with the Root-reviewed
frozen artifacts. runtime/client-patched/QQTLiveUpdateLogFile.log is required
native startup state (Client.exe fopen 0x43D6A2), not a run log: it ships as
the fixed sanitized all-zero template and its installer [Files] line with
onlyifdoesntexist uninsneveruninstall is preserved, so fresh installs receive
the required default state. No manifest file is added to the payload:
receipts/stage-leaves.json remains the authoritative 20188-leaf list.

prepare and verify never launch the installer, game, or a server. compile is
implemented but is not run by the packaging task. verify-installer only
unpacks the built setup with innounp; it does not execute Inno Setup or touch
the registry/desktop.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import time


TASK = Path(r'E:\QQ堂\工作区\辅机自主路线核查-20261110')
ROOT = TASK / 'release-secondary-route-20261111-startupfix'
CANDIDATE = TASK / 'package-secondary-route-inputs'
BASE = Path(r'E:\QQ堂\工作区\高清撤回恢复原画-20261108\release-original-art-20261108')
PUBLIC = ROOT / 'delivery/QQ堂客户端-20261111-完整版-辅机预测修复-首次启动修正版.exe'
OUTPUT = 'QQTang-Client-Setup-20261111-secondary-route-startupfix'
BASE_RECIPE = Path(__file__).with_name('package-practice-bubble-assist-full.py')
BASE_RECIPE_SHA = 'd2ace4306e4c8e46dbdf25b580b859c2c18f3dcbc6be3af7aff27d560ac7377f'
INNOUNP = Path(r'E:\QQ堂\工作区\测试安装包优化核对-20261110\tools\innounp-267\innounp.exe')
SRC = TASK / 'src'
FIX_COMMITS = ('6c43eb359412be5ea639a4cd394f34d4ef7236ad',
               '41b45f5693b9c0bb8c911654b402b3289d792948')
# Frozen product inputs. Sources are reviewed candidates, never the live game.
INPUTS = {
    'qqtfeatures.pyd': (
        TASK / 'local-formal-candidate/qqtfeatures.pyd',
        '3d82007882dc36c66c9584f262adff6b043d50656af29ca0f3b47b8545d04b23', 3018752),
    'qqt-launcher-core.exe': (
        TASK / 'local-formal-candidate/qqt-launcher-core.exe',
        '059f082f751916992bab5b8d45d89e692c5ed2ba87098a4ec56ab07e722366e4', 18301952),
    'uiMain.pyc': (
        Path(r'E:\QQ堂\工作区\双击补泡-20261110\formal-candidate\uiMain.pyc'),
        '7152312d79a187d2a1584af8ca6090764b08bac4d3613c04cae4b0e362d04746', 775173),
    'qqt-module-check.exe': (
        TASK / 'local-formal-candidate/qqt-module-check.exe',
        '13121d17775c6846743fd51170b96f880f4c1861080c87aea3b48bb685990267', 5173248),
}
# The base recipe reads this reviewed module catalog (Client.exe/backup rows).
CATALOG_SOURCE = TASK / 'local-formal-candidate/catalog.json'
CATALOG_SHA = '0c25cbd547e81de8a8470324b04146c91a2b25ae0bca2dfc7531fb831ee602e5'
MODULE_HASHES = {
    'runtime/client-patched/qqtfeatures.pyd': INPUTS['qqtfeatures.pyd'][1],
    'runtime/bin/qqt-launcher-core.exe': INPUTS['qqt-launcher-core.exe'][1],
    'runtime/client-patched/res/uiRes/uiMain.pyc': INPUTS['uiMain.pyc'][1],
}
# Required native startup state (Client.exe 0x43D678 fopen / 0x43D6A2). It has a
# .log suffix but is not a run log; only these fixed sanitized bytes ship.
STARTUP_STATE = 'runtime/client-patched/QQTLiveUpdateLogFile.log'
STARTUP_STATE_BYTES = b'state =     0\r\nrpi =     0\r\ndfi =     0\r\n'
STARTUP_STATE_SHA = 'd88e744eb0bb7fb1434d7b169d1c1e5ccb786747e93a8a67a207723ca2e84fa8'
FLAGS = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def read(path):
    return json.loads(path.read_text('utf-8-sig'))


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def load_base():
    assert sha(BASE_RECIPE) == BASE_RECIPE_SHA, 'Reviewed base recipe changed'
    spec = importlib.util.spec_from_file_location('qqt_full_recipe', BASE_RECIPE)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    assert module.BASE == BASE and module.TASK != TASK
    module.TASK = TASK
    module.ROOT = ROOT
    module.CANDIDATE = CANDIDATE
    module.OUTPUT = OUTPUT
    module.PUBLIC = PUBLIC
    # Keep the original before hashes and the original-art omissions; replace
    # only the three after hashes with this release's frozen artifacts.
    for relative, (name, before, _) in module.CHANGES.items():
        module.CHANGES[relative] = (name, before, INPUTS[name][1])
    assert set(x[0] for x in module.CHANGES.values()) == {
        'qqtfeatures.pyd', 'uiMain.pyc', 'qqt-launcher-core.exe'}
    return module


def freeze_inputs():
    CANDIDATE.mkdir(parents=True, exist_ok=True)
    allowed = set(INPUTS) | {'catalog.json'}
    extras = sorted(p.name for p in CANDIDATE.iterdir() if p.name not in allowed)
    assert not extras, extras
    frozen = {}
    for name, (source, digest, size) in INPUTS.items():
        assert source.stat().st_size == size and sha(source) == digest, name
        target = CANDIDATE / name
        if target.exists():
            assert target.stat().st_size == size and sha(target) == digest, name
        else:
            temporary = target.with_name(target.name + '.freeze-tmp')
            shutil.copy2(source, temporary)
            os.replace(temporary, target)
            assert target.stat().st_size == size and sha(target) == digest, name
        frozen[name] = dict(source=str(source), bytes=size, sha256=digest)
    assert sha(CATALOG_SOURCE) == CATALOG_SHA
    catalog = CANDIDATE / 'catalog.json'
    if catalog.exists():
        assert sha(catalog) == CATALOG_SHA
    else:
        shutil.copy2(CATALOG_SOURCE, catalog)
        assert sha(catalog) == CATALOG_SHA
    rows = read(catalog)
    assert next(x['sha256'] for x in rows if x['path'] == 'Client.exe') == (
        'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68')
    for name in ('Client.exe.before-bubble-20b4d246c0cc.bak',
                 'Client.exe.before-frame16-b4d7e07e6c7f.bak'):
        assert next(x['optional_archive'] for x in rows if x['path'] == name)
    return frozen


def git_provenance():
    def git(*args):
        return subprocess.run(['git', '-C', str(SRC), *args], capture_output=True,
                              text=True, encoding='utf-8', timeout=60,
                              creationflags=FLAGS)
    head = git('rev-parse', 'HEAD').stdout.strip()
    assert re.fullmatch(r'[0-9a-f]{40}', head), head
    for commit in FIX_COMMITS:
        assert git('merge-base', '--is-ancestor', commit, head).returncode == 0, commit
    branch = git('rev-parse', '--abbrev-ref', 'HEAD').stdout.strip() or 'detached'
    remote = git('rev-parse', 'origin/dev/dev_1.4')
    remote_head = remote.stdout.strip() if remote.returncode == 0 else None
    status = git('status', '--porcelain').stdout.strip()
    return dict(branch=branch, head=head, origin_dev_1_4_head=remote_head,
                fix_commits=list(FIX_COMMITS), source_worktree_clean=not status)


def payload_hygiene(rows):
    paths = [row['path'] for row in rows]
    baseline_profile = 'runtime/client-patched/profile/10000.tpf'
    found = {
        'account_or_login_state': [p for p in paths if p.endswith('LoginInfo.ini')
                                   or p.lower().startswith('account/')],
        'player_profiles': [p for p in paths if p.startswith('runtime/client-patched/profile/')
                            and p != baseline_profile],
        'practice_videos': [p for p in paths if p.startswith('practice-videos/')],
        'runtime_logs': [p for p in paths if p.lower().endswith('.log')
                         and p != STARTUP_STATE],
        'backup_binaries': [p for p in paths if p.lower().endswith('.bak')],
        'test_fixtures': [p for p in paths if p.startswith('tests/')
                          or 'fixture' in p.lower()],
        'module_checker': [p for p in paths if 'qqt-module-check' in p.lower()],
        'release_manifest': [p for p in paths if p.endswith('release-manifest.json')],
    }
    assert all(not value for value in found.values()), {k: v[:5] for k, v in found.items() if v}
    assert STARTUP_STATE in paths
    state_leaf = BASE / 'stage' / STARTUP_STATE
    assert state_leaf.stat().st_size == len(STARTUP_STATE_BYTES)
    assert sha(state_leaf) == STARTUP_STATE_SHA
    assert state_leaf.read_bytes() == STARTUP_STATE_BYTES
    template = BASE / 'stage' / baseline_profile
    assert template.stat().st_size == 18
    uninst = 'runtime/client-patched/uninst.exe'
    uninst_sha = '7bc1f27b9a374b8216bfdb6ac1efd4ce14cf66fa9b7a76209c5080dce62f4145'
    assert uninst in paths and (BASE / 'stage' / uninst).stat().st_size == 35376
    assert sha(BASE / 'stage' / uninst) == uninst_sha
    return dict(verified=True, inspected_files=len(paths),
                absent={key: True for key in found},
                startup_state=dict(
                    path=STARTUP_STATE, bytes=len(STARTUP_STATE_BYTES),
                    sha256=STARTUP_STATE_SHA, retained=True,
                    note='sanitized startup state: fixed all-zero native template, '
                         'not a runtime log and not omitted'),
                baseline_default_profile=dict(path=baseline_profile, bytes=18,
                                              note='baseline 18-byte default template, not player data'),
                baseline_components={uninst: dict(bytes=35376, sha256=uninst_sha,
                                                  note='original client helper shipped in baseline; not Inno unins000 state')})


def annotate_stage():
    path = ROOT / 'receipts/stage.json'
    data = read(path)
    practice = {}
    for key in ('practice_only', 'automatic', 'user_switch',
                'trigger_ms', 'active_ms', 'repeat_delay_ms'):
        if key in data:
            practice[key] = data.pop(key)
    data.pop('preserved_practice_assist', None)
    data['preserved_practice_assist'] = dict(
        **practice, changed_this_release=False,
        note='Inherited from the unchanged practice-assist payload; this release target is real adventure secondary routes.')
    data['fix_scope'] = 'real_adventure_secondary_routes'
    data['actual_gameplay_tested'] = False
    data['multiplayer_acceptance'] = 'pending'
    data['payload_manifest'] = dict(
        authoritative='receipts/stage-leaves.json', files=data['files'],
        release_manifest_in_payload=False,
        note='Base and prior stages contain no release-manifest.json; no manifest was added or claimed.')
    local = TASK / 'LOCAL-ROUTE-DEPLOY.json'
    if local.exists():
        recorded = read(local)
        data['local_install_loaded_evidence'] = dict(
            recorded_by_prior_task=True, receipt=str(local),
            status=recorded.get('status'),
            source_commits=recorded.get('source_commits'),
            installed_artifacts=[dict(path=x['path'], sha256=x['after'])
                                 for x in recorded.get('artifacts', [])],
            strict_policy=recorded.get('strict_policy'),
            actual_gameplay_acceptance=recorded.get('actual_gameplay_acceptance'),
            note='Root previously installed this candidate locally and observed it load; '
                 'this is not multiplayer gameplay acceptance and was not executed by this script.')
    else:
        data['local_install_loaded_evidence'] = dict(recorded_by_prior_task=False)
    data['player_payload_hygiene'] = payload_hygiene(read(ROOT / 'receipts/stage-leaves.json'))
    provenance = git_provenance()
    data['fix_commits'] = list(FIX_COMMITS)
    data['feature_source_branch'] = 'dev/dev_1.4'
    data['feature_source_head'] = provenance['head']
    data['packaging_checkout_branch'] = provenance['branch']
    data['origin_dev_1_4_head'] = provenance['origin_dev_1_4_head']
    data['generated_utc'] = datetime.now(timezone.utc).isoformat()
    write(path, data)
    return data


def verify():
    base = load_base()
    started = time.monotonic()
    base.verify_stage()
    data = annotate_stage()
    write(ROOT / 'receipts/verify.json', dict(
        status=data['status'], seconds=round(time.monotonic() - started, 3),
        files=data['files'], bytes=data['bytes'], changed_files=data['changed_files'],
        module_hashes=MODULE_HASHES, strict_policy=data['strict_policy'],
        stage_leaves='receipts/stage-leaves.json'))
    print(json.dumps(dict(status=data['status'], files=data['files'], bytes=data['bytes'],
                          policy=data['strict_policy'], fix_scope=data['fix_scope'],
                          actual_gameplay_tested=False), ensure_ascii=False), flush=True)
    return data


def prepare():
    started = time.monotonic()
    frozen = freeze_inputs()
    assert not ROOT.exists(), 'Never overwrite a prior release stage.'
    base = load_base()
    saved = base.verify_stage
    base.verify_stage = lambda: None  # prepare returns before the single full verify
    try:
        begun = time.monotonic()
        base.prepare()
        stage_seconds = round(time.monotonic() - begun, 3)
    finally:
        base.verify_stage = saved
    data = verify()
    write(ROOT / 'receipts/prepare.json', dict(
        status=data['status'], total_seconds=round(time.monotonic() - started, 3),
        stage_seconds=stage_seconds, stage=str(ROOT / 'stage'),
        stage_leaves=str(ROOT / 'receipts/stage-leaves.json'),
        files=data['files'], bytes=data['bytes'], inputs=frozen,
        catalog=dict(path=str(CANDIDATE / 'catalog.json'), bytes=CATALOG_SOURCE.stat().st_size,
                     sha256=CATALOG_SHA, shipped_in_payload=False),
        provenance=git_provenance(), module_hashes=MODULE_HASHES,
        omitted_optional_build_backups=data['omitted_optional_build_backups'],
        sanitized_startup_state=data['sanitized_startup_state']))
    print(json.dumps(dict(stage=str(ROOT / 'stage'), files=data['files'],
                          bytes=data['bytes'],
                          seconds=round(time.monotonic() - started, 3)),
                     ensure_ascii=False), flush=True)


def compile_installer():
    assert Path(r'E:\QQ堂\工作区\综合返修-20261102\src\build-assets\inno-setup'
                r'\6.7.3\ISCC.exe').is_file()
    base = load_base()
    base.verify_stage = verify
    base.compile_installer()


def verify_installer():
    compiler = read(ROOT / 'receipts/compiler.json')
    installer = Path(compiler['output'])
    assert compiler['exit_code'] == 0 and installer.is_file()
    assert installer.resolve().is_relative_to((ROOT / 'artifacts').resolve())
    assert sha(installer) == compiler['sha256']
    rows = read(ROOT / 'receipts/stage-leaves.json')
    expected = {row['path']: row for row in rows}
    assert len(expected) == len(rows) == 20188
    unpacked = ROOT / 'unpacked'
    assert not unpacked.exists(), 'Never overwrite a prior unpack directory.'
    unpacked.mkdir()
    started = time.monotonic()
    args = [str(INNOUNP), '-x', '-b', '-o', '-h', '-d' + str(unpacked), str(installer)]
    result = subprocess.run(args, capture_output=True, timeout=3600, creationflags=FLAGS)
    (ROOT / 'receipts/innounp.log').write_bytes(result.stdout + result.stderr)
    assert result.returncode == 0, result.stderr[-2000:]
    app = unpacked / '{app}'
    assert app.is_dir(), app
    actual = {p.relative_to(app).as_posix() for p in app.rglob('*') if p.is_file()}
    assert actual == set(expected), (sorted(actual - set(expected))[:10],
                                    sorted(set(expected) - actual)[:10])
    total = 0
    failures = []
    for relative, row in expected.items():
        path = app / relative
        assert path.resolve().is_relative_to(app.resolve())
        if path.stat().st_size != row['bytes'] or sha(path) != row['sha256']:
            failures.append(relative)
        total += row['bytes']
    assert not failures, failures[:10]
    for relative, digest in MODULE_HASHES.items():
        assert sha(app / relative) == digest, relative
    assert STARTUP_STATE in expected
    assert expected[STARTUP_STATE]['bytes'] == len(STARTUP_STATE_BYTES)
    assert expected[STARTUP_STATE]['sha256'] == STARTUP_STATE_SHA
    state_bytes = (app / STARTUP_STATE).read_bytes()
    assert state_bytes == STARTUP_STATE_BYTES, state_bytes
    assert sha(app / STARTUP_STATE) == STARTUP_STATE_SHA
    client = app / 'runtime/client-patched'
    config = (client / 'config/GameCFG.ini').read_bytes()
    assert config.count(b'limitfps=256') == 1 and b'highResolutionClock=1' in config
    checker = subprocess.run(
        [str(CANDIDATE / 'qqt-module-check.exe'), '--client-root', str(client)],
        capture_output=True, timeout=180, creationflags=FLAGS)
    (ROOT / 'receipts/installer-module-check.log').write_bytes(checker.stdout + checker.stderr)
    policy = json.loads(checker.stdout.decode('utf-8-sig'))
    assert checker.returncode == 0 and policy['allowed'] and policy['modules'] == 45
    assert not policy['sample_execution']
    assert not (app / 'release-manifest.json').exists()
    logs = sorted(p for p in actual if p.lower().endswith('.log'))
    assert logs == [STARTUP_STATE], logs
    assert not any(p.lower().endswith('.bak') for p in actual)
    receipt = dict(
        status='PURE_UNPACK_PASS', installer_sha256=compiler['sha256'],
        installer_executed=False, pure_unpack=True, extractor='innounp 2.67.11',
        unpack_dir=str(app), game_started=False, registry_modified=False,
        payload_files_checked=len(rows), payload_bytes_checked=total,
        file_hash_mismatches=[], payload_matches_stage_exactly=True,
        unpack_seconds=round(time.monotonic() - started, 3),
        module_hashes=MODULE_HASHES, default_fps=256, high_resolution_clock=True,
        startup_state=dict(path=STARTUP_STATE, bytes=len(STARTUP_STATE_BYTES),
                           sha256=STARTUP_STATE_SHA, exact_bytes_verified=True,
                           note='sanitized startup state present in the unpacked payload'),
        strict_policy=policy, release_manifest_in_payload=False,
        passed=True,
        limitations=['Pure archive unpack only: does not execute the installer, '
                     'InstallDelete, shortcuts, registry, or the game. No multiplayer '
                     'gameplay acceptance.'])
    write(ROOT / 'receipts/install-verification.json', receipt)
    print(json.dumps({k: v for k, v in receipt.items() if k != 'unpack_dir'},
                     ensure_ascii=False), flush=True)


def publish():
    compiler = read(ROOT / 'receipts/compiler.json')
    verification = read(ROOT / 'receipts/install-verification.json')
    fresh = read(TASK / 'fresh-installed-startupfix/VERIFICATION.json')
    startup = read(TASK / 'evidence/FRESH-INSTALL-ACTIVE-FIRST-START.json')
    source = Path(compiler['output'])
    assert compiler['exit_code'] == 0 and sha(source) == compiler['sha256']
    assert verification['passed'] and verification['pure_unpack']
    assert not verification['installer_executed'] and not verification['game_started']
    assert verification['installer_sha256'] == compiler['sha256']
    assert verification['payload_matches_stage_exactly']
    assert verification['strict_policy']['allowed']
    assert fresh['fresh_install'] and not fresh['target_existed_before']
    assert fresh['installer_exit_code'] == 0
    assert fresh['installer_sha256'] == compiler['sha256']
    assert fresh['payload_files_checked'] == 20188 and not fresh['file_hash_mismatches']
    assert fresh['product_registry_restored_exactly'] and fresh['strict_policy']['allowed']
    assert fresh['startup_state_sha256'] == STARTUP_STATE_SHA
    assert Path(startup['exe']) == Path(fresh['target']) / 'runtime/client-patched/Client.exe'
    assert startup['status'] == 'NATIVE_FIRST_START_PASS'
    assert startup['normal_desktop'] and startup['visible_real_game_window']
    assert not startup['damaged_dialog'] and not startup['any_dialog']
    assert not startup['global_input_sent'] and not startup['login_attempted']
    assert startup['state_sha256_before'] == STARTUP_STATE_SHA
    assert startup['cleanup']['only_created_process_terminated']
    assert not startup['cleanup']['other_processes_touched']
    assert not PUBLIC.exists(), 'Never overwrite a delivered installer.'
    PUBLIC.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(source, PUBLIC)
    assert sha(PUBLIC) == compiler['sha256']
    PUBLIC.with_suffix('.sha256.txt').write_text(
        compiler['sha256'] + '  ' + PUBLIC.name + '\n', encoding='utf-8')
    PUBLIC.with_name(PUBLIC.stem + '-说明.txt').write_text(
        'QQ堂完整客户端：包含回包积压与进图预测修复，保留原画恢复资源、训练场功能及默认256帧'
        '（64/128/256可选）。\n'
        '本修正版补齐原生客户端必需的启动状态文件，修复全新安装后的“部分文件被损坏”提示。\n'
        '覆盖安装前请先退出游戏和启动器；无需停止或重启服务器。\n'
        '已完成逐文件核对、严格模块校验、全新空目录实际安装及正常桌面原生客户端首次启动；未登录账号。\n'
        '多人实际效果仍待真人联机验证。\n'
        'SHA256：' + compiler['sha256'] + '\n', encoding='utf-8-sig')
    review = dict(
        status='FRESH_INSTALL_AND_NATIVE_FIRST_START_VERIFIED_MULTIPLAYER_ACCEPTANCE_PENDING',
        at_utc=datetime.now(timezone.utc).isoformat(), installer=str(PUBLIC),
        bytes=PUBLIC.stat().st_size, sha256=compiler['sha256'],
        source_branch='dev/dev_1.4', feature_source_commits=list(FIX_COMMITS),
        payload=read(ROOT / 'receipts/stage.json'),
        installer_verification=verification,
        fresh_install_verification=fresh,
        native_first_start=dict(
            receipt=str(TASK / 'evidence/FRESH-INSTALL-ACTIVE-FIRST-START.json'),
            status=startup['status'], normal_desktop=startup['normal_desktop'],
            damaged_dialog=startup['damaged_dialog'], any_dialog=startup['any_dialog'],
            visible_real_game_window=startup['visible_real_game_window'],
            elapsed_seconds=startup['elapsed_seconds'], global_input_sent=False,
            login_attempted=False, cleanup=startup['cleanup']),
        installer_executed=True, game_started=True, server_changed=False,
        production_data_changed=False, actual_gameplay_tested=False,
        multiplayer_acceptance='pending')
    write(ROOT / 'DELIVERY-REVIEW.json', review)
    print(json.dumps(dict(installer=str(PUBLIC), bytes=review['bytes'],
                          sha256=review['sha256']), ensure_ascii=False), flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('prepare', 'verify', 'compile',
                                           'verify-installer', 'publish'))
    action = parser.parse_args().action
    dict(prepare=prepare, verify=verify, compile=compile_installer,
         **{'verify-installer': verify_installer}, publish=publish)[action]()
