"""Build the 2026-11-12 formal full installer from hash-pinned product inputs.

Reuse the reviewed original-art recipe and its fresh-install startup fix.
Preserve all four currently installed UI modules, not the older package's UI.
No development payload, credentials, player state, server, or QA controller.
"""
import argparse
import contextlib
from datetime import datetime, timezone
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil


TASK = Path(r'E:\QQ堂\工作区\辅机自主路线恢复-20261111')
ROOT = TASK / 'release-formal-20261112'
FORMAL = Path(r'E:\ds工作区\codex\2026-09-18\new-chat\work\installer-check-20260920')
NATIVE = TASK / 'spatial-stop/candidate'
SCRIPT = Path(__file__).with_name('package-secondary-route-full.py')
SCRIPT_SHA = 'c7cdc5216ff8c999a31beaf40ece99995cc13437bb9577f38c325c3ed60e4eb0'
UI = {
    'uiMain.pyc': ('23dd9c4c48298177b9d6f2437635b6a45d42f1fb9fef39e2929545145a8f6b38',
                   '12f5f9a11ef04695344f28c68a08b874b89fe5b0f0ba05acb63a24107d428c16', 778138),
    'uiGame.pyc': ('7f110cb9242240b02554adf1fcc93b2d3ced94dc6b84205061920e93f0c8be8d',
                   '1e896e54c2f5ff811f4b5b153d08f7f5cdf8b9e45c5bcae82a5faf36ebab10b1', 117758),
    'uiRoom.pyc': ('cbce28e4f2de7a0fef680a9aa6b452d2b92318708781070a4a943e4d39d18722',
                   '1f025105afe9f6b328a33abcae854eb6649cafb78c6e65f8e1dc2b0e2b7492bf', 337538),
    'uiSelRoom.pyc': ('49fc46ed2c1564b12cb4a011e1234f8ce07bd79088d4de5973dc2abe06f8b889',
                      'b84c0e7d505d180fd8289c716397ab8131013525797b5c661c9e44cbe47b42fa', 372831),
}
HELPERS = Path(r'E:\QQ堂\工作区\辅机自主路线核查-20261110\evidence')
HELPER_HASHES = {
    HELPERS / 'test-startupfix-clean-install.py': 'b7d1d8ac1044e982d61edf7ee9eb74327ccca3dea1140150c706346131fc97fe',
    HELPERS / 'run-private-desktop-installer.py': '820375dc62a010d1b3ba6249393f0e13efd49bcc861e33e2ab2ec38780444af6',
    HELPERS / 'probe-active-fresh-install.py': '2428b24d2c609dcace30106bcb1f70cedf25af01aa9f93e3530564834e6b6009',
    HELPERS / 'probe-fresh-startup.py': '3f2944c48e2af359e4f854b30324a5464ee5f3fd3e3fbcb765b4c129848967e9',
    Path(r'E:\QQ堂\工作区\双击补泡-20261110\audit\test-bubble-assist-installer.py'):
        'c73194e8dd275e5ac6d6299bda45152c17e9fd06fb9f713a58b9510076e46a23',
}


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


assert sha(SCRIPT) == SCRIPT_SHA, 'Reviewed installer wrapper changed'
recipe = load_module('secondary_full_recipe', SCRIPT)
recipe.TASK = TASK
recipe.ROOT = ROOT
recipe.CANDIDATE = TASK / 'package-formal-c9-inputs'
recipe.SRC = TASK / 'src'
recipe.PUBLIC = ROOT / 'delivery/QQ堂客户端-20261112-正式版-辅机路线修复.exe'
recipe.OUTPUT = 'QQTang-Client-Setup-20261112-formal-secondary-c9'
recipe.FIX_COMMITS = ('9dff57e8031f2d09fb134dcc431a324c09b9a61d',
                      '0a4aba9bb49f107d5a8183944f723a75a3764114')
recipe.INPUTS = {
    'qqtfeatures.pyd': (NATIVE / 'qqtfeatures.pyd',
                        '25c0816af769a2a2dd06291ed3dfae69470bb7e9cdd1057c195e06c3584765db', 3034624),
    # Formal protocol 8; the protocol 9 QA controller must not ship.
    'qqt-launcher-core.exe': (NATIVE / 'qqt-launcher-core-formal8.exe',
                             '94aba28fda8792d6f1c32a638fea661041c982a324564c52fa3eab5088dc65fa', 18301952),
    'qqt-module-check.exe': (NATIVE / 'qqt-module-check.exe',
                            'b9210d679ec1b80235f307eae26cef5043a81916ecb3a931a626ce49a9f80cb3', 5173248),
}
recipe.INPUTS.update({name: (FORMAL / 'runtime/client-patched/res/uiRes' / name, after, size)
                      for name, (before, after, size) in UI.items()})
