"""Review and apply only the version files used by the release builder.

Publishing is an explicit, separate UI action, never part of release.py pack.
No stash/reset/force push and no unrelated staged or working changes are used.
"""
import difflib
import hashlib
import json
from pathlib import Path
import re
import subprocess

FILES = ('VERSION', 'CLIENT_BUILD', 'internal/launchercompat/version.go',
         'native/qqt-features/display_build.h',
         'configs/server-directory-local-ui.json',
         'configs/server-directory-local-ui-linux-amd64.json',
         'configs/server-directory-local-ui-linux-arm64.json',
         'cmd/qqt-launcher-wpf/Client/Properties/AssemblyInfo.cs',
         'cmd/qqt-launcher-wpf/Server/Properties/AssemblyInfo.cs',
         'cmd/qqt-launcher-wpf/Client/MainWindow.xaml',
         'cmd/qqt-launcher-wpf/Server/MainWindow.xaml')

NUMBERED_UPDATE_MESSAGE = r'(请下载并安装 )\d+\.\d+(?:\.\d+)*( 客户端)'


def request_values(data):
    version = str(data.get('version', '')).strip()
    match = re.fullmatch(r'[vV]?(\d{1,5})\.(\d{1,5})(?:\.(\d{1,5}))?(?:\.(\d{1,5}))?', version)
    if not match or any(int(x) > 65535 for x in match.groups() if x is not None):
        raise ValueError('对外版本请填写 v1.3 这样的主版本.次版本，且每项不超过 65535')
    def integer(key, maximum):
        value = data.get(key)
        if isinstance(value, bool) or not re.fullmatch(r'[0-9]+', str(value or '')):
            raise ValueError(key + ' 必须为正整数')
        value = int(value)
        if not 1 <= value <= maximum:
            raise ValueError(key + ' 超出允许范围')
        return value
    parts = [str(int(x)) if x is not None else '0' for x in match.groups()]
    short = '.'.join(parts).removesuffix('.0').removesuffix('.0')
    return {'version': '.'.join(parts), 'display_version': 'v' + short,
            'compatibility': integer('compatibility', 4294967295),
            'client_build': integer('client_build', 99)}


def preview(entry, repo, data, source):
    wanted = request_values(data)
    current = entry.inspect_versions(repo, source, {})
    if wanted['compatibility'] < current['compatibility']:
        raise ValueError('兼容编号不能低于当前源码；如需兼容旧版，应单独审查协议')
    changes = {}
    for name in FILES:
        if name.startswith('cmd/qqt-launcher-wpf/') and not entry.git(repo, 'ls-tree', source, '--', name):
            continue  # A historical source may predate the WPF launchers.
        raw = entry.committed(repo, source, name)
        text = raw.decode('utf-8-sig')
        if name == 'VERSION':
            new = wanted['version'] + '\n'
        elif name == 'CLIENT_BUILD':
            new = str(wanted['client_build']) + '\n'
        elif name.endswith('version.go'):
            new, count = re.subn(r'(const\s+CurrentVersion\s+uint32\s*=\s*)\d+',
                                lambda m: m[1] + str(wanted['compatibility']), text)
            if count != 1:
                raise ValueError('兼容编号声明无法唯一定位')
            if new != text:
                new = re.sub(r'// package\. Version .*?// Increase it only',
                             '// package. This value is synchronized by the release version tool.\n// Increase it only',
                             new, flags=re.S)
            new = re.sub(NUMBERED_UPDATE_MESSAGE, lambda m: m[1] + wanted['display_version'][1:] + m[2], new)
        elif name.endswith('display_build.h'):
            new, count = re.subn(r'(kWindowTitle\[\]\s*=\s*L"[^"\r\n]*?v)\d+\.\d+(?:\.\d+)*(";)',
                                lambda m: m[1] + wanted['display_version'][1:] + m[2], text)
            if count != 1:
                raise ValueError('游戏窗口标题无法唯一定位')
            new = re.sub(r'// 堂屿旧梦v\d+(?:\.\d+)+;', '// 堂屿旧梦' + wanted['display_version'] + ';', new)
        elif name.endswith('AssemblyInfo.cs'):
            new, count = re.subn(r'(\[assembly: Assembly(?:File)?Version\(")[\d.]+("\)\])',
                                 lambda m: m[1] + wanted['version'] + m[2], text)
            new, display_count = re.subn(r'(\[assembly: AssemblyInformationalVersion\(")v[\d.]+("\)\])',
                                         lambda m: m[1] + wanted['display_version'] + m[2], new)
            if count != 2 or display_count != 1:
                raise ValueError('启动器程序集版本无法唯一定位: ' + name)
        elif name.endswith('MainWindow.xaml'):
            new, count = re.subn(r'(<Window\b[^>]*?\bTitle="堂屿旧梦 )v[\d.]+',
                                 lambda m: m[1] + wanted['display_version'], text)
            if count != 1:
                raise ValueError('启动器窗口标题无法唯一定位: ' + name)
        else:
            # Preserve the rest of each existing configuration and its layout.
            new, count = re.subn(r'("minimum_launcher_version"\s*:\s*)\d+',
                                lambda m: m[1] + str(wanted['compatibility']), text)
            if count != 1:
                raise ValueError('服务端最低兼容编号无法唯一定位: ' + name)
            new = re.sub(NUMBERED_UPDATE_MESSAGE, lambda m: m[1] + wanted['display_version'][1:] + m[2], new)
            json.loads(new)
        if new.replace('\r\n', '\n') != text.replace('\r\n', '\n'):
            changes[name] = new
    diff = ''.join(''.join(difflib.unified_diff(
        entry.committed(repo, source, name).decode('utf-8-sig').splitlines(True),
        value.splitlines(True), fromfile=name, tofile=name)) for name, value in changes.items())
    identity = json.dumps({'source': source, 'branch': data.get('branch'), 'branch_head': data.get('branch_head'), 'wanted': wanted, 'changes': changes}, sort_keys=True).encode('utf8')
    return {'source': source, 'current': current, 'wanted': wanted, 'changes': changes,
            'diff': diff, 'review_id': hashlib.sha256(identity).hexdigest()}


