"""Package a frozen formal full client or an isolated diagnostics trial.

Reuse the reviewed complete-resource manifest, Inno template, compiler arguments,
and innounp verification. All inputs are pinned in a private build configuration.
This intentionally does not rebuild the latest development gameplay or deploy
anything. prepare/compile/verify are separate resumable, evidence-producing steps.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import time


STARTUP = 'runtime/client-patched/QQTLiveUpdateLogFile.log'
STARTUP_BYTES = b'state =     0\r\nrpi =     0\r\ndfi =     0\r\n'
STARTUP_SHA = 'd88e744eb0bb7fb1434d7b169d1c1e5ccb786747e93a8a67a207723ca2e84fa8'
NATIVE = {'runtime/client-patched/qqtfeatures.pyd', 'runtime/bin/qqt-launcher-core.exe'}
SUPPORT = 'support/scene-diagnostics/'
FORMAL_APP_ID = '{{16C91FC3-6B77-4612-BEE4-224195A49773}'
FORMAL_NAME = '#define ReleaseAppName "堂屿旧梦客户端"'
FORMAL_FOLDER = '#define InstallFolder "QQTang"'
FORMAL_BASELINE_SHA = '99511c5683dc69464c06cf524dbcd337ed390032b66fa787e70963f7fd489b41'
FORMAL_NATIVE = {
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3040256, sha256='4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='0f86477775c35b13313dce4696644a0048c76752192579b823bdd257b0c7962d'),
}
FORMAL_131 = {
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3040256, sha256='d42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d'),
    'runtime/bin/qqt-login-immediate.exe': dict(bytes=5963264, sha256='02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'),
    'QQTang-Client.exe': dict(bytes=3458048, sha256='618b887506f4f7bffd89a9a346cdb55033b61eca53f6f67345187c303b8b1034'),
}
# Explicitly registered revision: same launcher/login/client leaves as FORMAL_131,
# only the paired pyd and launcher core differ. Selected only by naming it while
# the complete 1.31.0.0 / compatibility 10 / build 3 contract still holds.
FORMAL_REVISION_NOPATH_V2 = 'nopath-v2-20261114'
FORMAL_131_NOPATH_V2 = {
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3051008, sha256='61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='277012d302314511e6291e24a84d24a5784eb1d3b8f99f4b6bb82ae3672a05a1'),
    'runtime/bin/qqt-login-immediate.exe': dict(bytes=5963264, sha256='02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'),
    'QQTang-Client.exe': dict(bytes=3458048, sha256='618b887506f4f7bffd89a9a346cdb55033b61eca53f6f67345187c303b8b1034'),
}
FORMAL_REVISION_OPERATION_1024 = 'local-operation-1024-20261115'
FORMAL_131_OPERATION_1024 = {
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3064320, sha256='7cdcace62cc16cffce85d6b1d08f029d1438382b12f1a39eec0e22cb022cfc56'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='b661375c8619e849b6c68b3cce35de8d8411e40665305e7ecfcaa7606522c79f'),
    'runtime/bin/qqt-login-immediate.exe': dict(bytes=5963264, sha256='02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'),
    'QQTang-Client.exe': dict(bytes=3458048, sha256='618b887506f4f7bffd89a9a346cdb55033b61eca53f6f67345187c303b8b1034'),
    'runtime/client-patched/res/uiRes/uiLogin.pyc': dict(bytes=49335, sha256='ecafec1e0db245ef04f1c20cba6fdca825e585b06f3792e4b4e018fa09be0d50'),
    'runtime/client-patched/config/GameCFG.ini': dict(bytes=2688, sha256='8e9271ffb473b15edd516dc6883e0dfb04cd074dff1a76141bf159661f37dce0'),
}
FORMAL_REVISION_OPERATION_LIVE_HUD = 'local-operation-1024-live-hud-20261115'
FORMAL_131_OPERATION_LIVE_HUD = {
    **FORMAL_131_OPERATION_1024,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3084288, sha256='8b39edb027d101e4607ca3079b99957f5346ca12ea737917cc81a27d0d6b9d26'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='52600fed1a5dd97f60f549eb6e1119e7e5f6dbda0baf789a16f518f6f7a4aa39'),
}
FORMAL_REVISION_OPERATION_NO_BUFFER = 'local-operation-1024-timing520-no-buffer-20261115'
FORMAL_131_OPERATION_NO_BUFFER = {
    **FORMAL_131_OPERATION_LIVE_HUD,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3078144, sha256='aa7839b4487606963665ae8cc40664549f6bebc359f0c8274cebe73015901e04'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='f9afc498663db41b0a07b1893ff83346ec9c9d4f3413eeecb11b73a8f1960328'),
}
FORMAL_REVISION_OPERATION_PEER_PHASE_PRACTICE32 = 'local-operation-1024-peer-phase-practice32-20261115'
FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32 = {
    **FORMAL_131_OPERATION_NO_BUFFER,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3091968, sha256='507e303248610c0009113e7a19003cc4b149ec51c272ef9f7108570986eaceb6'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='3b4b26ca61f81f839f40eae4361aade9dffb422ca3bb682ba9e39817d487664e'),
    'runtime/client-patched/res/uiRes/uiMain.pyc': dict(bytes=780886, sha256='afd5a12919d604ad29410127bccfa17fea8bc24ee7d64ab6509155e0d5efd4aa'),
}
FORMAL_REVISION_INPUT_STABILITY_SMALL_SCREEN = 'input-stability-small-screen-flame502-20261115'
FORMAL_131_INPUT_STABILITY_SMALL_SCREEN = {
    **FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3102208, sha256='0c325cbd6b11319a84ed9a87f14ad720f4d9b4030f450c680f23056635dc2123'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='7a6775c45bd61b35e69226234bc467674893174ccea160e3f0acc47b7b7ef34f'),
    'runtime/client-patched/d3d8.dll': dict(bytes=1724928, sha256='7b264a746ad30f01f0e0d4ff70f85901c42efbb415bf0078b0a25bfa143b0fe1'),
}
FORMAL_REVISION_RENDER_PRIORITY_HD_WORKER = 'render-priority-hd-worker-20261115'
FORMAL_131_RENDER_PRIORITY_HD_WORKER = {
    **FORMAL_131_INPUT_STABILITY_SMALL_SCREEN,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3102720, sha256='c4a555d7b3246d775633a6632607ba611afa5c4295c85501934e9d4d4cf4ecc4'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='ae22107e3c9c20a4e1f1ccfc8ceab60df8c48166b748542e7d64b840441dcc1b'),
    'runtime/client-patched/d3d8.dll': dict(bytes=1756160, sha256='88ccf84524937c0556e17aee4b7dd6f5c0ceeed3b0c1a8bfad9ae363edd27b3e'),
    'runtime/client-patched/res/uiRes/uiLogin.pyc': dict(bytes=49365, sha256='9c43a7c7240f0222624cabf93de60b204d2024fdbc6c651193bedbeb4f1fc361'),
}
FORMAL_REVISION_OPERATION_UNLIMITED = 'operation-unlimited-20261116'
FORMAL_UNLIMITED_BASELINE_SHA = 'fc3491f7ff9bda92e38c7b0b81ba8f575c0107b95f07d9707c548eac5698e296'
FORMAL_131_OPERATION_UNLIMITED = {
    **FORMAL_131_RENDER_PRIORITY_HD_WORKER,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3104768, sha256='2a8964dd5928bdfd2f5f63580099f29ddb07d258a810e3efdf31efca0ffa7618'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='50d60ae7dc830b79b8b1de9a0b01ccaca523b3e7c873dd374d55a4837678ad49'),
    'runtime/client-patched/res/uiRes/uiLogin.pyc': dict(bytes=51466, sha256='0fc98cf9b87d36cca8dc7658cce4ad05ed67d1209a6c7316eb9a0cb9cdeb25b7'),
    'runtime/client-patched/config/GameCFG.ini': dict(bytes=2734, sha256='76c23625f6ddd633156f28222c91f9d93c88aaa0bb9e42d9fdd9b1525d106404'),
}
FORMAL_REVISION_OPERATION_SMOOTH = 'operation-smooth-20261116'
FORMAL_131_OPERATION_SMOOTH = {
    **FORMAL_131_OPERATION_UNLIMITED,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3106304, sha256='6110973fe4a45e86e94f1ceb962aa3e78f3e231adb12eac7fc8084c20b890bfc'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='544d48f563cdf44a8a0dbd57693a171ca97ee8e79ef371a7ec5e12e91bb1f4a4'),
    'runtime/client-patched/res/uiRes/uiLogin.pyc': dict(bytes=51450, sha256='316760bc006b4e2836d3407ab035d76128585e2e9792b311f9caf41b34c4f132'),
}
FORMAL_REVISION_OPERATION_REFRESH = 'operation-smooth-display-refresh-20261116'
FORMAL_131_OPERATION_REFRESH = {
    **FORMAL_131_OPERATION_SMOOTH,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3109888, sha256='9ec98270111abe4ca2297080915b53d7fbb78b3330e99acf0195e432a5265af7'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='50c5d4a1de26e317b9f4a587ab0ae895050dbbf34b587b261ef5e4bae389a2ff'),
    'runtime/client-patched/res/uiRes/uiLogin.pyc': dict(bytes=51715, sha256='5cf9019efd75f9a6faf7a0e06e9ea2156cdb27495d7dfaea5537ec8dec4467cb'),
    'runtime/client-patched/object/ui/login/qqt_panel_hd.bgra': dict(bytes=7680016, sha256='3047012fe3aa9257b276559cc803dd196f637944ebb27e2bd7e5d447b10c337d'),
}
FORMAL_REVISION_PRACTICE_PSEUDO_TIMING = 'practice-pseudo-timing-20261116'
FORMAL_131_PRACTICE_PSEUDO_TIMING = {
    **FORMAL_131_OPERATION_REFRESH,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3111936, sha256='a19acb63301245fc09067567d2136b3e603943bb761ff05ead54559fb3cee026'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='4ec1c050951ae1053b85f0b69d4c27275143284d38cfd72f58553e158aa4aca1'),
    'runtime/client-patched/res/uiRes/uiMain.pyc': dict(bytes=780888, sha256='fec547c98918f56e1e66836951c7ae792377d49f298ff23f6b8c2b4af6d381e8'),
}
FORMAL_REVISION_NPC_PEER_SPEED = 'npc-peer-speed-host-table-20261116'
FORMAL_131_NPC_PEER_SPEED = {
    **FORMAL_131_PRACTICE_PSEUDO_TIMING,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3112960, sha256='f1a10afbb11b4f7e7550b96af2f98d13609b7c3bd4cdf16c52874ffce7508433'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18301952, sha256='3a177d7220e1419a045ac1ff6b83f966f42b370f5b5b736e73e30235ba5f67cf'),
    # Retain the installed 800x600 title-bar button and its paired module catalog.
    'runtime/client-patched/d3d8.dll': dict(bytes=1773056, sha256='5101232aaec9dcb908e87eef07b7087bad72b4d68ecdb04d685a806fff712d54'),
}
FORMAL_REVISION_INSPECTION_REPORT = 'inspection-report-20261117'
FORMAL_131_INSPECTION_REPORT = {
    **FORMAL_131_NPC_PEER_SPEED,
    # Diagnostic transport only; native, UI and all existing gameplay leaves are fixed.
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18425856, sha256='3229111d762f6a1c32a4b97b898307ac544ee9fd6593306b9c62287032117665'),
}
FORMAL_REVISION_AUX_HIT_POSITION = 'adventure-aux-hit-position-20261117'
FORMAL_131_AUX_HIT_POSITION = {
    **FORMAL_131_INSPECTION_REPORT,
    'runtime/client-patched/qqtfeatures.pyd': dict(bytes=3118080, sha256='51c202ffefd7694795cc3b95eac22b549ac0e49fec1080dc75d7a6c8dcea9972'),
    'runtime/bin/qqt-launcher-core.exe': dict(bytes=18425856, sha256='5f19d74311fcb3aa174b9669701ac9b477109efeb663b28b885ff368b3313c65'),
}
FORMAL_MODE_OPERATION_REVISIONS = (FORMAL_REVISION_OPERATION_UNLIMITED, FORMAL_REVISION_OPERATION_SMOOTH,
                                 FORMAL_REVISION_OPERATION_REFRESH, FORMAL_REVISION_PRACTICE_PSEUDO_TIMING,
                                 FORMAL_REVISION_NPC_PEER_SPEED, FORMAL_REVISION_INSPECTION_REPORT,
                                 FORMAL_REVISION_AUX_HIT_POSITION)
FORMAL_OPERATION_REVISIONS = (FORMAL_REVISION_OPERATION_1024, FORMAL_REVISION_OPERATION_LIVE_HUD,
                              FORMAL_REVISION_OPERATION_NO_BUFFER,
                              FORMAL_REVISION_OPERATION_PEER_PHASE_PRACTICE32,
                              FORMAL_REVISION_INPUT_STABILITY_SMALL_SCREEN,
                              FORMAL_REVISION_RENDER_PRIORITY_HD_WORKER)


def formal_pins(config):
    revision = config.get('formal_revision')
    revisions = {FORMAL_REVISION_NOPATH_V2: FORMAL_131_NOPATH_V2,
                 FORMAL_REVISION_OPERATION_1024: FORMAL_131_OPERATION_1024,
                 FORMAL_REVISION_OPERATION_LIVE_HUD: FORMAL_131_OPERATION_LIVE_HUD,
                 FORMAL_REVISION_OPERATION_NO_BUFFER: FORMAL_131_OPERATION_NO_BUFFER,
                 FORMAL_REVISION_OPERATION_PEER_PHASE_PRACTICE32: FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32,
                 FORMAL_REVISION_INPUT_STABILITY_SMALL_SCREEN: FORMAL_131_INPUT_STABILITY_SMALL_SCREEN,
                 FORMAL_REVISION_RENDER_PRIORITY_HD_WORKER: FORMAL_131_RENDER_PRIORITY_HD_WORKER,
                 FORMAL_REVISION_OPERATION_UNLIMITED: FORMAL_131_OPERATION_UNLIMITED,
                 FORMAL_REVISION_OPERATION_SMOOTH: FORMAL_131_OPERATION_SMOOTH,
                 FORMAL_REVISION_OPERATION_REFRESH: FORMAL_131_OPERATION_REFRESH,
                 FORMAL_REVISION_PRACTICE_PSEUDO_TIMING: FORMAL_131_PRACTICE_PSEUDO_TIMING,
                 FORMAL_REVISION_NPC_PEER_SPEED: FORMAL_131_NPC_PEER_SPEED,
                 FORMAL_REVISION_INSPECTION_REPORT: FORMAL_131_INSPECTION_REPORT,
                 FORMAL_REVISION_AUX_HIT_POSITION: FORMAL_131_AUX_HIT_POSITION}
    if revision is not None and (not isinstance(revision, str) or revision not in revisions):
        raise ValueError('Unknown formal_revision: ' + repr(revision))
    version = config.get('release_version')
    if version is None:
        if (revision is not None or config.get('launcher_compatibility') is not None or
                config.get('client_build') is not None or
                re.search(r'(?<![\d.])1\.31(?![\d.])', config.get('output_filename', ''))):
            raise ValueError('A 1.31 release claim requires its complete paired version contract')
        return FORMAL_NATIVE
    if (version != '1.31.0.0' or config.get('launcher_compatibility') != 10 or
            config.get('client_build') != 3):
        raise ValueError('Unknown or inconsistent formal release version')
    return FORMAL_131 if revision is None else revisions[revision]


def overlay_names(config):
    return set(formal_pins(config)) if config.get('installation_channel') == 'formal' else NATIVE
STARTUP_INSTALL = ('Source: "{#StageDir}\\runtime\\client-patched\\QQTLiveUpdateLogFile.log"; '
                   'DestDir: "{app}\\runtime\\client-patched"; Flags: onlyifdoesntexist uninsneveruninstall')
FLAGS = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS


def profile(config):
    channel = config.get('installation_channel', 'peer-trial')
    portable = config.get('include_portable_diagnostics', True)
    identity = config['installer_app_id']
    if not isinstance(identity, str) or not re.fullmatch(r'\{\{[0-9A-F-]{36}\}', identity):
        raise ValueError('Expected a fixed installer AppId')
    if channel == 'formal':
        if portable is not False or identity != FORMAL_APP_ID:
            raise ValueError('Formal requires explicit diagnostics=False and the original formal AppId')
        expected_baseline = (FORMAL_UNLIMITED_BASELINE_SHA if
                             config.get('formal_revision') in FORMAL_MODE_OPERATION_REVISIONS else
                             FORMAL_BASELINE_SHA)
        if config.get('baseline_manifest_sha256') != expected_baseline:
            raise ValueError('Formal requires the selected frozen full-resource baseline')
        overlays = manifest(config.get('overlays', []))
        pins = formal_pins(config)
        if (set(overlays) != set(pins) or any(
                any(overlays[name].get(key) != value for key, value in pin.items())
                for name, pin in pins.items())):
            raise ValueError('Formal requires the selected frozen release component set')
    elif channel == 'peer-trial':
        if portable is not True or identity == FORMAL_APP_ID:
            raise ValueError('Peer trial requires portable diagnostics and a distinct AppId')
        if config.get('formal_revision') is not None:
            raise ValueError('Peer trial cannot select a formal release revision')
    else:
        raise ValueError('Unknown installation_channel')
    return dict(installation_channel=channel, include_portable_diagnostics=portable,
                installer_app_id=identity)


def payload_profile(rows, config):
    selected = profile(config)
    actual = manifest(rows)
    paths = set(actual)
    helper = SUPPORT + 'qqt-scene-diagnostics.exe'
    if selected['include_portable_diagnostics']:
        if helper not in paths:
            raise ValueError('Peer trial must include the reviewed portable helper')
    elif any(name.lower().startswith(SUPPORT) for name in paths):
        raise ValueError('Formal payload must not contain portable diagnostics')
    elif any(name not in actual or any(actual[name].get(key) != value
            for key, value in pin.items()) for name, pin in formal_pins(config).items()):
        raise ValueError('Formal payload native pair differs from the selected frozen component pins')


def installer_text(text, config):
    selected = profile(config)
    for required in (FORMAL_NAME, FORMAL_FOLDER, '[Code]', '[Icons]', STARTUP_INSTALL):
        if text.count(required) != 1:
            raise ValueError('Unexpected installer identity/startup structure: ' + required)
    # The state file has its own preserve-existing entry; the wildcard must
    # exclude it or an upgrade would overwrite player runtime state.
    wildcard = [line for line in text.splitlines() if line.startswith('Source: "{#StageDir}\\*";')]
    excluded = re.search(r'\bExcludes:\s*"([^"]*)"', wildcard[0]) if len(wildcard)==1 else None
    if (not excluded or STARTUP.replace('/', '\\') not in excluded.group(1).split(',')
            or '[Run]' in text or 'scene-diagnostics' in text):
        raise ValueError('Unexpected installer launch/startup/diagnostics structure')
    if not selected['include_portable_diagnostics']:
        if config.get('formal_revision') in FORMAL_MODE_OPERATION_REVISIONS:
            before = "((Section = 'options') and (CompareText(Key, 'limitfps') = 0))"
            after = ("((Section = 'options') and (CompareText(Key, 'limitfps') = 0) and\n"
                     "                    (GetIniString(Section, Key, '', Target) <> '64') and\n"
                     "                    (GetIniString(Section, Key, '', Target) <> '128') and\n"
                     "                    (GetIniString(Section, Key, '', Target) <> '256'))")
            if text.count(before) != 1:
                raise ValueError('Unexpected display-cap migration structure')
            text = text.replace(before, after, 1)
            before = "  Lines := TStringList.Create;"
            after = ("  { New operation settings preserve explicit player selections. }\n"
                     "  if GetIniString('Timing', 'localOperationMode', '', Target) = '' then begin\n"
                     "    if GetIniString('Timing', 'localOperationHz', '1024', Target) = '0' then\n"
                     "      Value := '0'\n"
                     "    else\n"
                     "      Value := '2';\n"
                     "    if not SetIniString('Timing', 'localOperationMode', Value, Target) then\n"
                     "      RaiseException('无法保存操作档位，请检查安装目录是否可写。');\n"
                     "  end;\n"
                     "  if GetIniString('Timing', 'localOperationPolicy', '', Target) = '' then\n"
                     "    if not SetIniString('Timing', 'localOperationPolicy', '0', Target) then\n"
                     "      RaiseException('无法保存操作方案，请检查安装目录是否可写。');\n"
                     "  Lines := TStringList.Create;")
            if text.count(before) != 1:
                raise ValueError('Unexpected configuration merge structure')
            return text.replace(before, after, 1)
        if config.get('formal_revision') in FORMAL_OPERATION_REVISIONS:
            # Existing players receive the new default only when the option
            # is absent/empty; an explicit saved 0 remains disabled.
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            after = ("((CompareText(Key, 'highResolutionClock') = 0) or\n"
                     "                     ((CompareText(Key, 'localOperationHz') = 0) and\n"
                     "                      (GetIniString(Section, Key, '', Target) = ''))));")
            if text.count(before) != 1:
                raise ValueError('Unexpected operation-default migration structure')
            text = text.replace(before, after, 1)
        return text
    text = text.replace(FORMAL_NAME, '#define ReleaseAppName "堂屿旧梦辅机测试客户端"')
    text = text.replace(FORMAL_FOLDER, '#define InstallFolder "QQTang-Peer-Test"')
    icons = ('Name: "{app}\\开始卡顿检测"; Filename: "{app}\\support\\scene-diagnostics\\qqt-scene-diagnostics.exe"; WorkingDir: "{app}"\n'
             'Name: "{app}\\停止卡顿检测"; Filename: "{app}\\support\\scene-diagnostics\\qqt-scene-diagnostics.exe"; Parameters: "--stop"; WorkingDir: "{app}"\n'
             'Name: "{group}\\开始卡顿检测"; Filename: "{app}\\support\\scene-diagnostics\\qqt-scene-diagnostics.exe"; WorkingDir: "{app}"\n'
             'Name: "{group}\\停止卡顿检测"; Filename: "{app}\\support\\scene-diagnostics\\qqt-scene-diagnostics.exe"; Parameters: "--stop"; WorkingDir: "{app}"\n\n')
    return text.replace('[Code]', icons + '[Code]')


def verify_template(config):
    root, base = Path(config['output_root']), Path(config['baseline_root'])
    original = base / 'scripts' / config['template_name']
    if sha(original) != config['template_sha256']:
        raise ValueError('Reviewed installer template changed')
    expected = installer_text(original.read_text('utf-8-sig'), config)
    if (root / 'scripts' / config['template_name']).read_text('utf-8-sig') != expected:
        raise ValueError('Staged installer template differs from the selected frozen profile')


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def read(path):
    return json.loads(path.read_text('utf-8-sig'))


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def leaf(root, relative):
    name = PurePosixPath(relative)
    if (name.is_absolute() or ':' in relative or '\\' in relative or
            '..' in name.parts or str(name) != relative):
        raise ValueError('Unsafe manifest path: ' + relative)
    path = root.joinpath(*name.parts)
    if not path.resolve().is_relative_to(root.resolve()):
        raise ValueError('Manifest path escapes root')
    return path


def check(path, row):
    if path.stat().st_size != row['bytes'] or sha(path) != row['sha256']:
        raise ValueError('Frozen input changed: ' + str(path))


def copied(source, target, row):
    check(source, row)
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(source, target)
    check(target, row)


def manifest(rows):
    result = {row['path']: row for row in rows}
    if len(result) != len(rows):
        raise ValueError('Duplicate manifest leaves')
    return result


def hygiene(rows):
    paths = set(manifest(rows))
    for p in paths:
        low = p.lower()
        if (low.endswith(('.bak', '.sqlite', '.db', '.mp4', '.rdp')) or
                ('/profile/' in low and low != 'runtime/client-patched/profile/10000.tpf') or
                low.endswith('logininfo.ini') or 'qqt-module-check' in low or
                (low.endswith(('.log', '.jsonl')) and p != STARTUP) or
                '/captures/' in low or low.startswith(('account/', 'practice-videos/'))):
            raise ValueError('Private or runtime file in payload: ' + p)
    row = manifest(rows)[STARTUP]
    if row['sha256'] != STARTUP_SHA or row['bytes'] != 41:
        raise ValueError('Required sanitized startup state missing')


def strict(root, config, label):
    checker = Path(config['checker']['path'])
    check(checker, config['checker'])
    result = subprocess.run([str(checker), '--client-root', str(root / 'runtime/client-patched')],
                            capture_output=True, timeout=240, creationflags=FLAGS)
    report = read_result(result)
    write(Path(config['output_root']) / ('receipts/' + label + '-policy.json'), report)
    if result.returncode or not report.get('allowed') or report.get('sample_execution'):
        raise ValueError('Strict module policy rejected payload')
    return report


def read_result(result):
    return json.loads(result.stdout.decode('utf-8-sig'))


def preserved(root, config):
    if (root / STARTUP).read_bytes() != STARTUP_BYTES:
        raise ValueError('Startup bytes changed')
    game = (root / 'runtime/client-patched/config/GameCFG.ini').read_bytes()
    if game.count(b'limitfps=256') != 1 or b'highResolutionClock=1' not in game:
        raise ValueError('Reviewed timing defaults changed')
    if (config.get('formal_revision') in FORMAL_OPERATION_REVISIONS and
            game.count(b'localOperationHz=1024') != 1):
        raise ValueError('Reviewed 1024 operation default changed')
    if config.get('formal_revision') in FORMAL_MODE_OPERATION_REVISIONS:
        if (game.count(b'localOperationMode=2') != 1 or game.count(b'localOperationPolicy=0') != 1 or
                game.count(b'localOperationHz=1024') != 1):
            raise ValueError('Reviewed three-mode operation defaults changed')
    network = read(root / 'configs/network.json')
    if (network.get('mode') != 'remote-host' or network.get('server_ip') != config['server_ip'] or
            network.get('client_server_ip') != config['server_ip'] or network.get('gm_remote')):
        raise ValueError('Formal network configuration changed')


def prepare(config):
    selected = profile(config)
    root = Path(config['output_root'])
    stage = root / 'stage'
    if stage.exists():
        raise ValueError('Never overwrite an existing stage')
    base = Path(config['baseline_root'])
    baseline_manifest = base / 'receipts/stage-leaves.json'
    if sha(baseline_manifest) != config['baseline_manifest_sha256']:
        raise ValueError('Frozen full-client manifest changed')
    rows = read(baseline_manifest)
    expected = manifest(rows)
    hygiene(rows)
    overlays = manifest(config['overlays'])
    if set(overlays) != overlay_names(config):
        raise ValueError('Only the reviewed release components may replace baseline leaves')
    helper_rows = []
    if selected['include_portable_diagnostics']:
        bundle = Path(config['bundle_root'])
        bundle_list = Path(config['bundle_manifest'])
        if sha(bundle_list) != config['bundle_manifest_sha256']:
            raise ValueError('Portable diagnostics manifest changed')
        helper_rows = read(bundle_list)
        manifest(helper_rows)
    stage.mkdir(parents=True)
    for name, row in expected.items():
        if name in overlays:
            new = overlays[name]
            copied(Path(new['source']), leaf(stage, name), new)
            expected[name] = {k: new[k] for k in ('path', 'bytes', 'sha256')}
        else:
            copied(leaf(base / 'stage', name), leaf(stage, name), row)
    if selected['include_portable_diagnostics']:
        if not (bundle / 'qqt-scene-diagnostics.exe').is_file():
            raise ValueError('Missing self-contained diagnostics executable')
        actual_bundle = {p.relative_to(bundle).as_posix() for p in bundle.rglob('*') if p.is_file()}
        if actual_bundle != set(manifest(helper_rows)):
            raise ValueError('Portable diagnostics has unreviewed/missing leaves')
        for row in helper_rows:
            name = SUPPORT + row['path']
            copied(leaf(bundle, row['path']), leaf(stage, name), row)
            expected[name] = dict(row, path=name)
    rows = sorted(expected.values(), key=lambda row: row['path'])
    payload_profile(rows, config)
    hygiene(rows)
    preserved(stage, config)
    policy = strict(stage, config, 'stage')
    scripts = root / 'scripts'
    scripts.mkdir()
    for source in (base / 'scripts').iterdir():
        if source.is_file():
            shutil.copy2(source, scripts / source.name)
    shutil.copytree(base / 'build-assets', root / 'build-assets')
    template = scripts / config['template_name']
    if sha(template) != config['template_sha256']:
        raise ValueError('Reviewed installer template changed')
    template.write_text(installer_text(template.read_text('utf-8-sig'), config), encoding='utf-8-sig')
    write(root / 'receipts/stage-leaves.json', rows)
    write(root / 'receipts/stage.json', dict(
        status='PASS', files=len(rows), bytes=sum(row['bytes'] for row in rows),
        baseline_manifest_sha256=config['baseline_manifest_sha256'], **selected,
        replacements=sorted(overlay_names(config)), portable_diagnostics_files=len(helper_rows),
        strict_policy=policy, formal_protocol=config.get('launcher_compatibility', 8), default_fps=256,
        game_started=False, local_formal_changed=False, cloud_changed=False,
        gameplay_tested=False,
        gameplay_acceptance='not_run_user_selected_formal_frozen' if selected['installation_channel']=='formal' else 'pending_player_test'))
    print(json.dumps(dict(status='STAGE_PASS', files=len(rows), policy_modules=policy['modules'])), flush=True)


def verify_tree(tree, config):
    profile(config)
    root = Path(config['output_root'])
    rows = read(root / 'receipts/stage-leaves.json')
    expected = manifest(rows)
    actual = {p.relative_to(tree).as_posix() for p in tree.rglob('*') if p.is_file()}
    if actual != set(expected):
        raise ValueError('Missing/unreviewed payload leaves: ' + str((sorted(actual-set(expected))[:5], sorted(set(expected)-actual)[:5])))
    for name, row in expected.items():
        check(leaf(tree, name), row)
    payload_profile(rows, config)
    hygiene(rows)
    preserved(tree, config)
    return len(rows)


def compile_installer(config):
    selected = profile(config)
    root = Path(config['output_root'])
    verify_tree(root / 'stage', config)
    verify_template(config)
    base_args = Path(config['baseline_root']) / 'build/compiler-args.json'
    if sha(base_args) != config['compiler_args_sha256']:
        raise ValueError('Reviewed compiler arguments changed')
    args = read(base_args)
    if config.get('formal_revision') in FORMAL_MODE_OPERATION_REVISIONS:
        compiler = config['compiler']
        check(Path(compiler['path']), compiler)
        args[0] = compiler['path']
        app_id = '/DInstallerAppId=' + selected['installer_app_id']
        if args.count(app_id) != 1:
            raise ValueError('Expected the existing formal installation identity')
        args.remove(app_id)
    if any(value.startswith('/DInstallerAppId=') or
           (value.startswith('/DLocalOnly=') and value!='/DLocalOnly=0') for value in args):
        raise ValueError('Baseline compiler arguments override the selected installation identity')
    replacements = {'StageDir': str(root / 'stage'), 'ArtifactDir': str(root / 'artifacts'),
                    'ChineseMessages': str(root / 'scripts/ChineseSimplified.isl'),
                    'OutputBaseFilename': config['output_filename']}
    if config.get('release_version'):
        replacements.update(AppVersion=config['release_version'], AppDisplayVersion='1.31')
    for i, value in enumerate(args):
        for key, replacement in replacements.items():
            if value.startswith('/D' + key + '='):
                args[i] = '/D' + key + '=' + replacement
    args[-1] = str(root / 'scripts' / config['template_name'])
    args.insert(-1, '/DInstallerAppId=' + selected['installer_app_id'])
    artifact = root / 'artifacts' / (config['output_filename'] + '.exe')
    if artifact.exists():
        raise ValueError('Never overwrite an installer artifact')
    (root / 'build').mkdir(exist_ok=True)
    write(root / 'build/compiler-args.json', args)
    begin = time.monotonic()
    with (root / 'build/iscc.log').open('wb') as log:
        result = subprocess.run(args, stdout=log, stderr=subprocess.STDOUT, timeout=3600, creationflags=FLAGS)
    receipt = dict(exit_code=result.returncode, output=str(artifact),
                   seconds=round(time.monotonic()-begin, 3),
                   bytes=artifact.stat().st_size if artifact.is_file() else 0,
                   sha256=sha(artifact) if artifact.is_file() else None)
    write(root / 'receipts/compiler.json', receipt)
    if result.returncode or not artifact.is_file():
        raise ValueError('Inno compile failed; retained build/iscc.log')
    print(json.dumps(dict(status='COMPILE_PASS', **receipt)), flush=True)


def verify_installer(config):
    selected = profile(config)
    root = Path(config['output_root'])
    verify_template(config)
    compiler = read(root / 'receipts/compiler.json')
    artifact = Path(compiler['output'])
    check(artifact, compiler)
    target = root / 'unpacked'
    if target.exists():
        raise ValueError('Never overwrite an extracted installer')
    target.mkdir()
    args = [config['innounp'], '-x', '-b', '-o', '-h', '-d' + str(target), str(artifact)]
    with (root / 'receipts/innounp.log').open('wb') as log:
        result = subprocess.run(args, stdout=log, stderr=subprocess.STDOUT, timeout=3600, creationflags=FLAGS)
    if result.returncode:
        raise ValueError('Pure installer unpack failed')
    app = target / '{app}'
    count = verify_tree(app, config)
    policy = strict(app, config, 'unpacked')
    portable, test_exit = None, None
    if selected['include_portable_diagnostics']:
        executable = app / SUPPORT / 'qqt-scene-diagnostics.exe'
        with (root / 'receipts/portable-self-test.log').open('wb') as log:
            test = subprocess.run([str(executable), '--self-test'], cwd=app, stdout=log,
                                  stderr=subprocess.STDOUT, timeout=120, creationflags=FLAGS)
        test_exit = test.returncode
        if test_exit:
            raise ValueError('Extracted portable helper self-test failed')
        portable = read(app / SUPPORT / 'captures/player-self-test.json')
    # Self-test writes only its private support/captures evidence after the
    # archive itself was fully compared; it never opens or launches the game.
    receipt = dict(status='PURE_UNPACK_PASS', installer_sha256=compiler['sha256'], **selected,
                   payload_files_checked=count, file_hash_mismatches=[], strict_policy=policy,
                   portable_self_test=portable, installer_executed=False, game_started=False,
                   registry_modified=False, gameplay_tested=False,
                   gameplay_acceptance='not_run_user_selected_formal_frozen' if selected['installation_channel']=='formal' else 'pending_player_test',
                   limitations=['Archive extraction and strict payload verification only; '
                                'installer shortcuts and multiplayer gameplay were not run.' +
                                (' Portable helper self-test also passed.' if portable is not None else ' Portable diagnostics are not included.')])
    write(root / 'receipts/install-verification.json', receipt)
    print(json.dumps(dict(status='PURE_UNPACK_PASS', files=count, modules=policy['modules'],
                          portable_self_test_exit=test_exit)), flush=True)


def self_test():
    """Small owned fixtures: no compiler, helper, installer, or game is run."""
    import contextlib
    import io
    import tempfile
    import unittest
    from unittest.mock import patch

    class Profiles(unittest.TestCase):
        def setUp(self):
            temporary = tempfile.TemporaryDirectory(prefix='qqt-package-profile-')
            self.addCleanup(temporary.cleanup)
            self.root = Path(temporary.name) / '中文 路径'
            self.base, self.output = self.root / 'baseline', self.root / 'output'
            contents = {
                STARTUP: STARTUP_BYTES,
                'runtime/client-patched/config/GameCFG.ini': b'limitfps=256\r\nhighResolutionClock=1\r\n',
                'configs/network.json': json.dumps(dict(mode='remote-host', server_ip='192.0.2.1',
                    client_server_ip='192.0.2.1', gm_remote=False)).encode(),
                'resources/unchanged.bin': b'frozen resource',
                **{name: b'old native' for name in NATIVE},
            }
            self.rows = []
            for name, data in contents.items():
                path = leaf(self.base / 'stage', name)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(data)
                self.rows.append(dict(path=name, bytes=len(data), sha256=sha(path)))
            base_list = self.base / 'receipts/stage-leaves.json'
            write(base_list, self.rows)
            scripts = self.base / 'scripts'
            scripts.mkdir()
            self.text = (FORMAL_NAME + '\n' + FORMAL_FOLDER + '\n' +
                'Source: "{#StageDir}\\*"; DestDir: "{app}"; Excludes: "runtime\\client-patched\\QQTLiveUpdateLogFile.log"\n' +
                STARTUP_INSTALL + '\n[Icons]\nName: "{group}\\game"\n[Code]\n')
            template = scripts / 'owned.iss'
            template.write_text(self.text, encoding='utf-8-sig')
            (self.base / 'build-assets').mkdir()
            (self.base / 'build-assets/license.txt').write_text('owned fixture', encoding='utf-8')
            write(self.base / 'build/compiler-args.json', ['owned-iscc', '/DStageDir=old',
                '/DArtifactDir=old', '/DChineseMessages=old', '/DOutputBaseFilename=old', 'old.iss'])
            overlays = []
            for i, name in enumerate(sorted(NATIVE)):
                source = self.root / ('input-' + str(i))
                source.write_bytes(b'new paired native ' + bytes([i]))
                overlays.append(dict(path=name, source=str(source), bytes=source.stat().st_size, sha256=sha(source)))
            self.config = dict(installation_channel='formal', include_portable_diagnostics=False,
                installer_app_id=FORMAL_APP_ID, output_root=str(self.output), baseline_root=str(self.base),
                baseline_manifest_sha256=sha(base_list), overlays=overlays,
                server_ip='192.0.2.1', template_name='owned.iss', template_sha256=sha(template),
                compiler_args_sha256=sha(self.base / 'build/compiler-args.json'),
                output_filename='owned', innounp='owned-innounp')
            # Tiny fixture contents replace pins only inside this test process.
            pins = {row['path']: {key: row[key] for key in ('bytes', 'sha256')} for row in overlays}
            guard = patch.dict(globals(), FORMAL_BASELINE_SHA=self.config['baseline_manifest_sha256'], FORMAL_NATIVE=pins)
            guard.start()
            self.addCleanup(guard.stop)

        def trial(self):
            config = dict(self.config, installer_app_id='{{3F814178-EC09-4F92-AC21-B892FC99CA4E}')
            config.pop('installation_channel')
            config.pop('include_portable_diagnostics')
            bundle = self.root / 'bundle'
            bundle.mkdir()
            helper = bundle / 'qqt-scene-diagnostics.exe'
            helper.write_bytes(b'owned helper, never executed')
            listing = self.root / 'bundle-manifest.json'
            write(listing, [dict(path=helper.name, bytes=helper.stat().st_size, sha256=sha(helper))])
            config.update(bundle_root=str(bundle), bundle_manifest=str(listing), bundle_manifest_sha256=sha(listing))
            return config

        def test_explicit_channels_reject_invalid_combinations(self):
            self.assertEqual(profile(self.config)['installation_channel'], 'formal')
            for changes in ({'include_portable_diagnostics': True}, {'include_portable_diagnostics': 0},
                            {'installer_app_id': '{{3F814178-EC09-4F92-AC21-B892FC99CA4E}'},
                            {'installation_channel': 'typo'}, {'baseline_manifest_sha256': '0'*64}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    profile(dict(self.config, **changes))
            absent = dict(self.config)
            absent.pop('include_portable_diagnostics')
            with self.assertRaises(ValueError):
                profile(absent)
            trial = self.trial()
            self.assertTrue(profile(trial)['include_portable_diagnostics'])
            for changes in ({'include_portable_diagnostics': False}, {'installer_app_id': FORMAL_APP_ID}):
                with self.assertRaises(ValueError):
                    profile(dict(trial, **changes))

        def test_formal_cannot_relabel_another_native_pair(self):
            changed = dict(self.config, overlays=[dict(row) for row in self.config['overlays']])
            changed['overlays'][0]['sha256'] = '0' * 64
            with self.assertRaisesRegex(ValueError, 'selected frozen release'):
                profile(changed)
            for rows in (self.config['overlays'] * 2,
                         self.config['overlays'] + [dict(path='extra.bin', bytes=1, sha256='0'*64)]):
                with self.assertRaises(ValueError):
                    profile(dict(self.config, overlays=rows))

        def test_formal_rejects_native_drift_even_if_manifest_is_regenerated(self):
            rows = [dict(row) for row in self.rows if row['path'] not in NATIVE]
            rows.extend({key: row[key] for key in ('path', 'bytes', 'sha256')}
                        for row in self.config['overlays'])
            payload_profile(rows, self.config)
            for name in NATIVE:
                changed = [dict(row, sha256='0'*64) if row['path']==name else row for row in rows]
                missing = [row for row in rows if row['path'] != name]
                for drift in (changed, missing):
                    with self.subTest(native=name), self.assertRaisesRegex(ValueError, 'Formal payload native pair'):
                        payload_profile(drift, self.config)

        def test_names_and_icons_are_channel_specific(self):
            self.assertEqual(installer_text(self.text, self.config), self.text)
            trial = installer_text(self.text, self.trial())
            self.assertIn('QQTang-Peer-Test', trial)
            self.assertEqual(trial.count('Filename: "{app}\\support\\scene-diagnostics\\qqt-scene-diagnostics.exe"'), 4)
            self.assertIn(STARTUP_INSTALL, trial)

        def test_startup_install_entry_and_wildcard_exclusion_are_required(self):
            for text in (self.text.replace(STARTUP_INSTALL, ''), self.text + STARTUP_INSTALL,
                         self.text.replace('onlyifdoesntexist', 'ignoreversion'),
                         self.text.replace('Excludes:', 'Missing:')):
                with self.subTest(text=text[-100:]), self.assertRaises(ValueError):
                    installer_text(text, self.config)

        def test_required_41_byte_sanitized_state_cannot_be_removed(self):
            hygiene(self.rows)
            for rows in ([row for row in self.rows if row['path'] != STARTUP],
                         [dict(row, bytes=40) if row['path'] == STARTUP else row for row in self.rows]):
                with self.assertRaises((ValueError, KeyError)):
                    hygiene(rows)

        def test_formal_rejects_diagnostics_leaves(self):
            with self.assertRaises(ValueError):
                payload_profile(self.rows + [dict(path=SUPPORT+'qqt-scene-diagnostics.exe')], self.config)
            with self.assertRaises(ValueError):
                payload_profile(self.rows, self.trial())

        def run_pipeline(self, config):
            calls, policies = [], []
            def fake_run(args, **kwargs):
                calls.append(args)
                if args[0] == 'owned-iscc':
                    artifact = self.output / 'artifacts/owned.exe'
                    artifact.parent.mkdir()
                    artifact.write_bytes(b'owned archive placeholder')
                elif args[0] == 'owned-innounp':
                    shutil.copytree(self.output / 'stage', self.output / 'unpacked/{app}')
                elif args[1:] == ['--self-test']:
                    write(Path(kwargs['cwd']) / SUPPORT / 'captures/player-self-test.json', dict(status='self_test_pass'))
                else:
                    raise AssertionError('Unexpected external command')
                return subprocess.CompletedProcess(args, 0)
            def fake_strict(tree, config, label):
                policies.append(label)
                return dict(allowed=True, modules=45, sample_execution=False)
            with patch.dict(globals(), strict=fake_strict), patch.object(subprocess, 'run', side_effect=fake_run), contextlib.redirect_stdout(io.StringIO()):
                prepare(config)
                compile_installer(config)
                verify_installer(config)
            self.assertEqual(policies, ['stage', 'unpacked'])
            self.assertEqual((self.output / 'stage' / STARTUP).read_bytes(), STARTUP_BYTES)
            self.assertEqual((self.output / 'stage/resources/unchanged.bin').read_bytes(), b'frozen resource')
            return calls, read(self.output / 'receipts/install-verification.json')

        def test_formal_pipeline_never_reads_or_runs_helper(self):
            calls, receipt = self.run_pipeline(self.config)  # no bundle keys exist
            self.assertEqual(len(calls), 2)  # owned compiler + unpack, no helper
            self.assertIn('/DInstallerAppId=' + FORMAL_APP_ID, calls[0])
            self.assertIsNone(receipt['portable_self_test'])
            self.assertFalse(receipt['gameplay_tested'])
            self.assertFalse(receipt['installer_executed'])
            self.assertFalse((self.output / 'stage/support/scene-diagnostics').exists())

        def test_default_trial_keeps_helper_and_distinct_identity(self):
            config = self.trial()
            calls, receipt = self.run_pipeline(config)
            self.assertEqual(len(calls), 3)
            self.assertEqual(calls[-1][1:], ['--self-test'])
            self.assertIn('/DInstallerAppId=' + config['installer_app_id'], calls[0])
            self.assertEqual(receipt['portable_self_test']['status'], 'self_test_pass')

        def test_prepare_then_template_tamper_is_rejected_before_compile(self):
            with patch.dict(globals(), strict=lambda *args: dict(modules=45)), contextlib.redirect_stdout(io.StringIO()):
                prepare(self.config)
            target = self.output / 'scripts/owned.iss'
            target.write_text(target.read_text('utf-8-sig').replace(STARTUP_INSTALL, ''), encoding='utf-8-sig')
            with patch.object(subprocess, 'run') as run, self.assertRaisesRegex(ValueError, 'template differs'):
                compile_installer(self.config)
            run.assert_not_called()

    class FormalRevisions(unittest.TestCase):
        """Profile-only registration checks using the real frozen pins.

        Pin rows go straight to the validators; no stage, EXE, compiler,
        installer or game is created or run.
        """
        CONTRACT = dict(release_version='1.31.0.0', launcher_compatibility=10, client_build=3)
        NOPATH_V2 = {
            'runtime/client-patched/qqtfeatures.pyd': (3051008, '61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819'),
            'runtime/bin/qqt-launcher-core.exe': (18301952, '277012d302314511e6291e24a84d24a5784eb1d3b8f99f4b6bb82ae3672a05a1'),
            'runtime/bin/qqt-login-immediate.exe': (5963264, '02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'),
            'QQTang-Client.exe': (3458048, '618b887506f4f7bffd89a9a346cdb55033b61eca53f6f67345187c303b8b1034'),
        }
        TRIAL_APP_ID = '{{3F814178-EC09-4F92-AC21-B892FC99CA4E}'

        def config(self, revision='nopath-v2-20261114', pins=None, **changes):
            rows = [dict(path=name, bytes=size, sha256=digest)
                    for name, (size, digest) in (pins or self.NOPATH_V2).items()]
            config = dict(self.CONTRACT, installation_channel='formal',
                          include_portable_diagnostics=False, installer_app_id=FORMAL_APP_ID,
                          baseline_manifest_sha256=FORMAL_BASELINE_SHA, overlays=rows,
                          formal_revision=revision)
            config.update(changes)
            return config

        def test_registered_revision_is_exactly_the_four_frozen_pins(self):
            config = self.config()
            chosen = formal_pins(config)
            self.assertEqual({name: (pin['bytes'], pin['sha256']) for name, pin in chosen.items()},
                             self.NOPATH_V2)
            self.assertIsNot(chosen, FORMAL_131)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(overlay_names(config), set(self.NOPATH_V2))
            for name in ('runtime/bin/qqt-login-immediate.exe', 'QQTang-Client.exe'):
                self.assertEqual(chosen[name], FORMAL_131[name])
            # Both pre-existing selections stay byte-identical to their old pins.
            self.assertEqual(FORMAL_131['runtime/client-patched/qqtfeatures.pyd']['sha256'],
                             'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c')
            self.assertEqual(FORMAL_NATIVE['runtime/client-patched/qqtfeatures.pyd']['sha256'],
                             '4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e')

        def test_incomplete_contract_or_unknown_revision_never_falls_back(self):
            for changes in ({'release_version': None}, {'launcher_compatibility': None},
                            {'client_build': None}, {'launcher_compatibility': 9},
                            {'client_build': 2}, {'release_version': '1.30.0.0'}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    formal_pins(self.config(**changes))
            for revision in ('nopath-v2', 'nopath-v3-20261114', '', 0):
                with self.subTest(revision=revision), self.assertRaisesRegex(ValueError, 'Unknown formal_revision'):
                    formal_pins(self.config(revision=revision))
            missing = self.config(revision=None)
            missing.pop('release_version')
            for extra in ({}, {'output_filename': 'QQTang-1.31-client'}):
                with self.subTest(extra=extra), self.assertRaisesRegex(ValueError, 'complete paired version contract'):
                    formal_pins(dict(missing, **extra))

        def test_old_configuration_does_not_select_the_new_revision(self):
            old = self.config(revision=None)
            with self.assertRaisesRegex(ValueError, 'selected frozen release'):
                profile(old)  # existing 1.31 pins must not accept the v2 modules
            legacy = self.config(revision=None, pins={
                name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131.items()})
            self.assertEqual(formal_pins(legacy), FORMAL_131)
            self.assertEqual(profile(legacy)['installation_channel'], 'formal')

        def test_qa_or_old_pyd_and_core_cannot_mix_with_the_new_revision(self):
            for name in ('runtime/client-patched/qqtfeatures.pyd', 'runtime/bin/qqt-launcher-core.exe'):
                for donor in (FORMAL_131, FORMAL_NATIVE):
                    pins = dict(self.NOPATH_V2)
                    pins[name] = (donor[name]['bytes'], donor[name]['sha256'])
                    with self.subTest(name=name, donor=donor[name]['sha256'][:8]), self.assertRaisesRegex(
                            ValueError, 'selected frozen release'):
                        profile(self.config(pins=pins))

        def test_new_revision_payload_cannot_be_swapped_or_truncated(self):
            config = self.config()
            rows = [dict(path=name, bytes=size, sha256=digest)
                    for name, (size, digest) in self.NOPATH_V2.items()]
            payload_profile(rows, config)
            for name in self.NOPATH_V2:
                for drift in ([dict(row, sha256='0'*64) if row['path'] == name else row for row in rows],
                              [dict(row, bytes=row['bytes']-1) if row['path'] == name else row for row in rows],
                              [row for row in rows if row['path'] != name]):
                    with self.subTest(name=name), self.assertRaisesRegex(ValueError, 'Formal payload native pair'):
                        payload_profile(drift, config)
            with self.assertRaisesRegex(ValueError, 'portable diagnostics'):
                payload_profile(rows + [dict(path=SUPPORT + 'qqt-scene-diagnostics.exe',
                                             bytes=1, sha256='0'*64)], config)

        def test_peer_trial_cannot_borrow_the_formal_revision(self):
            trial = self.config(installation_channel='peer-trial',
                                include_portable_diagnostics=True,
                                installer_app_id=self.TRIAL_APP_ID)
            with self.assertRaisesRegex(ValueError, 'formal release revision'):
                profile(trial)
            trial.pop('formal_revision')
            self.assertEqual(profile(trial)['installation_channel'], 'peer-trial')

        def operation_config(self):
            return self.config(revision=FORMAL_REVISION_OPERATION_1024, pins={
                name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_1024.items()})

        def test_operation_revision_requires_all_six_exact_components(self):
            config = self.operation_config()
            self.assertEqual(len(formal_pins(config)), 6)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            payload_profile(config['overlays'], config)
            for row in config['overlays']:
                for modified in ([item for item in config['overlays'] if item['path'] != row['path']],
                                 [dict(item, sha256='0'*64) if item is row else item for item in config['overlays']]):
                    with self.subTest(path=row['path']), self.assertRaises(ValueError):
                        profile(dict(config, overlays=modified))
                    with self.subTest(payload=row['path']), self.assertRaises(ValueError):
                        payload_profile(modified, config)
            for changes in ({'formal_revision': FORMAL_REVISION_NOPATH_V2},
                            {'formal_revision': None}, {'release_version': None},
                            {'launcher_compatibility': 9}, {'client_build': 2},
                            {'formal_revision': []}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    profile(dict(config, **changes))

        def test_operation_template_adds_only_missing_option_migration(self):
            config = self.operation_config()
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+before)
            result = installer_text(text, config)
            self.assertIn("(GetIniString(Section, Key, '', Target) = '')", result)
            self.assertEqual(result.count("CompareText(Key, 'localOperationHz')"), 1)
            self.assertEqual(installer_text(text, self.config()), text)
            with self.assertRaisesRegex(ValueError, 'migration structure'):
                installer_text(text.replace(before, ''), config)

        def test_live_hud_revision_rejects_previous_pair_and_keeps_defaults(self):
            pins = {name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_LIVE_HUD.items()}
            config = self.config(revision=FORMAL_REVISION_OPERATION_LIVE_HUD, pins=pins)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(overlay_names(config), set(FORMAL_131_OPERATION_1024))
            for name in set(pins) - NATIVE:
                self.assertEqual(FORMAL_131_OPERATION_LIVE_HUD[name], FORMAL_131_OPERATION_1024[name])
            payload_profile(config['overlays'], config)
            for name in pins:
                for altered in ([dict(row, sha256='0'*64) if row['path']==name else dict(row) for row in config['overlays']],
                                [dict(row) for row in config['overlays'] if row['path']!=name]):
                    with self.subTest(name=name), self.assertRaises(ValueError):
                        profile(dict(config, overlays=altered))
            for wrong in (FORMAL_131_OPERATION_1024, FORMAL_131_NOPATH_V2):
                rows = [dict(row, **wrong[row['path']]) if row['path'] in NATIVE else dict(row)
                        for row in config['overlays']]
                with self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+before)
            self.assertEqual(installer_text(text, config), installer_text(text, self.operation_config()))

        def test_retired_buffer_revision_requires_new_pair_and_same_migration(self):
            pins = {name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_NO_BUFFER.items()}
            config = self.config(revision=FORMAL_REVISION_OPERATION_NO_BUFFER, pins=pins)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            payload_profile(config['overlays'], config)
            for name in pins:
                for altered in ([dict(row, sha256='0'*64) if row['path']==name else dict(row) for row in config['overlays']],
                                [dict(row) for row in config['overlays'] if row['path']!=name]):
                    with self.subTest(name=name), self.assertRaises(ValueError):
                        profile(dict(config, overlays=altered))
            for wrong in (FORMAL_131_OPERATION_LIVE_HUD, FORMAL_131_OPERATION_1024, FORMAL_131_NOPATH_V2):
                rows = [dict(row, **wrong[row['path']]) if row['path'] in NATIVE else dict(row)
                        for row in config['overlays']]
                with self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            for name in set(pins)-NATIVE:
                self.assertEqual(FORMAL_131_OPERATION_NO_BUFFER[name], FORMAL_131_OPERATION_LIVE_HUD[name])
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+before)
            self.assertEqual(installer_text(text, config), installer_text(text, self.operation_config()))


        def peer_phase_practice32_config(self):
            pins = {name: (item['bytes'], item['sha256'])
                    for name, item in FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32.items()}
            return self.config(revision=FORMAL_REVISION_OPERATION_PEER_PHASE_PRACTICE32, pins=pins)

        def test_peer_phase_practice32_requires_exactly_seven_overlays(self):
            config = self.peer_phase_practice32_config()
            chosen = formal_pins(config)
            expected = set(FORMAL_131_OPERATION_NO_BUFFER) | {'runtime/client-patched/res/uiRes/uiMain.pyc'}
            self.assertEqual(len(chosen), 7)
            self.assertEqual(set(chosen), expected)
            self.assertEqual(overlay_names(config), expected)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            payload_profile(config['overlays'], config)
            for name in expected:
                for rows in ([dict(row) for row in config['overlays'] if row['path'] != name],
                             [dict(row, bytes=row['bytes']-1) if row['path'] == name else dict(row)
                              for row in config['overlays']],
                             [dict(row, sha256='0'*64) if row['path'] == name else dict(row)
                              for row in config['overlays']]):
                    with self.subTest(path=name, rows=len(rows)), self.assertRaises(ValueError):
                        profile(dict(config, overlays=rows))
                    with self.subTest(payload=name, rows=len(rows)), self.assertRaises(ValueError):
                        payload_profile(rows, config)
            for rows in (config['overlays'] + [dict(path='extra.bin', bytes=1, sha256='0'*64)],
                         config['overlays'] + [dict(config['overlays'][0])]):
                with self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))

        def test_peer_phase_practice32_rejects_old_uimain_and_old_native_pairs(self):
            config = self.peer_phase_practice32_config()
            name = 'runtime/client-patched/res/uiRes/uiMain.pyc'
            self.assertEqual(FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32[name],
                             dict(bytes=780886, sha256='afd5a12919d604ad29410127bccfa17fea8bc24ee7d64ab6509155e0d5efd4aa'))
            old_ui = '12f5f9a11ef04695344f28c68a08b874b89fe5b0f0ba05acb63a24107d428c16'
            rows = [dict(row, sha256=old_ui) if row['path'] == name else dict(row)
                    for row in config['overlays']]
            with self.assertRaises(ValueError):
                profile(dict(config, overlays=rows))
            with self.assertRaises(ValueError):
                payload_profile(rows, config)
            for donor in (FORMAL_131_OPERATION_NO_BUFFER, FORMAL_131_OPERATION_LIVE_HUD,
                          FORMAL_131_OPERATION_1024, FORMAL_131_NOPATH_V2, FORMAL_131, FORMAL_NATIVE):
                for name in NATIVE:
                    rows = [dict(row, **donor[name]) if row['path'] == name else dict(row)
                            for row in config['overlays']]
                    with self.subTest(name=name, donor=donor[name]['sha256'][:8]), self.assertRaises(ValueError):
                        profile(dict(config, overlays=rows))
                    with self.subTest(payload=name), self.assertRaises(ValueError):
                        payload_profile(rows, config)
            for name in set(FORMAL_131_OPERATION_NO_BUFFER) - NATIVE:
                self.assertEqual(FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32[name],
                                 FORMAL_131_OPERATION_NO_BUFFER[name])

        def test_peer_phase_practice32_rejects_missing_or_old_version_contract(self):
            config = self.peer_phase_practice32_config()
            for changes in ({'release_version': None}, {'release_version': '1.30.0.0'},
                            {'client_build': None}, {'client_build': 2},
                            {'launcher_compatibility': None}, {'launcher_compatibility': 9}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    formal_pins(dict(config, **changes))
            for revision in (None, FORMAL_REVISION_OPERATION_NO_BUFFER, FORMAL_REVISION_OPERATION_LIVE_HUD,
                             FORMAL_REVISION_OPERATION_1024, FORMAL_REVISION_NOPATH_V2):
                with self.subTest(revision=revision), self.assertRaises(ValueError):
                    profile(dict(config, formal_revision=revision))
            with self.assertRaisesRegex(ValueError, 'formal release revision'):
                profile(dict(config, installation_channel='peer-trial',
                             include_portable_diagnostics=True, installer_app_id=self.TRIAL_APP_ID))

        def test_peer_phase_practice32_keeps_prior_1024_migration_template(self):
            config = self.peer_phase_practice32_config()
            old = self.config(revision=FORMAL_REVISION_OPERATION_NO_BUFFER, pins={
                name: (item['bytes'], item['sha256']) for name, item in FORMAL_131_OPERATION_NO_BUFFER.items()})
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+before)
            result = installer_text(text, config)
            self.assertEqual(result, installer_text(text, old))
            self.assertIn("(GetIniString(Section, Key, '', Target) = '')", result)
            self.assertEqual(result.count("CompareText(Key, 'localOperationHz')"), 1)
            with self.assertRaisesRegex(ValueError, 'migration structure'):
                installer_text(text.replace(before, ''), config)

        def input_stability_small_screen_config(self):
            pins = {name: (item['bytes'], item['sha256'])
                    for name, item in FORMAL_131_INPUT_STABILITY_SMALL_SCREEN.items()}
            return self.config(revision=FORMAL_REVISION_INPUT_STABILITY_SMALL_SCREEN, pins=pins)

        def test_input_stability_small_screen_requires_exactly_eight_overlays(self):
            config = self.input_stability_small_screen_config()
            chosen = formal_pins(config)
            expected = set(FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32) | {'runtime/client-patched/d3d8.dll'}
            self.assertEqual(len(chosen), 8)
            self.assertEqual(set(chosen), expected)
            self.assertEqual(overlay_names(config), expected)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            payload_profile(config['overlays'], config)
            for name in expected:
                for rows in ([dict(row) for row in config['overlays'] if row['path'] != name],
                             [dict(row, bytes=row['bytes']-1) if row['path'] == name else dict(row)
                              for row in config['overlays']],
                             [dict(row, sha256='0'*64) if row['path'] == name else dict(row)
                              for row in config['overlays']]):
                    with self.subTest(path=name, rows=len(rows)), self.assertRaises(ValueError):
                        profile(dict(config, overlays=rows))
                    with self.subTest(payload=name, rows=len(rows)), self.assertRaises(ValueError):
                        payload_profile(rows, config)
            for rows in (config['overlays'] + [dict(path='extra.bin', bytes=1, sha256='0'*64)],
                         config['overlays'] + [dict(config['overlays'][0])]):
                with self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))

        def test_input_stability_small_screen_rejects_old_pairs_scaler_and_ui(self):
            config = self.input_stability_small_screen_config()
            for donor in (FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32, FORMAL_131_OPERATION_NO_BUFFER,
                          FORMAL_131_OPERATION_LIVE_HUD, FORMAL_131_OPERATION_1024,
                          FORMAL_131_NOPATH_V2, FORMAL_131, FORMAL_NATIVE):
                for name in NATIVE:
                    rows = [dict(row, **donor[name]) if row['path'] == name else dict(row)
                            for row in config['overlays']]
                    with self.subTest(name=name, donor=donor[name]['sha256'][:8]), self.assertRaises(ValueError):
                        profile(dict(config, overlays=rows))
                    with self.subTest(payload=name), self.assertRaises(ValueError):
                        payload_profile(rows, config)
            for name, digest in (
                    ('runtime/client-patched/d3d8.dll', '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa'),
                    ('runtime/client-patched/res/uiRes/uiMain.pyc', '12f5f9a11ef04695344f28c68a08b874b89fe5b0f0ba05acb63a24107d428c16')):
                rows = [dict(row, sha256=digest) if row['path'] == name else dict(row)
                        for row in config['overlays']]
                with self.subTest(name=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
                with self.subTest(payload=name), self.assertRaises(ValueError):
                    payload_profile(rows, config)
            for name in set(FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32) - NATIVE:
                self.assertEqual(FORMAL_131_INPUT_STABILITY_SMALL_SCREEN[name],
                                 FORMAL_131_OPERATION_PEER_PHASE_PRACTICE32[name])

        def test_input_stability_small_screen_requires_existing_formal_version_contract(self):
            config = self.input_stability_small_screen_config()
            for changes in ({'release_version': None}, {'release_version': '1.30.0.0'},
                            {'client_build': None}, {'client_build': 2},
                            {'launcher_compatibility': None}, {'launcher_compatibility': 9}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    formal_pins(dict(config, **changes))
            for revision in (None, FORMAL_REVISION_OPERATION_PEER_PHASE_PRACTICE32,
                             FORMAL_REVISION_OPERATION_NO_BUFFER, FORMAL_REVISION_OPERATION_LIVE_HUD,
                             FORMAL_REVISION_OPERATION_1024, FORMAL_REVISION_NOPATH_V2):
                with self.subTest(revision=revision), self.assertRaises(ValueError):
                    profile(dict(config, formal_revision=revision))
            with self.assertRaisesRegex(ValueError, 'formal release revision'):
                profile(dict(config, installation_channel='peer-trial',
                             include_portable_diagnostics=True, installer_app_id=self.TRIAL_APP_ID))

        def test_input_stability_small_screen_keeps_existing_1024_migration(self):
            config = self.input_stability_small_screen_config()
            old = self.peer_phase_practice32_config()
            before = "(CompareText(Key, 'highResolutionClock') = 0));"
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+before)
            result = installer_text(text, config)
            self.assertEqual(result, installer_text(text, old))
            self.assertEqual(config['installer_app_id'], old['installer_app_id'])
            self.assertIn("(GetIniString(Section, Key, '', Target) = '')", result)
            self.assertEqual(result.count("CompareText(Key, 'localOperationHz')"), 1)
            with self.assertRaisesRegex(ValueError, 'migration structure'):
                installer_text(text.replace(before, ''), config)

        def hd_worker_config(self):
            return self.config(revision=FORMAL_REVISION_RENDER_PRIORITY_HD_WORKER,
                pins={name: (item['bytes'], item['sha256']) for name, item in FORMAL_131_RENDER_PRIORITY_HD_WORKER.items()})

        def test_hd_worker_full_profile_rejects_missing_or_unapproved_leaves(self):
            config = self.hd_worker_config()
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(overlay_names(config), set(FORMAL_131_INPUT_STABILITY_SMALL_SCREEN))
            self.assertEqual(len(overlay_names(config)), 8)
            payload_profile(config['overlays'], config)
            for name in overlay_names(config):
                rows = [dict(row) for row in config['overlays'] if row['path'] != name]
                with self.subTest(missing=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            for extra in ('runtime/client-patched/qqt-private-d3d8to9.dll', SUPPORT+'qqt-scene-diagnostics.exe'):
                rows = config['overlays']+[dict(path=extra, bytes=1, sha256='0'*64)]
                with self.subTest(extra=extra), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))

        def test_hd_worker_rejects_superseded_and_private_qa_components(self):
            config = self.hd_worker_config()
            changed = {name for name in FORMAL_131_RENDER_PRIORITY_HD_WORKER
                       if FORMAL_131_RENDER_PRIORITY_HD_WORKER[name] != FORMAL_131_INPUT_STABILITY_SMALL_SCREEN[name]}
            self.assertEqual(len(changed), 4)
            donors = [(name, FORMAL_131_INPUT_STABILITY_SMALL_SCREEN[name]) for name in changed]
            donors += [('runtime/client-patched/qqtfeatures.pyd', dict(bytes=3119616, sha256='a7e6fbe632d49982248874e46997591549d5351b1e69bd7d9ae2c874fa6bb170')),
                       ('runtime/client-patched/d3d8.dll', dict(bytes=1773568, sha256='13357d75553b5f71a887abf708945d8c292cd6a2e9361110ff2d3bde3184b865')),
                       ('runtime/client-patched/d3d8.dll', dict(bytes=1773568, sha256='e5a4443814e85d71e01ae85e7e1502ca6ff59a99b0fd4e28db9fb967b425c252'))]
            for name, donor in donors:
                rows = [dict(row, **donor) if row['path'] == name else dict(row) for row in config['overlays']]
                with self.subTest(name=name, digest=donor['sha256']), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
                with self.assertRaises(ValueError):
                    payload_profile(rows, config)

        def test_hd_worker_requires_existing_formal_version_contract(self):
            config = self.hd_worker_config()
            for changes in ({'release_version': None}, {'client_build': 2}, {'launcher_compatibility': 9},
                            {'formal_revision': FORMAL_REVISION_INPUT_STABILITY_SMALL_SCREEN}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    profile(dict(config, **changes))
            with self.assertRaises(ValueError):
                profile(dict(config, installation_channel='peer-trial', include_portable_diagnostics=True,
                             installer_app_id=self.TRIAL_APP_ID))

        def test_hd_worker_preserves_prior_defaults_and_installer_migration(self):
            config = self.hd_worker_config()
            for name in ('runtime/client-patched/config/GameCFG.ini', 'runtime/client-patched/res/uiRes/uiMain.pyc',
                         'QQTang-Client.exe', 'runtime/bin/qqt-login-immediate.exe'):
                self.assertEqual(FORMAL_131_RENDER_PRIORITY_HD_WORKER[name], FORMAL_131_INPUT_STABILITY_SMALL_SCREEN[name])
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+
                    "(CompareText(Key, 'highResolutionClock') = 0));")
            self.assertEqual(installer_text(text, config), installer_text(text, self.input_stability_small_screen_config()))

        def unlimited_config(self):
            return self.config(revision=FORMAL_REVISION_OPERATION_UNLIMITED,
                pins={name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_UNLIMITED.items()},
                baseline_manifest_sha256=FORMAL_UNLIMITED_BASELINE_SHA)

        def test_unlimited_requires_exact_pair_and_preserves_the_small_screen_scaler(self):
            config = self.unlimited_config()
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(len(overlay_names(config)), 8)
            self.assertEqual(FORMAL_131_OPERATION_UNLIMITED['runtime/client-patched/d3d8.dll'],
                             FORMAL_131_RENDER_PRIORITY_HD_WORKER['runtime/client-patched/d3d8.dll'])
            for name in overlay_names(config):
                rows = [dict(row, sha256='0'*64) if row['path'] == name else dict(row) for row in config['overlays']]
                with self.subTest(tampered=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            with self.assertRaises(ValueError):
                profile(dict(config, baseline_manifest_sha256=FORMAL_BASELINE_SHA))

        def test_unlimited_template_keeps_explicit_modes_and_display_caps(self):
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+
                    "((Section = 'options') and (CompareText(Key, 'limitfps') = 0))\n"+
                    "  Lines := TStringList.Create;")
            changed = installer_text(text, self.unlimited_config())
            self.assertIn("GetIniString('Timing', 'localOperationMode', '', Target) = ''", changed)
            self.assertIn("GetIniString('Timing', 'localOperationHz', '1024', Target) = '0'", changed)
            for rate in (64, 128, 256):
                self.assertIn("GetIniString(Section, Key, '', Target) <> '%d'" % rate, changed)
            self.assertNotIn('[Run]', changed)

        def smooth_config(self):
            return self.config(revision=FORMAL_REVISION_OPERATION_SMOOTH,
                pins={name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_SMOOTH.items()},
                baseline_manifest_sha256=FORMAL_UNLIMITED_BASELINE_SHA)

        def test_pseudo_timing_requires_native_pair_and_default35_ui(self):
            config = self.config(revision=FORMAL_REVISION_PRACTICE_PSEUDO_TIMING,
                pins={name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_PRACTICE_PSEUDO_TIMING.items()},
                baseline_manifest_sha256=FORMAL_UNLIMITED_BASELINE_SHA)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(len(overlay_names(config)), 9)
            payload_profile(config['overlays'], config)
            for name, pin in FORMAL_131_OPERATION_REFRESH.items():
                if name not in NATIVE | {'runtime/client-patched/res/uiRes/uiMain.pyc'}:
                    self.assertEqual(pin, FORMAL_131_PRACTICE_PSEUDO_TIMING[name])
            ui = 'runtime/client-patched/res/uiRes/uiMain.pyc'
            for name in NATIVE | {ui}:
                rows = [dict(row, sha256='0'*64) if row['path'] == name else dict(row) for row in config['overlays']]
                with self.subTest(name=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            with self.assertRaises(ValueError):
                profile(dict(config, overlays=[r for r in config['overlays'] if r['path'] != ui]))

        def test_npc_peer_speed_requires_native_pair_and_installed_small_screen_scaler(self):
            config = self.config(revision=FORMAL_REVISION_NPC_PEER_SPEED,
                pins={name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_NPC_PEER_SPEED.items()},
                baseline_manifest_sha256=FORMAL_UNLIMITED_BASELINE_SHA)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(len(overlay_names(config)), 9)
            payload_profile(config['overlays'], config)
            changed = NATIVE | {'runtime/client-patched/d3d8.dll'}
            self.assertEqual({name for name in FORMAL_131_NPC_PEER_SPEED
                              if FORMAL_131_NPC_PEER_SPEED[name] != FORMAL_131_PRACTICE_PSEUDO_TIMING[name]},
                             changed)
            for name in overlay_names(config):
                rows = [dict(row) for row in config['overlays'] if row['path'] != name]
                with self.subTest(missing=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
                rows = [dict(row, sha256='0'*64) if row['path'] == name else dict(row)
                        for row in config['overlays']]
                with self.subTest(tampered=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            for name in changed:
                rows = [dict(row, **FORMAL_131_PRACTICE_PSEUDO_TIMING[name]) if row['path'] == name else dict(row)
                        for row in config['overlays']]
                with self.subTest(old=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
                with self.assertRaises(ValueError):
                    payload_profile(rows, config)

        def test_refresh_requires_the_paired_module_and_matching_follow_label(self):
            config = self.config(revision=FORMAL_REVISION_OPERATION_REFRESH,
                pins={name: (pin['bytes'], pin['sha256']) for name, pin in FORMAL_131_OPERATION_REFRESH.items()},
                baseline_manifest_sha256=FORMAL_UNLIMITED_BASELINE_SHA)
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            self.assertEqual(len(overlay_names(config)), 9)
            payload_profile(config['overlays'], config)
            for name, pin in FORMAL_131_OPERATION_SMOOTH.items():
                if name not in NATIVE | {'runtime/client-patched/res/uiRes/uiLogin.pyc'}:
                    self.assertEqual(pin, FORMAL_131_OPERATION_REFRESH[name])
            for name in overlay_names(config):
                rows = [dict(row, sha256='0'*64) if row['path'] == name else dict(row) for row in config['overlays']]
                with self.subTest(name=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            for name in NATIVE | {'runtime/client-patched/res/uiRes/uiLogin.pyc'}:
                rows = [dict(row, **FORMAL_131_OPERATION_SMOOTH[name]) if row['path'] == name else dict(row)
                        for row in config['overlays']]
                with self.subTest(old=name), self.assertRaises(ValueError):
                    profile(dict(config, overlays=rows))
            rows = [row for row in config['overlays'] if not row['path'].endswith('qqt_panel_hd.bgra')]
            with self.assertRaises(ValueError):
                profile(dict(config, overlays=rows))
            with self.assertRaises(ValueError):
                profile(dict(config, formal_revision=FORMAL_REVISION_OPERATION_SMOOTH))

        def test_smooth_rejects_old_and_modified_components_without_changing_resource_pins(self):
            config = self.smooth_config()
            self.assertEqual(profile(config)['installation_channel'], 'formal')
            payload_profile(config['overlays'], config)
            changed = {name for name, pin in FORMAL_131_OPERATION_SMOOTH.items()
                       if pin != FORMAL_131_OPERATION_UNLIMITED[name]}
            self.assertEqual(changed, NATIVE | {'runtime/client-patched/res/uiRes/uiLogin.pyc'})
            for name in overlay_names(config):
                donors = [dict(FORMAL_131_OPERATION_SMOOTH[name], sha256='0'*64)]
                if name in changed:
                    donors.append(FORMAL_131_OPERATION_UNLIMITED[name])
                for donor in donors:
                    rows = [dict(row, **donor) if row['path'] == name else dict(row)
                            for row in config['overlays']]
                    with self.subTest(name=name, donor=donor), self.assertRaises(ValueError):
                        profile(dict(config, overlays=rows))
                    with self.assertRaises(ValueError):
                        payload_profile(rows, config)
            for changes in ({'formal_revision': FORMAL_REVISION_OPERATION_UNLIMITED},
                            {'baseline_manifest_sha256': FORMAL_BASELINE_SHA},
                            {'release_version': None}, {'launcher_compatibility': 9}, {'client_build': 2}):
                with self.subTest(changes=changes), self.assertRaises(ValueError):
                    profile(dict(config, **changes))

        def test_smooth_keeps_reviewed_upgrade_migration(self):
            text = (FORMAL_NAME+'\n'+FORMAL_FOLDER+'\n[Icons]\n[Code]\n'+STARTUP_INSTALL+'\n'+
                    'Source: "{#StageDir}\\*"; Excludes: "'+STARTUP.replace('/', '\\')+'"\n'+
                    "((Section = 'options') and (CompareText(Key, 'limitfps') = 0))\n"+
                    "  Lines := TStringList.Create;")
            self.assertEqual(installer_text(text, self.smooth_config()),
                             installer_text(text, self.unlimited_config()))

        def test_smooth_rejects_missing_or_wrong_fresh_timing_defaults(self):
            with tempfile.TemporaryDirectory(prefix='qqt-smooth-package-') as temporary:
                root = Path(temporary)
                state = leaf(root, STARTUP)
                state.parent.mkdir(parents=True)
                state.write_bytes(STARTUP_BYTES)
                write(root / 'configs/network.json', dict(mode='remote-host', server_ip='192.0.2.1',
                      client_server_ip='192.0.2.1', gm_remote=False))
                game = root / 'runtime/client-patched/config/GameCFG.ini'
                game.parent.mkdir()
                clean = (b'limitfps=256\r\nhighResolutionClock=1\r\nlocalOperationHz=1024\r\n'
                         b'localOperationMode=2\r\nlocalOperationPolicy=0\r\n')
                config = dict(self.smooth_config(), server_ip='192.0.2.1')
                game.write_bytes(clean)
                preserved(root, config)
                for key, wrong in ((b'limitfps=256', b'limitfps=128'),
                                   (b'highResolutionClock=1', b'highResolutionClock=0'),
                                   (b'localOperationHz=1024', b'localOperationHz=0'),
                                   (b'localOperationMode=2', b'localOperationMode=1'),
                                   (b'localOperationPolicy=0', b'localOperationPolicy=1')):
                    for replacement in (b'', wrong):
                        game.write_bytes(clean.replace(key, replacement))
                        with self.subTest(key=key, replacement=replacement), self.assertRaises(ValueError):
                            preserved(root, config)

    loader = unittest.defaultTestLoader
    suite = unittest.TestSuite(loader.loadTestsFromTestCase(case) for case in (Profiles, FormalRevisions))
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    print(json.dumps(dict(status='SELF_TEST_PASS' if result.wasSuccessful() else 'SELF_TEST_FAILED',
                          tests=result.testsRun, game_started=False, installer_executed=False)))
    return 0 if result.wasSuccessful() else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', type=Path)
    parser.add_argument('action', choices=('prepare', 'compile', 'verify', 'self-test'))
    args = parser.parse_args()
    if args.action == 'self-test':
        return self_test()
    if args.config is None:
        parser.error('--config is required for prepare/compile/verify')
    config = read(args.config)
    {'prepare': prepare, 'compile': compile_installer, 'verify': verify_installer}[args.action](config)


if __name__ == '__main__':
    raise SystemExit(main())