recipe.CATALOG_SOURCE = NATIVE / 'catalog.json'
recipe.CATALOG_SHA = '3779ab3317c171ce555045399ab87889ecef8f384f24469bacdbff0fe767c5c9'
recipe.MODULE_HASHES = {
    'runtime/client-patched/qqtfeatures.pyd': recipe.INPUTS['qqtfeatures.pyd'][1],
    'runtime/bin/qqt-launcher-core.exe': recipe.INPUTS['qqt-launcher-core.exe'][1],
    **{'runtime/client-patched/res/uiRes/' + name: after
       for name, (before, after, size) in UI.items()},
}
original_load_base = recipe.load_base


def load_base():
    base = original_load_base()
    for name, (before, after, size) in UI.items():
        base.CHANGES['runtime/client-patched/res/uiRes/' + name] = (name, before, after)
    assert len(base.CHANGES) == 6
    return base


def annotate_stage():
    data = recipe.read(ROOT / 'receipts/stage.json')
    # These are stale claims from the historical bubble-assist base recipe.
    for key in ('practice_only', 'automatic', 'user_switch', 'trigger_ms',
                'active_ms', 'repeat_delay_ms', 'actual_gameplay_tested'):
        data.pop(key, None)
    acceptance_path = TASK / 'spatial-stop/audit/LIVE-ACCEPTANCE.json'
    acceptance = recipe.read(acceptance_path)
    assert acceptance['candidate_sha256'] == recipe.INPUTS['qqtfeatures.pyd'][1]
    assert acceptance['status'] == 'accepted_local_test' and acceptance['formal_install_allowed']
    data.update(
        generated_utc=datetime.now(timezone.utc).isoformat(),
        fix_scope='C9 spatial secondary autonomy through native Stop transitions',
        formal_controller_protocol=8, qa_controller_in_payload=False,
        product_inputs_match_local_formal=True,
        preserved_features='Current formal native composition and all four installed UI modules; original art; default 256 FPS, 64/128/256 options.',
        inherited_buffer_mode='Current formal practice-only 50ms buffer, not historical 30ms automatic repeat.',
        live_acceptance=dict(receipt=str(acceptance_path), status=acceptance['status'],
                             scope=acceptance['scope'], records=acceptance['records'],
                             limits=acceptance['limits']),
        player_payload_hygiene=recipe.payload_hygiene(recipe.read(ROOT / 'receipts/stage-leaves.json')),
        provenance=recipe.git_provenance(), server_changed=False,
        payload_manifest=dict(authoritative='receipts/stage-leaves.json',
                              files=data['files'], release_manifest_in_payload=False))
    for relative, digest in recipe.MODULE_HASHES.items():
        assert sha(FORMAL / relative) == digest, relative
    recipe.write(ROOT / 'receipts/stage.json', data)
    return data


def verify():
    base = load_base()
    base.verify_stage()
    data = annotate_stage()
    recipe.write(ROOT / 'receipts/verify.json', dict(
        status='PASS', files=data['files'], bytes=data['bytes'],
        module_hashes=recipe.MODULE_HASHES, strict_policy=data['strict_policy'],
        product_inputs_match_local_formal=True))
    print(json.dumps(dict(status='PASS', files=data['files'], bytes=data['bytes'],
                          protocol=8, modules=data['strict_policy']['modules'])), flush=True)
    return data


recipe.load_base = load_base
recipe.annotate_stage = annotate_stage
recipe.verify = verify


def fresh_install():
    """Use the reviewed empty-directory installer harness; restore its registry key."""
    for path, digest in HELPER_HASHES.items():
        assert sha(path) == digest, path
    evidence = ROOT / 'evidence'
    evidence.mkdir(exist_ok=True)
    desktop = evidence / 'run-private-desktop-installer.py'
    assert not desktop.exists()
    shutil.copy2(HELPERS / desktop.name, desktop)
    harness = load_module('formal_fresh_install', HELPERS / 'test-startupfix-clean-install.py')
    harness.TASK = ROOT
    harness.RELEASE = ROOT
    harness.OUT = ROOT / 'fresh-install'
    harness.TARGET = harness.OUT / 'client'
    # The old harness resolves this task-owned path when running its checker.
    checker_dir = ROOT / 'package-secondary-route-inputs'
    checker_dir.mkdir(exist_ok=False)
    shutil.copy2(recipe.CANDIDATE / 'qqt-module-check.exe', checker_dir / 'qqt-module-check.exe')
    harness.main()


