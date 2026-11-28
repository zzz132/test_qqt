"""Local Windows packaging page, backed exclusively by qqt-release.

Listens on loopback on a random port, uses a per-session CSRF token, and
executes only fixed operations. No installer execution or server deployment.
"""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import importlib.util
import json
import os
from pathlib import Path
import secrets
import re
import subprocess
import sys
import threading
import traceback
import uuid
import webbrowser
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
WEB = Path(__file__).with_name('packaging-ui')
DEFAULT_PRODUCTION_ADDRESS = '180.188.24.87'


def module(name):
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'), Path(__file__).with_name(name + '.py'))
    value = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(value)
    return value


entry = module('package-windows')
versions = module('release-versions')
addresses = module('packaging-addresses')


def atomic_json(path, data):
    temporary = path.with_name(path.name + '.tmp')
    temporary.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding='utf8')
    os.replace(temporary, path)


def process_running(pid):
    """Treat inaccessible processes as alive; never signal a Windows process."""
    entry.require(type(pid) is int and pid > 0, '锁文件或任务中的进程编号无效')
    if os.name == 'nt':
        import ctypes
        from ctypes import wintypes
        kernel = ctypes.WinDLL('kernel32', use_last_error=True)
        kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
        kernel.OpenProcess.restype = wintypes.HANDLE
        kernel.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
        kernel.WaitForSingleObject.restype = wintypes.DWORD
        kernel.CloseHandle.argtypes = [wintypes.HANDLE]
        handle = kernel.OpenProcess(0x00100000, False, pid)  # SYNCHRONIZE
        if not handle:
            return ctypes.get_last_error() != 87  # ERROR_INVALID_PARAMETER: no such PID
        try:
            return kernel.WaitForSingleObject(handle, 0) != 0
        finally:
            kernel.CloseHandle(handle)
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        pass
    return True


@contextmanager
def page_guard(config_dir):
    """The OS releases this lease even when the console is forcibly closed."""
    with (config_dir / 'page.guard').open('a+b') as stream:
        stream.seek(0, 2)
        if not stream.tell():
            stream.write(b'0')
            stream.flush()
        stream.seek(0)
        if os.name == 'nt':
            import msvcrt
            acquire = lambda: msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
            release = lambda: msvcrt.locking(stream.fileno(), msvcrt.LK_UNLCK, 1)
        else:
            import fcntl
            acquire = lambda: fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
            release = lambda: fcntl.flock(stream, fcntl.LOCK_UN)
        try:
            acquire()
        except OSError:
            yield False
            return
        try:
            yield True
        finally:
            stream.seek(0)
            release()


def previous_page(lock):
    previous = json.loads(lock.read_text('utf8'))
    entry.require(isinstance(previous, dict), '页面锁文件损坏，请人工核查：' + str(lock))
    url = previous.get('url')
    entry.require(isinstance(url, str) and re.fullmatch(r'http://127\.0\.0\.1:[0-9]+', url),
                  '页面锁文件地址无效，请人工核查：' + str(lock))
    return previous


def page_responds(previous):
    try:
        try:
            with urllib.request.urlopen(previous['url'] + '/api/health', timeout=4) as response:
                data = json.load(response)
            return data == {'service': 'qqt-packaging', 'pid': previous.get('pid')}
        except urllib.error.HTTPError as exc:
            if exc.code != 404:
                return False
        # Compatibility with the previous page, which had no health endpoint.
        with urllib.request.urlopen(previous['url'] + '/api/bootstrap', timeout=4) as response:
            data = json.load(response)
        return isinstance(data, dict) and isinstance(data.get('csrf'), str) and 'repo' in data
    except (OSError, ValueError):
        return False


def recover_interrupted_jobs(config_dir):
    interrupted = []
    for path in (config_dir / 'page-jobs').glob('*/job.json'):
        row = json.loads(path.read_text('utf8'))
        if row.get('status') == 'running':
            entry.require(not process_running(row.get('pid')),
                          '上次打包子进程仍在运行，请等待任务结束：' + str(path))
            interrupted.append((path, row))
    # Check every task before changing any record.
    for path, row in interrupted:
        row.update(status='interrupted', message='页面异常退出且打包子进程已结束；未确认完成，请查看原日志。')
        atomic_json(path, row)


