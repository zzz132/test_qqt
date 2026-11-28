"""Package the reviewed formal-client composition, not the development tree.

The original-art release is a hash-locked input. Only the three locally
reviewed bubble-assist artifacts replace its payload. Optional executable
build backups stay with the baseline evidence, outside the player directory.
QQTLiveUpdateLogFile.log is required native startup state despite its .log
suffix: it ships as the fixed all-zero baseline template and its [Files] entry
is kept. This script never launches the installer, game, or a server.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import time


TASK = Path(r'E:\QQ堂\工作区\双击补泡-20261110')
ROOT = TASK / 'release-practice-bubble-assist-20261110'
BASE = Path(r'E:\QQ堂\工作区\高清撤回恢复原画-20261108\release-original-art-20261108')
CANDIDATE = TASK / 'formal-candidate'
ISCC = Path(r'E:\QQ堂\工作区\综合返修-20261102\src\build-assets\inno-setup\6.7.3\ISCC.exe')
PUBLIC = Path(r'E:\QQ堂\工作区\综合返修-20261102\交付\QQ堂客户端-20261110-完整版-训练场双泡辅助.exe')
OUTPUT = 'QQTang-Client-Setup-20261110-practice-bubble-assist'
MANIFEST_SHA = '8898cbe474251b8d123dc10ef3f4f06a53cb316acc421bb3b848bf55b8e25c28'
ASSETS = {
    'scripts/QQTang-Client-Setup-20261104.iss': 'a73da039a6fb26eb42c75cf7d2e57be489d18dea822fb8fbdb22fc2743d03de2',
    'scripts/ChineseSimplified.isl': 'e0b0b350e2245f3c5e65586dfe43d574f6e7f06f2261149aba284954b3fc9a8d',
    'scripts/release-version.iss': '9861953f99720c8750fc822d68fe3fcb92e45e1e7dbc48bda9b588ae3e267f73',
    'build-assets/installer/welcome.png': '49d01c5d492f70765a6ab197133cfe14840103b0866ad0e0eceaf25257f7d520',
    'build-assets/installer/欢聚一堂.ico': 'dcf44cd7b4fa25842fce68e152fe1c5e0c6577bcdc7f70c212823963200afae4',
    'build-assets/installer/许可.txt': 'f6646716bb2541fa78e085d5fa0149b8d2e9ed7f01e9df032cf626e0fcde5923',
}
# Candidate filename, exact before hash, exact after hash.
CHANGES = {
    'runtime/client-patched/qqtfeatures.pyd': (
        'qqtfeatures.pyd',
        '073f8184581d8a884d13e13ec2d450c547c9828601ba675c29118fb4a85ea379',
        'f0b8654ebce6a903838b938ff8e8311eac0d6e01f7996a5f120aea92bdbde01a'),
    'runtime/client-patched/res/uiRes/uiMain.pyc': (
        'uiMain.pyc',
        '23dd9c4c48298177b9d6f2437635b6a45d42f1fb9fef39e2929545145a8f6b38',
        '7152312d79a187d2a1584af8ca6090764b08bac4d3613c04cae4b0e362d04746'),
    'runtime/bin/qqt-launcher-core.exe': (
        'qqt-launcher-core.exe',
        '60d945e65a9e2e9e5f3195bfcd1bf2b10cfce6ed81cec9778a2c511b34418f64',
        '84d7d6216dc89362c50ad680f6723cbf1a1a0f01d3260a87b1c850f1323e8445'),
}
BACKUPS = {
    'runtime/client-patched/Client.exe.before-bubble-20b4d246c0cc.bak',
    'runtime/client-patched/Client.exe.before-frame16-b4d7e07e6c7f.bak',
}
# Client.exe opens this path (0x43D678) with fopen(...,"r") at 0x43D6A2 and
# aborts with the "部分文件被损坏" warning when it is absent. It is required
# startup state, not a run log, so the fixed sanitized baseline bytes ship
# and are never omitted. Any other runtime log still stays out of the payload.
STARTUP_STATE = 'runtime/client-patched/QQTLiveUpdateLogFile.log'
STARTUP_STATE_BYTES = b'state =     0\r\nrpi =     0\r\ndfi =     0\r\n'
STARTUP_STATE_SHA = 'd88e744eb0bb7fb1434d7b169d1c1e5ccb786747e93a8a67a207723ca2e84fa8'
OMIT = BACKUPS
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
INDEX_SHA = 'a9538c021f9a3460ab4e5b47533b54c79a1d9002c96c126d4273463b7b73a878'
FLAGS = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def read(path):
    return json.loads(path.read_text('utf-8-sig'))


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def leaf_path(root, relative):
    assert relative and '\\' not in relative and not Path(relative).is_absolute()
    result = root / relative
    assert result.resolve().is_relative_to(root.resolve()), relative
    assert not result.is_symlink(), relative
    return result


def installer_text(original):
    # The baseline [Files] line already ships the required startup state with
    # onlyifdoesntexist uninsneveruninstall; it must be preserved verbatim so
    # fresh installs get the sanitized template and existing state is kept.
    # Only the two optional executable backups are dropped from the payload.
    state_entry = ('Source: "{#StageDir}\\runtime\\client-patched\\QQTLiveUpdateLogFile.log"; '
                   'DestDir: "{app}\\runtime\\client-patched"; '
                   'Flags: onlyifdoesntexist uninsneveruninstall\n')
    assert original.count(state_entry) == 1 and original.count('[Files]') == 1
    additions = '\n'.join('Type: files; Name: "{app}\\' + rel.replace('/', '\\') + '"'
                          for rel in sorted(BACKUPS)) + '\n\n'
    return original.replace('[Files]', additions + '[Files]')


def expected_rows():
    path = BASE / 'receipts/stage-leaves.json'
    assert sha(path) == MANIFEST_SHA
    rows = read(path)
    assert len(rows) == len({r['path'].casefold() for r in rows}) == 20190
    assert OMIT <= {r['path'] for r in rows} and STARTUP_STATE in {r['path'] for r in rows}
    state_row = next(r for r in rows if r['path'] == STARTUP_STATE)
    assert state_row['bytes'] == len(STARTUP_STATE_BYTES) and state_row['sha256'] == STARTUP_STATE_SHA
    for relative, (_, before, after) in CHANGES.items():
        assert next(r['sha256'] for r in rows if r['path'] == relative) == before
        assert sha(CANDIDATE / CHANGES[relative][0]) == after
    return rows


def check_policy(client):
    result = subprocess.run([str(CANDIDATE / 'qqt-module-check.exe'), '--client-root', str(client)],
                            capture_output=True, timeout=120, creationflags=FLAGS)
    (ROOT / 'receipts/stage-module-check.log').write_bytes(result.stdout + result.stderr)
    policy = json.loads(result.stdout.decode('utf-8-sig'))
    # Two optional backup PEs are absent; the required module catalog is intact.
    assert result.returncode == 0 and policy['allowed'] and policy['modules'] == 45
    assert not policy['sample_execution']
    return policy


def verify_stage():
    rows = expected_rows()
    expected = {r['path']: r for r in rows if r['path'] not in OMIT}
    stage = ROOT / 'stage'
    actual = {p.relative_to(stage).as_posix() for p in stage.rglob('*') if p.is_file()}
    assert actual == set(expected), (sorted(actual - set(expected))[:10], sorted(set(expected) - actual)[:10])
    leaves = []
    for relative, old in expected.items():
        path = leaf_path(stage, relative)
        wanted = CHANGES[relative][2] if relative in CHANGES else old['sha256']
        assert sha(path) == wanted, relative
        assert path.stat().st_size == ((CANDIDATE / CHANGES[relative][0]).stat().st_size
                                      if relative in CHANGES else old['bytes']), relative
        if relative == STARTUP_STATE:
            # Fixed sanitized template, not an old player log.
            assert old['bytes'] == len(STARTUP_STATE_BYTES) and old['sha256'] == STARTUP_STATE_SHA
            assert path.read_bytes() == STARTUP_STATE_BYTES, relative
        elif path.suffix.lower() == '.log':
            raise AssertionError('Unexpected runtime log in payload: ' + relative)
        leaves.append(dict(path=relative, bytes=path.stat().st_size, sha256=wanted))
    client = stage / 'runtime/client-patched'
    assert sha(client / 'Client.exe') == CLIENT_SHA
    config = (client / 'config/GameCFG.ini').read_bytes()
    assert config.count(b'limitfps=256') == 1 and b'highResolutionClock=1' in config
    index = client / 'res/qqt-hd/index.bin'
    assert sha(index) == INDEX_SHA
    data = index.read_bytes()
    count = struct.unpack_from('<I', data, 8)[0]
    assert data[:8] == b'QQTHDIM1' and len(data) == 12 + count * 80 and count == 5090
    pixels = {p.name for p in (index.parent / 'pixels').iterdir()}
    refs = {data[12+i*80+48:12+i*80+80].hex()+'.bin' for i in range(count)}
    # The approved release also retains two unreferenced baseline pixels.
    # The full leaf manifest above pins these without silently removing them.
    assert len(pixels) == 5089 and refs <= pixels
    script = ROOT / 'scripts/QQTang-Client-Setup-20261104.iss'
    original = (BASE / 'scripts/QQTang-Client-Setup-20261104.iss').read_text('utf-8-sig')
    assert script.read_text('utf-8-sig') == installer_text(original)
    assert not re.search(r'^\[(Run|Registry)\]\s*$', original, re.M | re.I)
    write(ROOT / 'receipts/stage-leaves.json', leaves)
    result = dict(status='PASS', baseline=str(BASE), baseline_manifest_sha256=MANIFEST_SHA,
                  files=len(leaves), bytes=sum(x['bytes'] for x in leaves),
                  changed_files=list(CHANGES), omitted_optional_build_backups=sorted(BACKUPS),
                  sanitized_startup_state=dict(
                      path=STARTUP_STATE, bytes=len(STARTUP_STATE_BYTES),
                      sha256=STARTUP_STATE_SHA, retained=True,
                      note='Fixed all-zero native startup state shipped as the reviewed '
                           'baseline template; no player log content and not omitted.'),
                  strict_policy=check_policy(client), install_script_sha256=sha(script),
                  client_sha256=CLIENT_SHA, original_art_index_sha256=INDEX_SHA,
                  original_art_records=5090, original_art_pixel_files=5089,
                  default_fps=256, fps_options=[64,128,256],
                  monster_movement_hz=64, monster_ai_hz=64,
                  practice_only=True, automatic=True, user_switch=False,
                  trigger_ms=111, active_ms=390, repeat_delay_ms=30,
                  actual_gameplay_tested=False, server_changed=False)
    write(ROOT / 'receipts/stage.json', result)
    print(json.dumps(result, ensure_ascii=False), flush=True)


def prepare():
    assert not ROOT.exists(), 'Never overwrite a prior release stage.'
    rows = expected_rows()
    # Validate every source leaf before creating any shared immutable links.
    source_stage = BASE / 'stage'
    assert {p.relative_to(source_stage).as_posix() for p in source_stage.rglob('*') if p.is_file()} == {r['path'] for r in rows}
    for row in rows:
        source = leaf_path(source_stage, row['path'])
        assert source.stat().st_size == row['bytes'] and sha(source) == row['sha256'], row['path']
    for relative, digest in ASSETS.items():
        assert sha(BASE / relative) == digest, relative
    # The catalog keeps the exact installed Client.exe, not another dev build.
    catalog = read(CANDIDATE / 'catalog.json')
    assert next(x['sha256'] for x in catalog if x['path'] == 'Client.exe') == CLIENT_SHA
    for relative in BACKUPS:
        assert next(x['optional_archive'] for x in catalog
                    if x['path'] == relative.removeprefix('runtime/client-patched/'))
    for name in ('receipts', 'build', 'artifacts'):
        (ROOT / name).mkdir(parents=True)
    for row in rows:
        relative = row['path']
        if relative in OMIT:
            continue
        source = source_stage / relative
        target = leaf_path(ROOT / 'stage', relative)
        target.parent.mkdir(parents=True, exist_ok=True)
        if relative == STARTUP_STATE:
            target.write_bytes(STARTUP_STATE_BYTES)
        elif relative in CHANGES:
            shutil.copy2(CANDIDATE / CHANGES[relative][0], target)
        elif relative.startswith('configs/') or source.suffix.lower() in (
                '.ini', '.cfg', '.xml', '.json', '.tpf', '.txt', '.log', '.dat'):
            shutil.copy2(source, target)
        else:
            os.link(source, target)
    for relative in ASSETS:
        target = ROOT / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(BASE / relative, target)
    script = ROOT / 'scripts/QQTang-Client-Setup-20261104.iss'
    text = script.read_text('utf-8-sig')
    script.write_text(installer_text(text), encoding='utf-8-sig', newline='')
    verify_stage()


def compile_installer():
    verify_stage()
    output = ROOT / 'artifacts' / (OUTPUT + '.exe')
    assert not output.exists(), 'Never overwrite a compiled artifact.'
    args = [str(ISCC), '/DStageDir='+str(ROOT/'stage'), '/DArtifactDir='+str(ROOT/'artifacts'),
            '/DChineseMessages='+str(ROOT/'scripts/ChineseSimplified.isl'),
            '/DAppVersion=1.3.0.0', '/DAppDisplayVersion=1.3', '/DOutputBaseFilename='+OUTPUT,
            '/DInstallerCompression=lzma2/max', '/DInstallerDictionarySize=32768',
            '/DInstallerBlockThreads=1', str(ROOT/'scripts/QQTang-Client-Setup-20261104.iss')]
    write(ROOT/'build/compiler-args.json', args)
    started = time.monotonic()
    with (ROOT/'build/iscc.log').open('xb') as log, (ROOT/'build/iscc.err').open('xb') as err:
        process = subprocess.Popen(args, cwd=ROOT, stdout=log, stderr=err, creationflags=FLAGS)
        (ROOT/'build/iscc.pid').write_text(str(process.pid), encoding='ascii')
        code = process.wait()
    result = dict(exit_code=code, elapsed_s=round(time.monotonic()-started, 3), output=str(output),
                  bytes=output.stat().st_size if output.exists() else 0,
                  sha256=sha(output) if output.exists() else None)
    write(ROOT/'receipts/compiler.json', result)
    assert code == 0 and 200_000_000 < result['bytes'] < 300_000_000, result
    print(json.dumps(result, ensure_ascii=False), flush=True)


def publish():
    compiler = read(ROOT/'receipts/compiler.json')
    verified = read(ROOT/'receipts/install-verification.json')
    source = Path(compiler['output'])
    assert compiler['exit_code'] == 0 and sha(source) == compiler['sha256']
    assert verified['passed'] and verified['installer_sha256'] == compiler['sha256']
    assert verified['product_registry_restored_exactly'] and not verified['game_started']
    assert not PUBLIC.exists(), 'Never overwrite a delivered installer.'
    shutil.copy2(source, PUBLIC)
    assert sha(PUBLIC) == compiler['sha256']
    PUBLIC.with_suffix('.sha256.txt').write_text(compiler['sha256']+'  '+PUBLIC.name+'\n', encoding='utf-8')
    PUBLIC.with_name(PUBLIC.stem+'-说明.txt').write_text(
        'QQ堂完整客户端：训练场自动补按放泡。\n'
        '仅本地探险训练场自动启用，不设开关。两次放泡键间隔不超过111ms，激活390ms；'
        '激活后续每次按下，30ms后补一次输入。激活的第二次按下本身不补按。\n'
        '沿用当前放泡键绑定。容量、格子及人物状态仍按原游戏判定；不保证同格放出第二泡。\n'
        '保留原画恢复版资源、怪物移动与AI64帧，默认256帧及64/128/256选项。\n'
        '请先退出旧游戏和启动器，再覆盖原安装目录。无需停止或重启服务器。\n'
        '安装文件和严格模块校验通过；真人训练场操作及F5/F9验收仍待实测。\n'
        'SHA256：'+compiler['sha256']+'\n', encoding='utf-8-sig')
    review = dict(status='FULL_INSTALLER_VERIFIED_GAMEPLAY_ACCEPTANCE_PENDING',
                  at_utc=datetime.now(timezone.utc).isoformat(), installer=str(PUBLIC),
                  bytes=PUBLIC.stat().st_size, sha256=compiler['sha256'],
                  source_branch='dev/dev_1.4', feature_source_commit='5f584ea432d84a9771d53d04b62cd5e8cf03f6fe',
                  payload=read(ROOT/'receipts/stage.json'), installer_verification=verified,
                  feature_review=str(TASK/'ROOT-DELIVERY-REVIEW.json'),
                  server_stopped=False, server_restarted=False, production_data_changed=False,
                  actual_gameplay_tested=False, deepseek_used=False, emulator_used=False)
    write(ROOT/'DELIVERY-REVIEW.json', review)
    print(json.dumps(dict(installer=str(PUBLIC), bytes=review['bytes'], sha256=review['sha256']),
                     ensure_ascii=False), flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=('prepare', 'verify', 'compile', 'publish'))
    action = parser.parse_args().action
    dict(prepare=prepare, verify=verify_stage, compile=compile_installer, publish=publish)[action]()