def first_start():
    for path, digest in HELPER_HASHES.items():
        assert sha(path) == digest, path
    harness = load_module('formal_native_first_start', HELPERS / 'probe-active-fresh-install.py')
    harness.HERE = ROOT / 'evidence'
    harness.TASK = ROOT
    harness.ROOT = ROOT / 'fresh-install/client'
    harness.CLIENT = harness.ROOT / 'runtime/client-patched'
    harness.IMAGE = harness.CLIENT / 'Client.exe'
    harness.STATE = harness.CLIENT / 'QQTLiveUpdateLogFile.log'
    assert not (harness.HERE / 'FRESH-INSTALL-ACTIVE-FIRST-START.json').exists()
    with (harness.HERE / 'native-first-start.log').open('x', encoding='utf-8') as log:
        with contextlib.redirect_stdout(log):
            code = harness.main()
    assert code == 0
    report = recipe.read(harness.HERE / 'FRESH-INSTALL-ACTIVE-FIRST-START.json')
    print(json.dumps({key: report[key] for key in (
        'status', 'elapsed_seconds', 'visible_real_game_window', 'any_dialog',
        'login_attempted', 'global_input_sent', 'cleanup')}, ensure_ascii=False), flush=True)


def publish():
    compiled = recipe.read(ROOT / 'receipts/compiler.json')
    unpacked = recipe.read(ROOT / 'receipts/install-verification.json')
    fresh = recipe.read(ROOT / 'fresh-install/VERIFICATION.json')
    startup = recipe.read(ROOT / 'evidence/FRESH-INSTALL-ACTIVE-FIRST-START.json')
    source = Path(compiled['output'])
    assert compiled['exit_code'] == 0 and sha(source) == compiled['sha256']
    assert unpacked['passed'] and unpacked['installer_sha256'] == compiled['sha256']
    assert fresh['fresh_install'] and fresh['installer_exit_code'] == 0
    assert fresh['installer_sha256'] == compiled['sha256']
    assert fresh['product_registry_restored_exactly'] and not fresh['file_hash_mismatches']
    assert fresh['strict_policy']['allowed'] and fresh['strict_policy']['modules'] == 45
    assert startup['status'] == 'NATIVE_FIRST_START_PASS'
    assert not startup['any_dialog'] and not startup['login_attempted']
    assert startup['cleanup']['only_created_process_terminated']
    assert not startup['cleanup']['other_processes_touched']
    assert not recipe.PUBLIC.exists()
    recipe.PUBLIC.parent.mkdir(exist_ok=True)
    shutil.copy2(source, recipe.PUBLIC)
    assert sha(recipe.PUBLIC) == compiled['sha256']
    recipe.PUBLIC.with_suffix('.sha256.txt').write_text(
        compiled['sha256'] + '  ' + recipe.PUBLIC.name + '\n', encoding='utf-8')
    recipe.PUBLIC.with_name(recipe.PUBLIC.stem + '-说明.txt').write_text(
        'QQ堂完整正式版客户端，默认256帧，64/128/256可选。\n'
        '包含本机已实装的辅机自主路线修复和飞鸟计时修复，保留当前正式版四份界面脚本与原画资源。\n'
        '本轮辅机修复已完成本地双客户端专项验证；寻路失败、同格目标等残余停顿仍可能存在。\n'
        '安装包已完成逐文件哈希核对、45模块严格校验、全新目录实际安装及原生客户端首次启动。\n'
        '安装前请退出游戏和启动器。服务器无需配套更新。\n'
        'SHA256：' + compiled['sha256'] + '\n', encoding='utf-8-sig')
    report = dict(
        status='FULL_FORMAL_INSTALLER_FRESH_INSTALL_AND_NATIVE_START_PASS',
        at_utc=datetime.now(timezone.utc).isoformat(), installer=str(recipe.PUBLIC),
        bytes=recipe.PUBLIC.stat().st_size, sha256=compiled['sha256'],
        payload=recipe.read(ROOT / 'receipts/stage.json'),
        pure_unpack=unpacked, fresh_install=fresh, native_first_start=startup,
        server_changed=False, cloud_changed=False, production_player_data_changed=False)
    recipe.write(ROOT / 'DELIVERY-REVIEW.json', report)
    print(json.dumps(dict(installer=str(recipe.PUBLIC), bytes=report['bytes'],
                          sha256=report['sha256']), ensure_ascii=False), flush=True)


if __name__ == '__main__':
    actions = dict(prepare=recipe.prepare, verify=verify, compile=recipe.compile_installer,
                   **{'verify-installer': recipe.verify_installer, 'fresh-install': fresh_install,
                      'first-start': first_start}, publish=publish)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=actions)
    actions[parser.parse_args().action]()