class Application:
    def __init__(self, config_dir):
        self.config_dir = Path(config_dir).resolve()
        self.jobs_dir = self.config_dir / 'page-jobs'
        self.lock = threading.Lock()
        self.active = None
        self.token = secrets.token_urlsafe(32)
        self.seed = self.read_profile('test')
        self.repo = Path(self.seed['source_path']).resolve()
        self.origin = None
        self.address_book = addresses.AddressBook(self.config_dir, atomic_json)

    def profiles(self):
        result = {}
        for environment in ('test', 'local', 'production'):
            try:
                config = self.read_profile(environment)
            except ValueError:
                config = dict(self.seed, server_ip=DEFAULT_PRODUCTION_ADDRESS,
                              latest=str(Path(self.seed['latest']).parent / 'formal-release'))
                config.pop('activity_content_url', None)
            address = config['server_ip']
            result[environment] = {'address': address, 'output': config['latest'],
                                  'activity_content_url': config.get('activity_content_url',
                                      addresses.legacy_content_url(address)),
                                  'name': config.get('default_address_name', {'production':'原正式服','test':'原测试服','local':'本地服'}[environment])}
        return result

    def address_action(self, action, request):
        with self.lock:
            entry.require(self.active is None, '任务执行期间不能修改地址簿')
            profiles = self.profiles()
            if action == 'save':
                row = self.address_book.save(request, profiles)
            elif action == 'default':
                row = self.address_book.find(request.get('id'), profiles)
                environment = row['environment']
                entry.require(not (environment == 'production' and
                                   row['address'] == self.read_profile('test')['server_ip']),
                              '正式服默认地址不能使用测试服默认地址')
                config = self.read_profile(environment) if (self.config_dir / (environment + '.json')).is_file() else dict(
                    self.seed, latest=profiles[environment]['output'], release_channel='default')
                config.update(server_ip=row['address'], activity_content_url=row['activity_content_url'],
                              default_address_name=row['name'])
                atomic_json(self.config_dir / (environment + '.json'), config)
                if environment == 'test':
                    self.seed = config
            elif action == 'delete':
                self.address_book.delete(request.get('id'), profiles)
                row = None
            else:
                raise ValueError('未知地址簿操作')
            return {'saved': row, 'profiles': self.profiles(),
                    'address_book': self.address_book.read(self.profiles())}

    def read_profile(self, environment):
        if environment not in ('test', 'local', 'production'):
            raise ValueError('未知打包环境')
        path = self.config_dir / (environment + '.json')
        if not path.is_file():
            raise ValueError('尚未配置环境: ' + environment)
        return json.loads(path.read_text('utf-8-sig'))

    def check_origin(self):
        backend = entry.load_backend(ROOT)
        entry.require(entry.git(self.repo, 'remote', 'get-url', 'origin') in (
            backend.TEAM, 'git@github.com:qqtang-dev-team/qqtang-dev.git',
            'ssh://git@github.com/qqtang-dev-team/qqtang-dev.git'), '不是已配置的团队源码仓库')
        return backend

    def branches(self, refresh=False):
        backend = self.check_origin()
        if refresh:
            text = entry.git(self.repo, 'ls-remote', '--heads', 'origin')
            rows = [{'name': line.split()[1][len('refs/heads/'):], 'head': line.split()[0]}
                    for line in text.splitlines() if len(line.split()) == 2]
        else:
            text = entry.git(self.repo, 'for-each-ref', '--format=%(refname:strip=3) %(objectname)', 'refs/remotes/origin/')
            rows = [{'name': line.split()[0], 'head': line.split()[1]}
                    for line in text.splitlines() if len(line.split()) == 2 and not line.startswith('HEAD ')]
        for row in rows:
            backend.validate_branch(row['name'])
        return sorted(rows, key=lambda x: (x['name'] != 'dev/dev_1.3', x['name'] != 'main', x['name']))

    def source_selection(self, request):
        backend = self.check_origin()
        branch = backend.validate_branch(request.get('branch'))
        source, head = request.get('source'), request.get('branch_head')
        for value in (source, head):
            entry.require(isinstance(value, str) and re.fullmatch(r'[0-9a-f]{40}', value), '请选择完整代码提交')
            entry.require(entry.git(self.repo, 'rev-parse', '--verify', value + '^{commit}') == value, '提交尚未获取')
        try:
            entry.git(self.repo, 'merge-base', '--is-ancestor', source, head)
        except subprocess.SubprocessError as exc:
            raise ValueError('所选提交不属于所选分支') from exc
        return branch, source, head

    def source(self, request):
        entry.require(self.active is None, '任务执行期间不能切换源码')
        backend = self.check_origin()
        branch = backend.validate_branch(request.get('branch'))
        # Update only the selected remote-tracking reference, never a developer
        # branch, index, worktree or uncommitted file.
        entry.git(self.repo, 'fetch', '--no-tags', 'origin',
                  '+refs/heads/' + branch + ':refs/remotes/origin/' + branch)
        head = entry.git(self.repo, 'rev-parse', 'refs/remotes/origin/' + branch)
        source = request.get('commit') or head
        self.source_selection({'branch': branch, 'source': source, 'branch_head': head})
        rows = entry.git(self.repo, 'log', '-60', '--format=%H%x1f%cs%x1f%s', head)
        commits = []
        for line in rows.splitlines():
            sha, date, subject = line.split('\x1f', 2)
            commits.append({'sha': sha, 'date': date, 'subject': subject})
        selected = entry.git(self.repo, 'show', '-s', '--format=%cs%x1f%s', source).split('\x1f', 1)
        values = entry.inspect_versions(self.repo, source, {})
        # A successful explicit source selection is remembered, not inferred
        # from whichever worktree happens to be checked out next time.
        atomic_json(self.config_dir / 'page-settings.json', {'branch': branch})
        return {'branch': branch, 'source': source, 'branch_head': head, 'commits': commits,
                'date': selected[0], 'subject': selected[1], 'versions': values,
                'historical': source != head, 'fetched': datetime.now().astimezone().isoformat()}

    def bootstrap(self):
        branch = self.seed.get('source_branch', 'dev/dev_1.3')
        settings = self.config_dir / 'page-settings.json'
        if settings.is_file():
            branch = json.loads(settings.read_text('utf8')).get('branch', branch)
        profiles = self.profiles()
        changes = entry.git(self.repo, 'status', '--porcelain').splitlines()
        return {'csrf': self.token, 'branch': branch, 'branches': self.branches(),
                'repo': str(self.repo), 'remote': 'qqtang-dev-team/qqtang-dev',
                'dirty_count': len(changes), 'profiles': profiles,
                'address_book': self.address_book.read(profiles),
                'active': self.active, 'history': self.history()}

    def selection(self, request):
        environment = request.get('environment')
        if environment not in ('test', 'local', 'production'):
            raise ValueError('请选择测试服、正式服或本地服')
        scope = request.get('scope')
        if scope not in ('paired', 'client', 'server'):
            raise ValueError('请选择客户端、服务端或两端')
        try:
            config = self.read_profile(environment)
        except ValueError:
            if environment != 'production':
                raise
            config = dict(self.seed, latest=str(Path(self.seed['latest']).parent / 'formal-release'),
                          release_channel='default')
        entry.require(Path(config['source_path']).resolve() == self.repo, '环境的源码目录不一致')
        raw_address = str(request.get('address', '')).strip()
        default_url = (config.get('activity_content_url', addresses.legacy_content_url(raw_address))
                       if raw_address == config['server_ip'] else addresses.legacy_content_url(raw_address))
        address, content_url = addresses.endpoint(environment, raw_address,
                                                  request.get('activity_content_url', default_url))
        entry.require(not (environment == 'production' and address == self.read_profile('test')['server_ip']),
                      '正式服地址不能误用已配置的测试服地址')
        branch, source, head = self.source_selection(request)
        wanted = versions.request_values(request)
        config.pop('target_branch', None)
        config.update(source_branch=branch, source_branch_head=head,
                      controller_path=str(ROOT), controller_source=entry.git(ROOT, 'rev-parse', 'HEAD'),
                      server_ip=address, activity_content_url=content_url,
                      release_channel='test' if environment == 'test' else 'default',
                      client_only=scope == 'client', server_only=scope == 'server',
                      expected_version=wanted['version'], expected_compatibility=wanted['compatibility'],
                      expected_client_build=wanted['client_build'])
        if request.get('address_id'):
            selected = self.address_book.find(request['address_id'], self.profiles())
            entry.require(selected['environment'] == environment, '地址属于其他环境')
            config['address_profile'] = dict(selected, address=address, activity_content_url=content_url)
        return environment, config

    def review(self, request):
        branch, source, head = self.source_selection(request)
        review = versions.preview(entry, self.repo, request, source)
        review.update(branch=branch, branch_head=head, historical=source != head)
        return review

    def history(self):
        rows = []
        for path in sorted(self.jobs_dir.glob('*/job.json'), reverse=True)[:80]:
            try:
                row = json.loads(path.read_text('utf8'))
                rows.append(row)
            except (OSError, ValueError):
                continue
        return rows

    def job_path(self, identity):
        import re
        entry.require(isinstance(identity, str) and re.fullmatch(r'[0-9TZ-]+-[a-f0-9]{8}', identity), '无效任务编号')
        path = self.jobs_dir / identity
        entry.require(path.is_dir(), '任务不存在')
        return path

    def job(self, identity):
        path = self.job_path(identity)
        row = json.loads((path / 'job.json').read_text('utf8'))
        if row['status'] == 'running' and identity != self.active:
            row['status'] = 'interrupted'
            row['message'] = '工具已重启，未确认上次任务完成；请查看日志和构建锁后再试。'
        log = path / 'console.log'
        if log.is_file():
            with log.open('rb') as stream:
                stream.seek(max(0, log.stat().st_size - 48000))
                row['log'] = stream.read().decode('utf8', 'replace')
        return row

    def start(self, operation, request):
        entry.require(operation in ('check', 'build', 'publish-version'), '未知操作')
        environment, config = self.selection(request)
        review = self.review(request)
        if operation != 'publish-version':
            entry.require(not review['changes'], '所填版本与源码不同，请先预览并同步版本')
        else:
            entry.require(review['source'] == review['branch_head'], '历史提交只允许打包，不能同步新版本')
            entry.require(request.get('review_id') == review['review_id'], '请先预览版本差异')
            entry.require(request.get('confirm_publish') is True, '需明确确认提交并推送版本文件')
        with self.lock:
            entry.require(self.active is None, '已有任务正在进行')
            identity = datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ') + '-' + uuid.uuid4().hex[:8]
            path = self.jobs_dir / identity
            path.mkdir(parents=True)
            row = {'id': identity, 'status': 'running', 'operation': operation,
                   'environment': environment, 'scope': request['scope'], 'source': review['source'],
                   'branch': review['branch'], 'branch_head': review['branch_head'], 'historical': review['historical'],
                   'version': review['wanted']['display_version'], 'compatibility': review['wanted']['compatibility'],
                   'client_build': review['wanted']['client_build'], 'address': config['server_ip'],
                   'activity_content_url': config['activity_content_url'],
                   'address_profile': config.get('address_profile'),
                   'output': config['latest'], 'created': datetime.now().astimezone().isoformat(),
                   'message': '准备执行', 'artifacts': []}
            atomic_json(path / 'job.json', row)
            atomic_json(path / 'config.json', config)
            self.active = identity
        thread = threading.Thread(target=self.run_job, args=(path, row, config, request), daemon=True)
        thread.start()
        return row

    def run_job(self, path, row, config, request):
        log = path / 'console.log'
        try:
            if row['operation'] == 'publish-version':
                result = versions.publish(entry, self.repo, config, request, row['source'], request['review_id'], log)
                row['message'] = '版本已同步并正常推送，请重新预检后打包'
                row['result'] = result
                # Persist only after the reviewed source commit has been pushed.
                for environment in ('test', 'local', 'production'):
                    target = self.config_dir / (environment + '.json')
                    if target.is_file():
                        old = json.loads(target.read_text('utf-8-sig'))
                        for key in ('expected_version', 'expected_compatibility', 'expected_client_build'):
                            old[key] = config[key]
                        atomic_json(target, old)
            else:
                command = [sys.executable, '-u', str(Path(__file__).with_name('package-windows.py')),
                           '--config', str(path / 'config.json'), '--source', row['source']]
                if row['operation'] == 'check':
                    command.append('--check-only')
                with log.open('w', encoding='utf8') as stream:
                    # An argument array, never command text supplied by the browser.
                    process = subprocess.Popen(command, cwd=self.repo, stdout=stream, stderr=subprocess.STDOUT,
                                               env=dict(os.environ, PYTHONIOENCODING='utf-8'))
                    row['pid'] = process.pid
                    atomic_json(path / 'job.json', row)
                    code = process.wait()
                lines = log.read_text('utf8', errors='replace').splitlines()
                result = None
                for line in reversed(lines):
                    try:
                        result = json.loads(line)
                        break
                    except ValueError:
                        continue
                entry.require(code == 0 and isinstance(result, dict),
                              (result or {}).get('error', '任务失败，请查看完整日志'))
                row['result'] = result
                if row['operation'] == 'build':
                    receipt = Path(result['receipt'])
                    proof = json.loads(receipt.read_text('utf8'))
                    row['artifacts'] = proof['artifacts']
                    row['receipt'] = str(receipt)
                    row['output'] = str(receipt.parent / '交付')
                    row['message'] = '打包与自动验证完成；尚未安装、部署或真人联机验收'
                else:
                    row['message'] = '准备检查通过；尚未编译或生成安装包'
                # Destination defaults change only through the address-book default action.
            row['status'] = 'passed'
        except Exception as exc:
            row.update(status='failed', message=str(exc))
            with log.open('a', encoding='utf8') as stream:
                traceback.print_exc(file=stream)
        finally:
            row['finished'] = datetime.now().astimezone().isoformat()
            atomic_json(path / 'job.json', row)
            with self.lock:
                self.active = None

    def open_path(self, identity, kind):
        row = self.job(identity)
        entry.require(kind in ('output', 'log'), '未知目录类型')
        path = Path(row['output']) if kind == 'output' else self.job_path(identity)
        entry.require(path.is_dir(), '目录尚未生成')
        os.startfile(str(path))


