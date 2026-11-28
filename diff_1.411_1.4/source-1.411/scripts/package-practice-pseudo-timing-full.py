"""Package a pinned practice-timing or host NPC-speed formal client without player state.

Recover the reviewed full-resource manifest/template separately. Only files
matching that manifest may be read from an existing install; mismatches must
come from a hash-identical clean baseline. Never copy an install wholesale.
"""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import shutil


HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location('peer_package', HERE / 'package-peer-diagnostics-full.py')
recipe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(recipe)


def prepare(args):
    base, install, root = args.baseline_root.resolve(), args.installed_root.resolve(), args.output_root.resolve()
    if root.exists():
        raise ValueError('Never overwrite release evidence')
    rows_path = base / 'receipts/stage-leaves.json'
    if recipe.sha(rows_path) != recipe.FORMAL_UNLIMITED_BASELINE_SHA:
        raise ValueError('Reviewed 20188-file full-resource manifest changed')
    rows = recipe.read(rows_path)
    if len(rows) != 20188:
        raise ValueError('Incomplete full-resource baseline')
    recipe.hygiene(rows)
    aux_hit = args.revision == 'aux-hit-position'
    inspection_report = args.revision == 'inspection-report'
    npc_speed = args.revision in ('npc-peer-speed', 'inspection-report', 'aux-hit-position')
    pins = (recipe.FORMAL_131_AUX_HIT_POSITION if aux_hit else
            recipe.FORMAL_131_INSPECTION_REPORT if inspection_report else
            recipe.FORMAL_131_NPC_PEER_SPEED if npc_speed else recipe.FORMAL_131_PRACTICE_PSEUDO_TIMING)
    sources = {
        'runtime/client-patched/qqtfeatures.pyd': args.native_dir / 'qqtfeatures.pyd',
        'runtime/bin/qqt-launcher-core.exe': args.controller_dir / 'qqt-launcher-core.exe',
        'runtime/client-patched/res/uiRes/uiLogin.pyc': args.ui,
        'runtime/client-patched/res/uiRes/uiMain.pyc': args.practice_ui,
        'runtime/client-patched/config/GameCFG.ini': args.game_config,
        'runtime/client-patched/object/ui/login/qqt_panel_hd.bgra': args.login_panel,
    }
    for name in pins:
        sources.setdefault(name, recipe.leaf(install, name))
        recipe.check(sources[name], pins[name])
    checker = args.controller_dir / 'qqt-module-check.exe'
    compiler = HERE.parent / 'build-assets/inno-setup/6.7.3/ISCC.exe'
    config = dict(output_root=str(root), baseline_root=str(base),
                  baseline_manifest_sha256=recipe.FORMAL_UNLIMITED_BASELINE_SHA,
                  installation_channel='formal', include_portable_diagnostics=False,
                  installer_app_id=recipe.FORMAL_APP_ID, release_version='1.31.0.0',
                  launcher_compatibility=10, client_build=3,
                  formal_revision=(recipe.FORMAL_REVISION_AUX_HIT_POSITION if aux_hit else
                                   recipe.FORMAL_REVISION_INSPECTION_REPORT if inspection_report else
                                   recipe.FORMAL_REVISION_NPC_PEER_SPEED if npc_speed else
                                   recipe.FORMAL_REVISION_PRACTICE_PSEUDO_TIMING),
                  output_filename=('QQTang-Client-Setup-20261117-aux-hit-position' if aux_hit else
                                   'QQTang-Client-Setup-20261117-inspection-report' if inspection_report else
                                   'QQTang-Client-Setup-20261116-npc-peer-speed' if npc_speed else
                                   'QQTang-Client-Setup-20261116-practice-pseudo-timing'),
                  template_name='QQTang-Client-Setup-20261104.iss',
                  template_sha256=recipe.sha(base / 'scripts/QQTang-Client-Setup-20261104.iss'),
                  compiler_args_sha256=recipe.sha(base / 'build/compiler-args.json'),
                  checker=dict(path=str(checker), bytes=checker.stat().st_size, sha256=recipe.sha(checker)),
                  compiler=dict(path=str(compiler), bytes=compiler.stat().st_size, sha256=recipe.sha(compiler)),
                  server_ip=recipe.read(base / 'stage/configs/network.json')['server_ip'],
                  overlays=[dict(path=name, source=str(sources[name]), **pin) for name, pin in pins.items()])
    recipe.profile(config)
    root.mkdir(parents=True)
    manifest, linked, copied = [], 0, 0
    for row in rows:
        name = row['path']
        target = recipe.leaf(root / 'stage', name)
        if name in pins:
            source, expected = sources[name], dict(path=name, **pins[name])
        else:
            expected = row
            options = (recipe.leaf(base / 'stage', name), recipe.leaf(install, name))
            source = next((p for p in options if p.is_file() and p.stat().st_size == row['bytes'] and
                           recipe.sha(p) == row['sha256']), None)
            if source is None:
                raise ValueError('Missing clean, manifest-identical resource: ' + name)
        target.parent.mkdir(parents=True, exist_ok=True)
        immutable = name not in pins and target.suffix.lower() in ('.img', '.wav', '.ogg', '.bin', '.zip')
        if immutable:
            os.link(source, target)
            linked += 1
        else:
            recipe.copied(source, target, expected)
            copied += 1
        manifest.append({k: expected[k] for k in ('path', 'bytes', 'sha256')})
    scripts = root / 'scripts'
    shutil.copytree(base / 'scripts', scripts)
    shutil.copy2(HERE / 'ChineseSimplified.isl', scripts / 'ChineseSimplified.isl')
    shutil.copytree(HERE.parent / 'build-assets/installer', root / 'build-assets/installer')
    template = scripts / config['template_name']
    template.write_text(recipe.installer_text(template.read_text('utf-8-sig'), config), 'utf-8-sig')
    recipe.write(root / 'receipts/stage-leaves.json', sorted(manifest, key=lambda x: x['path']))
    recipe.write(root / 'release-config.json', config)
    recipe.verify_tree(root / 'stage', config)
    policy = recipe.strict(root / 'stage', config, 'stage')
    baseline_leaves = recipe.manifest(rows)
    changed = [x['path'] for x in manifest if x['sha256'] != baseline_leaves[x['path']]['sha256']]
    allowed_changes = {
            'runtime/client-patched/qqtfeatures.pyd', 'runtime/bin/qqt-launcher-core.exe',
            'runtime/client-patched/res/uiRes/uiLogin.pyc', 'runtime/client-patched/res/uiRes/uiMain.pyc', 'runtime/client-patched/config/GameCFG.ini',
            'runtime/client-patched/object/ui/login/qqt_panel_hd.bgra'}
    if npc_speed:
        allowed_changes.add('runtime/client-patched/d3d8.dll')
    if set(changed) != allowed_changes:
        raise ValueError('Unexpected release differences: ' + repr(changed))
    recipe.write(root / 'receipts/stage.json', dict(status='PASS', files=len(manifest),
                 bytes=sum(x['bytes'] for x in manifest), changed_vs_approved_full=changed,
                 hardlinked_immutable_resources=linked, copied_files=copied, strict_policy=policy,
                 defaults=dict(operation_mode='smooth', policy='operation-first', display_fps='follow-monitor',
                               world_hz=64, small_screen_operation_mode='smooth',
                               practice_pseudo_default_ms=35, reactivation='n<50:520; otherwise520+n/5',
                               chase_target_lead_ms=35),
                 npc_speed_decoder='host-npc-table-all-grades-0..10' if npc_speed else 'unchanged',
                 inspection_failure_reporting=inspection_report,
                 scaler_unchanged=not npc_speed, installed_800x600_button_retained=npc_speed,
                 formal_install_changed=False, production_server_changed=False))
    print(json.dumps(dict(status='STAGE_PASS', files=len(manifest), changed=changed)), flush=True)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('action', choices=('prepare', 'compile', 'verify-installed'))
    p.add_argument('--output-root', type=Path, required=True)
    p.add_argument('--revision', choices=('practice-pseudo-timing', 'npc-peer-speed', 'inspection-report', 'aux-hit-position'), default='practice-pseudo-timing')
    for name in ('baseline-root', 'installed-root', 'native-dir', 'controller-dir', 'ui', 'practice-ui', 'game-config', 'login-panel', 'fresh-root'):
        p.add_argument('--' + name, type=Path)
    args = p.parse_args()
    if args.action == 'prepare':
        for key in ('baseline_root', 'installed_root', 'native_dir', 'controller_dir', 'ui', 'practice_ui', 'game_config', 'login_panel'):
            if getattr(args, key) is None:
                p.error('prepare requires --' + key.replace('_', '-'))
        prepare(args)
        return
    config = recipe.read(args.output_root / 'release-config.json')
    if args.action == 'compile':
        recipe.compile_installer(config)
        return
    if not args.fresh_root:
        p.error('verify-installed requires --fresh-root')
    rows = recipe.manifest(recipe.read(args.output_root / 'receipts/stage-leaves.json'))
    for name, row in rows.items():
        recipe.check(recipe.leaf(args.fresh_root, name), row)
    # Inno adds its own uninstall program/data, outside the player payload.
    extras = {p.relative_to(args.fresh_root).as_posix() for p in args.fresh_root.rglob('*') if p.is_file()} - set(rows)
    if extras != {'unins000.exe', 'unins000.dat'}:
        raise ValueError('Unexpected fresh-install files: ' + repr(sorted(extras)))
    policy = recipe.strict(args.fresh_root, config, 'fresh')
    recipe.write(args.output_root / 'receipts/fresh-files.json', dict(status='PASS',
                 files=len(rows), installer_extras=sorted(extras), strict_policy=policy))
    print(json.dumps(dict(status='FRESH_FILES_PASS', files=len(rows))), flush=True)


if __name__ == '__main__':
    main()