def publish(entry, repo, config, data, source, review_id, log):
    """Explicit reviewed commit, normal push, no foreign index entries included."""
    import os
    import uuid
    review = preview(entry, repo, data, source)
    entry.require(review['review_id'] == review_id, '版本预览已变化，请重新预览')
    backend = entry.load_backend(repo)
    with entry.safe_git_environment(repo):
        backend.assert_remote(repo, source, config)
    branch = backend.target_branch(config)
    entry.require(source == config.get('source_branch_head', source), '历史提交只允许打包，不能提交新版本到分支')
    if not review['changes']:
        return {'source': source, 'changed': False}
    # Use a private index. git commit --only could alter other index entries.
    index = Path(log).parent / ('version-index-' + uuid.uuid4().hex)
    environment = dict(os.environ, GIT_INDEX_FILE=str(index))
    command = ['git', '-c', 'safe.directory=' + str(repo), '-C', str(repo)]
    def run(*args, input_data=None):
        result = subprocess.run(command + list(args), input=input_data, stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, env=environment, check=True)
        return result.stdout.decode('utf8', 'replace').strip()
    # No working files have been changed yet. Make and verify the exact tree.
    run('read-tree', source)
    for name, value in review['changes'].items():
        blob = run('hash-object', '-w', '--stdin', input_data=value.encode('utf8'))
        run('update-index', '--add', '--cacheinfo', '100644,' + blob + ',' + name)
    tree = run('write-tree')
    wanted = review['wanted']
    message = ('build: release ' + wanted['display_version'] + ', compatibility ' +
               str(wanted['compatibility']) + ', build ' + str(wanted['client_build']))
    commit = run('commit-tree', tree, '-p', source, input_data=(message + '\n').encode())
    entry.require(set(run('diff-tree', '--no-commit-id', '--name-only', '-r', commit).splitlines()) ==
                  set(review['changes']), '版本提交包含意外文件')
    # A version commit uses the selected remote head as parent and is pushed
    # normally by SHA. Neither the developer HEAD, branch nor real index moves.
    with open(log, 'a', encoding='utf8') as stream:
        stream.write('Version commit: ' + commit + '\n' + review['diff'] + '\n')
    try:
        with entry.safe_git_environment(repo):
            backend.assert_remote(repo, source, config)
        entry.git(repo, 'push', 'origin', commit + ':refs/heads/' + branch)
    except subprocess.SubprocessError as exc:
        raise ValueError('候选版本提交 ' + commit + ' 的正常推送失败；未强推，开发工作区未修改') from exc
    finally:
        if index.exists():
            index.unlink()
    return {'source': commit, 'changed': True, 'version': wanted}
