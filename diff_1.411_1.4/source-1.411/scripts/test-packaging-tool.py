"""Offline integration tests using disposable repositories, never game builds."""
import importlib.util
import json
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import threading
import time
import unittest
from unittest.mock import patch
import urllib.request
import urllib.error
import uuid

spec=importlib.util.spec_from_file_location('packaging_tool',Path(__file__).with_name('packaging-tool.py'))
tool=importlib.util.module_from_spec(spec);spec.loader.exec_module(tool)
entry,versions=tool.entry,tool.versions
real_backend=entry.load_backend(tool.ROOT)


class PageTests(unittest.TestCase):
    def setUp(self):
        self.root=Path.cwd()/'.cache/qqt-page-tests'/uuid.uuid4().hex[:10]
        self.root.mkdir(parents=True)
        self.repo=self.root/'source';self.repo.mkdir()
        self.remote=self.root/'remote.git'
        self.git('init');self.git('config','user.name','Fixture');self.git('config','user.email','fixture@example.invalid')
        files={'VERSION':'1.3.0.0\n','CLIENT_BUILD':'2\n',
               'internal/launchercompat/version.go':'package launchercompat\nconst CurrentVersion uint32 = 8\n'
                                                   'const DefaultUpdateMessage = "请下载并安装 1.3 客户端"\n',
               'native/qqt-features/display_build.h':'inline constexpr wchar_t kWindowTitle[] = L"\\u5802v1.3";\n',
               'README.txt':'base\n'}
        for name in ('server-directory-local-ui','server-directory-local-ui-linux-amd64','server-directory-local-ui-linux-arm64'):
            files['configs/'+name+'.json']=json.dumps({'client_compatibility':{
                'minimum_launcher_version':8,'update_message':'请下载并安装 1.3 客户端'},'untouched':'yes'},ensure_ascii=False)
        for launcher in ('Client', 'Server'):
            root = 'cmd/qqt-launcher-wpf/' + launcher
            files[root + '/Properties/AssemblyInfo.cs'] = (
                '[assembly: AssemblyVersion("1.3.0.0")]\n'
                '[assembly: AssemblyFileVersion("1.3.0.0")]\n'
                '[assembly: AssemblyInformationalVersion("v1.3")]\n')
            files[root + '/MainWindow.xaml'] = '<Window\n    Title="堂屿旧梦 v1.3" />\n'
        for name,text in files.items():
            p=self.repo/name;p.parent.mkdir(parents=True,exist_ok=True);p.write_text(text,encoding='utf8')
        self.git('add','.');self.git('commit','-m','base');self.old=self.git('rev-parse','HEAD')
        self.git('branch','-M','dev/dev_1.3');self.git('branch','main')
        (self.repo/'README.txt').write_text('latest\n');self.git('add','.');self.git('commit','-m','latest')
        self.head=self.git('rev-parse','HEAD')
        subprocess.check_output(['git','init','--bare',str(self.remote)],stderr=subprocess.PIPE)
        self.git('remote','add','origin',str(self.remote));self.git('push','origin','--all')
        self.config_dir=self.root/'config';self.config_dir.mkdir()
        base={'source_path':str(self.repo),'source_branch':'dev/dev_1.3','latest':str(self.root/'output'),
              'server_ip':'152.136.174.65','release_channel':'test'}
        for environment,address in [('test','152.136.174.65'),('local','127.0.0.1')]:
            (self.config_dir/(environment+'.json')).write_text(json.dumps(dict(base,server_ip=address)),encoding='utf8')
        self.origin_patch=patch.object(real_backend,'TEAM',str(self.remote));self.origin_patch.start()
        self.loader_patch=patch.object(entry,'load_backend',return_value=real_backend);self.loader_patch.start()
        self.app=tool.Application(self.config_dir)

    def tearDown(self):
        self.loader_patch.stop();self.origin_patch.stop()
        def retry(fn,path,exc):
            Path(path).chmod(stat.S_IWRITE)
            for i in range(8):
                try:fn(path);return
                except PermissionError:
                    if i==7:raise
                    time.sleep(.08)
        assert self.root.resolve().is_relative_to((Path.cwd()/'.cache/qqt-page-tests').resolve())
        shutil.rmtree(self.root,onerror=retry)

    def git(self,*args):return entry.git(self.repo,*args)
    def request(self,**kw):
        return dict({'branch':'dev/dev_1.3','branch_head':self.head,'source':self.head,
                     'version':'v1.3','compatibility':8,'client_build':2,'environment':'test',
                     'address':'152.136.174.65','scope':'paired'},**kw)

    def test_display_version_preserves_patch_and_revision(self):
        for numeric, display in [('1.4.0.0', 'v1.4'), ('1.0.0.0', 'v1.0'),
                                 ('1.4.1.0', 'v1.4.1'), ('1.4.0.1', 'v1.4.0.1')]:
            wanted = versions.request_values(dict(version=numeric, compatibility=12, client_build=1))
            self.assertEqual((wanted['version'], wanted['display_version']), (numeric, display))

    def test_unchanged_versions_have_no_artificial_diff(self):
        self.assertEqual(self.app.review(self.request())['diff'],'')
        review=self.app.review(self.request(version='v1.4',compatibility=9,client_build=3))
        self.assertEqual(set(review['changes']),set(versions.FILES))
        self.assertIn('v1.4',review['changes']['native/qqt-features/display_build.h'])
        self.assertIn('请下载并安装 1.4 客户端', review['changes']['internal/launchercompat/version.go'])
        for name in versions.FILES:
            if name.endswith('.json'):
                value=json.loads(review['changes'][name]);self.assertEqual(value['client_compatibility']['minimum_launcher_version'],9);self.assertEqual(value['untouched'],'yes')
                self.assertEqual(value['client_compatibility']['update_message'], '请下载并安装 1.4 客户端')
            elif name.endswith('AssemblyInfo.cs'):
                self.assertEqual(review['changes'][name].count('"1.4.0.0"'), 2)
                self.assertIn('AssemblyInformationalVersion("v1.4")', review['changes'][name])
            elif name.endswith('MainWindow.xaml'):
                self.assertIn('Title="堂屿旧梦 v1.4"', review['changes'][name])

    def test_address_book_retains_defaults_until_explicit_default_action(self):
        before={p.name:p.read_bytes() for p in self.config_dir.glob('*.json')}
        self.app.bootstrap()
        result=self.app.address_action('save',dict(environment='production',name='新正式服',
            address='45.125.46.183',activity_content_url='http://45.125.46.183:18100/content/activities',
            notes='远程桌面 45.125.46.183:33891；游戏沿用原端口'))
        saved=result['saved']
        self.assertEqual(result['profiles']['production']['address'],'180.188.24.87')
        self.assertFalse((self.config_dir/'production.json').exists())
        selected=self.request(environment='production',address=saved['address'],address_id=saved['id'],
                              activity_content_url=saved['activity_content_url'])
        _,cfg=self.app.selection(selected)
        self.assertEqual(cfg['address_profile']['notes'],saved['notes'])
        self.assertEqual(cfg['activity_content_url'],saved['activity_content_url'])
        # A successful check uses the selected destination but must not persist it as a default.
        path=self.root/'check-job';path.mkdir()
        row=dict(id='check-job',operation='check',environment='production',status='running',source=self.head)
        def completed(*args,**kw):
            kw['stdout'].write('{"status":"ready_to_package"}\n');kw['stdout'].flush()
            from types import SimpleNamespace
            return SimpleNamespace(pid=123,wait=lambda:0)
        with patch.object(tool.subprocess,'Popen',side_effect=completed):
            self.app.run_job(path,row,cfg,selected)
        self.assertEqual(row['status'],'passed')
        self.assertFalse((self.config_dir/'production.json').exists())
        for name,content in before.items():self.assertEqual((self.config_dir/name).read_bytes(),content)
        changed=self.app.address_action('default',{'id':saved['id']})
        self.assertEqual(changed['profiles']['production']['address'],'45.125.46.183')
        self.assertEqual(changed['profiles']['production']['activity_content_url'],saved['activity_content_url'])
        again=tool.Application(self.config_dir)
        self.assertEqual(again.profiles()['production']['address'],'45.125.46.183')
        edited=self.app.address_action('save',dict(saved,address='45.125.46.184',
                    activity_content_url='https://cdn.example.invalid/content/activities'))
        self.assertEqual(edited['profiles']['production']['address'],'45.125.46.183')
        self.assertEqual(edited['profiles']['production']['activity_content_url'],saved['activity_content_url'])

    def test_address_validation_scope_and_delete(self):
        for fields in ({'address':'45.125.46.183:33891'},
                       {'activity_content_url':'http://user:secret@example.invalid/a'},
                       {'activity_content_url':'file:///C:/private'},
                       {'activity_content_url':'http://example.invalid:bad/a'},
                       {'activity_content_url':'http://example.invalid/a?token=private'}):
            req=dict(environment='production',name='new',address='45.125.46.183',
                     activity_content_url='http://45.125.46.183:18100/content/activities')
            req.update(fields)
            with self.assertRaises(ValueError):self.app.address_action('save',req)
        result=self.app.address_action('save',dict(environment='test',name='other test',address='203.0.113.5',
                                  activity_content_url='https://cdn.example.invalid/content/activities'))
        row=result['saved']
        with self.assertRaises(ValueError):self.app.selection(self.request(environment='production',
                                               address='203.0.113.5',address_id=row['id']))
        self.app.address_action('delete',{'id':row['id']})
        self.assertNotIn(row['id'],[x['id'] for x in self.app.bootstrap()['address_book']['entries']])
        with self.assertRaises(ValueError):self.app.address_action('delete',{'id':'test-original'})

    def test_input_limits_and_no_compatibility_downgrade(self):
        for bad in ('v1.3;echo bad','1','v1.3.1.1.1','v999999.1'):
            with self.assertRaises(ValueError):versions.request_values(self.request(version=bad))
        for key,value in [('compatibility',True),('compatibility',0),('client_build',100)]:
            with self.assertRaises(ValueError):versions.request_values(self.request(**{key:value}))
        with self.assertRaises(ValueError):self.app.review(self.request(compatibility=7))

    def test_branch_and_history_selection_do_not_touch_development_files(self):
        (self.repo/'local-note.txt').write_text('private draft')
        before=self.git('status','--porcelain');head=self.git('rev-parse','HEAD')
        latest=self.app.source({'branch':'dev/dev_1.3'});self.assertEqual(latest['source'],self.head)
        old=self.app.source({'branch':'dev/dev_1.3','commit':self.old});self.assertTrue(old['historical'])
        main=self.app.source({'branch':'main'});self.assertEqual(main['source'],self.old)
        with self.assertRaises(ValueError):self.app.source({'branch':'main','commit':self.head})
        self.assertEqual(self.git('rev-parse','HEAD'),head);self.assertEqual(self.git('status','--porcelain'),before)
        self.assertEqual(len(self.app.branches(refresh=True)),2)

    def test_all_nine_environment_component_combinations(self):
        for environment,address in [('test','152.136.174.65'),('local','127.0.0.1'),('production','203.0.113.17')]:
            for scope in ('paired','client','server'):
                _,c=self.app.selection(self.request(environment=environment,address=address,scope=scope))
                self.assertEqual(c['source_branch_head'],self.head)
                self.assertEqual(real_backend.package_kinds(c),{'paired':('Client','Server'),'client':('Client',),'server':('Server',)}[scope])
                self.assertEqual(c['release_channel'],'test' if environment=='test' else 'default')
        for req in (self.request(environment='production'),self.request(environment='local'),self.request(address=''),self.request(scope='shell')):
            with self.assertRaises(ValueError):self.app.selection(req)

    def test_publishing_only_version_files_preserves_foreign_staged_changes(self):
        (self.repo/'foreign.txt').write_text('unfinished');self.git('add','foreign.txt')
        staged=self.git('diff','--cached');status=self.git('status','--porcelain')
        req=self.request(version='v1.4',compatibility=9,client_build=3)
        review=self.app.review(req);_,config=self.app.selection(req)
        with entry.safe_git_environment(self.repo),patch.object(real_backend,'git',side_effect=lambda repo,*args:entry.git(repo,*args)):
            result=versions.publish(entry,self.repo,config,req,self.head,review['review_id'],self.root/'version.log')
        self.assertNotEqual(result['source'],self.head)
        self.assertEqual(self.git('rev-parse','HEAD'),self.head)
        self.assertEqual(self.git('status','--porcelain'),status);self.assertEqual(self.git('diff','--cached'),staged)
        changed=set(self.git('diff-tree','--no-commit-id','--name-only','-r',result['source']).splitlines())
        self.assertEqual(changed,set(versions.FILES))
        self.assertEqual(self.git('ls-remote','origin','refs/heads/dev/dev_1.3').split()[0],result['source'])

    def test_historical_publish_rejected_and_wrong_review_rejected(self):
        req=self.request(source=self.old,version='v1.4')
        with self.assertRaises(ValueError):self.app.start('publish-version',dict(req,review_id='bad',confirm_publish=True))
        self.assertFalse(self.app.jobs_dir.exists())

    def test_remote_pin_and_historical_ancestry_are_both_enforced(self):
        cfg={'source_branch':'dev/dev_1.3','source_branch_head':self.head}
        with patch.object(real_backend,'git',side_effect=lambda repo,*args:entry.git(repo,*args)):
            self.assertEqual(real_backend.assert_remote(self.repo,self.old,cfg),'refs/heads/dev/dev_1.3')
            with self.assertRaises(ValueError):real_backend.assert_remote(self.repo,self.old,dict(cfg,source_branch_head=self.old))

    def test_http_csrf_host_boundary_and_invalid_job_paths(self):
        server=tool.ThreadingHTTPServer(('127.0.0.1',0),tool.make_handler(self.app));self.app.origin='http://127.0.0.1:'+str(server.server_port)
        thread=threading.Thread(target=server.serve_forever,daemon=True);thread.start()
        try:
            with patch.object(self.app,'bootstrap',side_effect=AssertionError('health must not inspect Git')):
                health=json.load(urllib.request.urlopen(self.app.origin+'/api/health'))
                self.assertEqual(health,{'service':'qqt-packaging','pid':tool.os.getpid()})
            data=json.load(urllib.request.urlopen(self.app.origin+'/api/bootstrap'));self.assertEqual(data['csrf'],self.app.token)
            for headers in ({'Content-Type':'application/json'},{'Content-Type':'application/json','Origin':'https://outside.invalid','X-QQT-CSRF':self.app.token}):
                req=urllib.request.Request(self.app.origin+'/api/check',data=b'{}',headers=headers)
                with self.assertRaises(urllib.error.HTTPError):urllib.request.urlopen(req)
            req=urllib.request.Request(self.app.origin+'/',headers={'Host':'outside.invalid'})
            with self.assertRaises(urllib.error.HTTPError):urllib.request.urlopen(req)
            with self.assertRaises(ValueError):self.app.job_path('../escape')
        finally:server.shutdown();server.server_close();thread.join()

    def page_command(self):
        # Bootstrap reads this disposable repository; it never contacts origin.
        self.git('remote','set-url','origin','git@github.com:qqtang-dev-team/qqtang-dev.git')
        return [sys.executable,'-X','utf8','-u',str(Path(tool.__file__)),
                '--no-browser','--config-directory',str(self.config_dir)]

    def wait_for_page(self,process,previous=None):
        deadline=time.monotonic()+12
        while time.monotonic()<deadline:
            self.assertIsNone(process.poll(),'page exited before listening')
            try:
                row=json.loads((self.config_dir/'page.lock').read_text('utf8'))
                if row!=previous:
                    with urllib.request.urlopen(row['url']+'/',timeout=.3) as response:
                        self.assertEqual(response.status,200)
                    return row
            except (OSError,ValueError):
                pass
            time.sleep(.05)
        self.fail('page did not start')

    def test_forced_exit_recovers_lock_and_interrupted_job_then_reuses_page(self):
        command=self.page_command()
        first=subprocess.Popen(command,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        try:
            old=self.wait_for_page(first)
        finally:
            first.kill();first.wait(timeout=5)
        path=self.config_dir/'page-jobs'/'interrupted'/'job.json';path.parent.mkdir(parents=True)
        tool.atomic_json(path,{'status':'running','pid':first.pid,'message':'old'})
        second=subprocess.Popen(command,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        try:
            current=self.wait_for_page(second,old)
            self.assertNotEqual(current['pid'],old['pid'])
            self.assertEqual(json.loads(path.read_text('utf8'))['status'],'interrupted')
            duplicate=subprocess.run(command,capture_output=True,text=True,encoding='utf8',timeout=15)
            self.assertEqual(duplicate.returncode,0,duplicate.stdout+duplicate.stderr)
            self.assertIn(current['url'],duplicate.stdout)
            self.assertEqual(json.loads((self.config_dir/'page.lock').read_text('utf8')),current)
            self.assertIsNone(second.poll())
        finally:
            second.kill();second.wait(timeout=5)

    def test_live_page_pid_without_response_is_not_replaced(self):
        lock=self.config_dir/'page.lock'
        old={'pid':tool.os.getpid(),'url':'http://127.0.0.1:0'}
        tool.atomic_json(lock,old)
        result=subprocess.run(self.page_command(),capture_output=True,text=True,encoding='utf8',timeout=12)
        self.assertEqual(result.returncode,1)
        self.assertIn('页面进程仍在运行',result.stdout)
        self.assertEqual(json.loads(lock.read_text('utf8')),old)

    def test_live_orphan_build_blocks_recovery_even_when_page_lock_is_missing(self):
        worker=subprocess.Popen([sys.executable,'-c','import time; time.sleep(30)'])
        path=self.config_dir/'page-jobs'/'orphan'/'job.json';path.parent.mkdir(parents=True)
        row={'status':'running','pid':worker.pid}
        tool.atomic_json(path,row)
        try:
            result=subprocess.run(self.page_command(),capture_output=True,text=True,encoding='utf8',timeout=12)
            self.assertEqual(result.returncode,1)
            self.assertIn('打包子进程仍在运行',result.stdout)
            self.assertEqual(json.loads(path.read_text('utf8')),row)
            self.assertFalse((self.config_dir/'page.lock').exists())
        finally:
            worker.kill();worker.wait(timeout=5)

    def test_process_probe_detects_live_and_exited_process(self):
        worker=subprocess.Popen([sys.executable,'-c','pass'])
        self.assertTrue(tool.process_running(tool.os.getpid()))
        worker.wait(timeout=5)
        self.assertFalse(tool.process_running(worker.pid))


if __name__=='__main__':unittest.main()
