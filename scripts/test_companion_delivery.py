"""Download access, compatibility gates and shared synchronization entry points."""
from contextlib import ExitStack
import hashlib
from pathlib import Path
import sys
import tempfile
import types
import unittest
from unittest.mock import patch
from fastapi import FastAPI
from fastapi.responses import RedirectResponse
from fastapi.testclient import TestClient
from scripts import test_combat_dev as base
from scripts import test_public_pages as public_tests

f=base.f
release=sys.modules[f.PACKAGE+'.companion_release']
downloads=f.load('routes_downloads')
sso_routes=f.load('routes_eve_sso')
menus=f.load('menus')
with patch.object(sys.modules[f.PACKAGE+'.config'],'JOBS_CONFIG_PATH',Path('/not-a-runtime-config'),create=True):
    jobs=f.load('jobs')
audit=types.ModuleType(f.PACKAGE+'.audit');audit.audit_log=lambda *a,**k:None
with patch.dict(sys.modules,{audit.__name__:audit}):admin=f.load('routes_admin_jobs')

class DeliveryTests(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory();self.addCleanup(self.tmp.cleanup)
        self.root=Path(self.tmp.name)
        self.stack=ExitStack();self.addCleanup(self.stack.close)
        self.stack.enter_context(patch.object(public_tests.public,'ROOT',self.root/'public'))
        self.stack.enter_context(patch.object(downloads,'require_login',return_value=None))
        self.stack.enter_context(patch.object(public_tests.routes,'require_login',return_value=None))
        app=FastAPI();app.include_router(downloads.router);app.include_router(public_tests.routes.router)
        self.client=TestClient(app)
    def test_public_page_is_shared_and_download_is_exact_asset(self):
        binary=self.root/release.FILENAME;binary.write_bytes(b'MZ-test-release')
        with patch.object(release,'BINARY',binary):
            pages=[self.client.get(path) for path in ('/downloads','/public/downloads')]
            self.assertTrue(all(r.status_code==200 for r in pages))
            self.assertEqual(pages[0].template.name,'downloads.html')
            self.assertEqual(pages[1].template.name,'downloads.html')
            self.assertIn('Read-only access to game logs.',pages[0].text)
            self.assertIn('/downloads/windows/'+release.FILENAME,pages[0].text)
            with patch.object(downloads,'require_login',return_value={'id':1,'username':'Admin','permissions':set()}):
                self.assertIn('Read-only access to game logs.',self.client.get('/downloads').text)
            result=self.client.get('/downloads/windows/'+release.FILENAME)
            self.assertEqual(result.status_code,200);self.assertEqual(result.content,b'MZ-test-release')
            self.assertIn('attachment',result.headers['content-disposition'])
            self.assertIn(release.FILENAME,result.headers['content-disposition'])
            self.assertEqual(self.client.get('/downloads/windows/config.json').status_code,404)
            self.assertEqual(self.client.get('/downloads/windows/EVEOSINT-Companion-019.exe').status_code,404)
        with patch.object(release,'BINARY',self.root/'missing.exe'):
            self.assertEqual(self.client.get('/downloads/windows/'+release.FILENAME).status_code,404)
    def test_menus_and_traffic_keep_downloads_distinct(self):
        with patch.object(menus,'fetch_visible_menu_items',return_value=[]):
            items=menus.build_top_menu({'permissions':set()},'downloads')
        self.assertEqual([(r['menu_key'],r['active']) for r in items],[('downloads',True)])
        page=self.client.get('/public').text
        self.assertIn('href="/public/downloads"',page)
        self.assertNotIn('href="/public/entities"',page)
        traffic=f.load('public_traffic')
        self.assertEqual(traffic.page_key('/public/downloads'),'/public/downloads')
    def test_version_gate_before_ingest_or_sso_and_logout_remains_available(self):
        app=FastAPI();app.include_router(base.routes.router);app.include_router(sso_routes.router)
        client=TestClient(app)
        with patch.object(base.routes,'active_collector',return_value=-1),patch.object(base.routes,'authorize_records') as authorize,patch.object(base.store,'receive') as write,patch.object(sso_routes.sso,'begin') as begin:
            for version in ('','019','020','021','garbage','999'):
                headers={'Authorization':'Bearer test',release.HEADER:version}
                for path in ('/collector/combat-events','/collector/death-summaries'):
                    response=client.post(path,content=b'ignored',headers=headers)
                    self.assertEqual(response.status_code,426)
                    self.assertEqual(response.json()['companion_version'],release.VERSION)
                    self.assertEqual(response.json()['download_url'],release.DOWNLOAD_PAGE)
                self.assertEqual(client.get('/collector/status',headers=headers).status_code,426)
                self.assertEqual(client.post('/collector/auth/start',json={},headers=headers).status_code,426)
                self.assertEqual(client.post('/collector/auth/poll',json={},headers=headers).status_code,426)
            write.assert_not_called();authorize.assert_not_called();begin.assert_not_called()
        with patch.object(sso_routes.sso,'session_owner',return_value=-1),patch.object(sso_routes.sso,'revoke_session') as revoke:
            self.assertEqual(client.post('/collector/auth/logout',headers={'Authorization':'Bearer old-session'}).status_code,200)
            revoke.assert_called_once_with('old-session')
        with patch.object(base.routes,'active_collector',return_value=None):
            self.assertEqual(client.post('/collector/combat-events',headers={release.HEADER:release.VERSION,'Authorization':'Bearer wrong'}).status_code,401)
    def test_manual_job_uses_daily_script_and_requires_run_permission(self):
        with patch.object(jobs,'_read_config_file',return_value={'jobs':[]}),patch.object(jobs,'_read_runtime_status',return_value={'running':False,'started_at':None}),patch.object(jobs,'_start_process',return_value=(True,'started')) as launch:
            job=jobs.get_job('synchronize_combat_logs')
            jobs.run_combat_support_job()
            self.assertEqual(Path(launch.call_args.args[1][1]).name,'recalculate_combat_support.py')
            self.assertEqual(job['type'],'combat_support')
        app=FastAPI();app.include_router(admin.router);client=TestClient(app)
        user={'id':1,'username':'Admin','permissions':{'admin.jobs.run'}}
        with patch.object(admin,'require_login',return_value=user),patch.object(admin,'require_permission_or_redirect',return_value=RedirectResponse('/login',302)),patch.object(admin,'run_combat_support_job') as launch:
            self.assertEqual(client.post('/admin/jobs/combat-support/run',follow_redirects=False).status_code,302)
            launch.assert_not_called()
        with patch.object(admin,'require_login',return_value=user),patch.object(admin,'require_permission_or_redirect',return_value=None),patch.object(admin,'list_jobs_with_logs',return_value=[dict(job,last_lines='')]):
            page=client.get('/admin/jobs')
            self.assertEqual(page.status_code,200)
            self.assertIn('action="/admin/jobs/combat-support/run"',page.text)
            self.assertIn('Synchronize combat logs',page.text)
        with patch.object(admin,'require_login',return_value=user),patch.object(admin,'require_permission_or_redirect',return_value=None),patch.object(admin,'run_combat_support_job',return_value=(True,'started')) as launch,patch.object(admin,'audit_log'):
            response=client.post('/admin/jobs/combat-support/run',follow_redirects=False)
            self.assertEqual(response.headers['location'],'/admin/jobs?success=job_started');launch.assert_called_once()

@unittest.skipUnless(base.DSN,'Requires disposable PostgreSQL socket')
class SynchronizationTests(unittest.TestCase):
    setUpClass=classmethod(base.PostgreSQLTests.setUpClass.__func__)
    setUp=base.PostgreSQLTests.setUp
    def test_whole_sync_lock_and_common_entry_point(self):
        support=f.load('combat_support')
        with base.store.connection() as conn,conn.cursor() as cur:
            cur.execute('SELECT pg_advisory_lock(17320617,2)')
            with patch.object(base.links,'refresh') as refresh,patch.object(support,'recalculate') as recalculate:
                with self.assertRaisesRegex(RuntimeError,'already running'):support.synchronize()
                refresh.assert_not_called();recalculate.assert_not_called()
        def matching(**kw):
            with base.store.connection() as other,other.cursor() as cur:
                cur.execute('SELECT pg_try_advisory_lock(17320617,2)')
                self.assertFalse(cur.fetchone()[0])
            return True
        with patch.object(base.links,'refresh',side_effect=matching) as refresh,patch.object(support,'recalculate',return_value={'scores':7}) as recalculate:
            self.assertEqual(support.synchronize(),{'scores':7})
            refresh.assert_called_once_with(force=True);recalculate.assert_called_once_with(None,None)
        with patch.object(support,'synchronize',return_value={'scores':7}) as sync:
            support._background();sync.assert_called_once();self.assertEqual(support.status()['status'],'finished')
        base.store.MAINTENANCE.touch()
        with patch.object(base.links,'refresh') as refresh:
            with self.assertRaises(base.store.Maintenance):support.synchronize()
            refresh.assert_not_called()