def make_handler(app):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def send(self, code, data, content_type='application/json; charset=utf-8'):
            if not isinstance(data, bytes):
                data = json.dumps(data, ensure_ascii=False).encode('utf8')
            self.send_response(code)
            self.send_header('Content-Type', content_type)
            self.send_header('Content-Length', str(len(data)))
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Content-Security-Policy', "default-src 'self'; script-src 'self'; style-src 'self'; frame-ancestors 'none'; base-uri 'none'")
            self.end_headers()
            self.wfile.write(data)

        def trusted(self, mutation=False):
            entry.require(self.headers.get('Host') == app.origin.split('://', 1)[1], '非法主机地址')
            entry.require(self.headers.get('Sec-Fetch-Site', 'same-origin') in ('same-origin', 'none'), '拒绝跨站访问')
            if mutation:
                entry.require(self.headers.get('Origin') == app.origin, '拒绝跨站请求')
                entry.require(secrets.compare_digest(self.headers.get('X-QQT-CSRF', ''), app.token), '会话已失效，请刷新')
                entry.require(self.headers.get('Content-Type', '').split(';')[0] == 'application/json', '只接受 JSON')

        def do_GET(self):
            try:
                self.trusted()
                if self.path == '/api/health':
                    self.send(200, {'service': 'qqt-packaging', 'pid': os.getpid()})
                elif self.path == '/api/bootstrap':
                    self.send(200, app.bootstrap())
                elif self.path.startswith('/api/job/'):
                    self.send(200, app.job(self.path[len('/api/job/'):]))
                elif self.path == '/api/history':
                    self.send(200, app.history())
                elif self.path in ('/', '/app.js', '/style.css'):
                    filename = {'/': 'index.html', '/app.js': 'app.js', '/style.css': 'style.css'}[self.path]
                    mime = {'index.html': 'text/html', 'app.js': 'application/javascript', 'style.css': 'text/css'}[filename]
                    self.send(200, (WEB / filename).read_bytes(), mime + '; charset=utf-8')
                else:
                    self.send(404, {'error': '不存在'})
            except (ValueError, OSError, KeyError, subprocess.SubprocessError) as exc:
                self.send(400, {'error': str(exc)})

        def do_POST(self):
            try:
                size = int(self.headers.get('Content-Length', '0'))
                entry.require(0 < size <= 32768, '请求长度无效')
                payload = self.rfile.read(size)
                self.trusted(mutation=True)
                request = json.loads(payload)
                entry.require(isinstance(request, dict), '请求必须为对象')
                if self.path == '/api/branches':
                    self.send(200, app.branches(refresh=True))
                elif self.path == '/api/source':
                    self.send(200, app.source(request))
                elif self.path.startswith('/api/addresses/'):
                    self.send(200, app.address_action(self.path.rsplit('/', 1)[1], request))
                elif self.path == '/api/review':
                    result = app.review(request)
                    result.pop('changes')
                    self.send(200, result)
                elif self.path in ('/api/check', '/api/build', '/api/publish-version'):
                    self.send(202, app.start(self.path[5:], request))
                elif self.path == '/api/open':
                    app.open_path(request['id'], request['kind'])
                    self.send(200, {'ok': True})
                else:
                    self.send(404, {'error': '不存在'})
            except (ValueError, OSError, KeyError, subprocess.SubprocessError) as exc:
                self.send(400, {'error': str(exc)})
    return Handler


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config-directory', type=Path)
    parser.add_argument('--no-browser', action='store_true')
    args = parser.parse_args()
    config_dir = args.config_directory
    if config_dir is None:
        common = Path(entry.git(ROOT, 'rev-parse', '--path-format=absolute', '--git-common-dir'))
        config_dir = common.parent / 'outputs/windows-packaging'
    config_dir.mkdir(parents=True, exist_ok=True)
    lock = config_dir / 'page.lock'
    try:
        with page_guard(config_dir) as owned:
            previous = previous_page(lock) if lock.exists() else None
            if previous and page_responds(previous):
                if not args.no_browser:
                    webbrowser.open(previous['url'])
                print('打开已有打包页面：' + previous['url'], flush=True)
                return 0
            entry.require(owned, '已有打包页面正在启动或暂时无响应，请稍后重试。')
            if previous:
                entry.require(not process_running(previous.get('pid')),
                              '页面进程仍在运行但暂时无响应，请稍后重试。')
            recover_interrupted_jobs(config_dir)
            app = Application(config_dir)
            server = ThreadingHTTPServer(('127.0.0.1', 0), make_handler(app))
            app.origin = 'http://127.0.0.1:' + str(server.server_port)
            current = {'pid': os.getpid(), 'url': app.origin}
            try:
                atomic_json(lock, current)
                if previous:
                    print('已确认旧页面及打包子进程退出，自动恢复失效页面锁。', flush=True)
                print('QQTang 打包工具：' + app.origin, flush=True)
                print('保持此窗口开启。关闭页面不会终止已开始的打包；完成后再关闭此窗口。', flush=True)
                if not args.no_browser:
                    webbrowser.open(app.origin)
                server.serve_forever()
            except KeyboardInterrupt:
                pass
            finally:
                server.server_close()
                if lock.exists() and previous_page(lock) == current:
                    lock.unlink()
    except (OSError, ValueError, KeyError) as exc:
        print('打包页面未启动：' + str(exc), flush=True)
        return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
