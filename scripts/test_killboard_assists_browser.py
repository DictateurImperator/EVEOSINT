"""Exercise the shared character KB controls privately and through the public bridge.
Requires EVEOSINT_COMBAT_TEST_DSN pointing to a disposable /tmp PostgreSQL socket.
"""
from urllib.parse import urlsplit, parse_qs
from unittest.mock import patch
from starlette.requests import Request
from playwright.sync_api import sync_playwright, expect
from scripts.test_killboard_assists import AssistDatabaseTests, entities, base, f


def main():
    AssistDatabaseTests.setUpClass()
    case=AssistDatabaseTests();case.setUp()
    renderer=f.load('public_page_renderer');public=f.load('public_pages');filters=f.load('killmail_filters')
    policy={'killboard':{'enabled':True},'character':{'enabled':True,'tabs':['overview']}}
    calls=[]
    errors=[]
    def request(path):
        u=urlsplit(path)
        return Request(dict(type='http',method='GET',path=u.path,query_string=u.query.encode(),
            headers=[],scheme='http',server=('testserver',80)))
    def fragment(path):
        req=request(path)
        with base.store.connection() as conn:
            conn.set_session(readonly=True)
            with patch.object(entities,'_lookup_type_names',return_value={}),patch.object(entities,'_lookup_system_locations',return_value={}),patch.object(entities,'_add_entity_true_values'):
                rows,pagination=entities._character_killmails(conn,100,page=req.query_params.get('page',1),per_page=3,
                    filters=filters.killmail_filters_from_request(req))
        page=dict(character_id=100,include_assist=req.query_params.get('include_assist')=='1',
            killmail_participation=req.query_params.get('participation','both'),killmail_groups=entities._group_killmails_by_date(rows),
            killmail_pagination=pagination)
        return renderer.content('entity_killmails_fragment.html',dict(killmail_page=page))
    def respond(route):
        try:
            u=urlsplit(route.request.url)
            if u.path in ('/character/100','/public/character/100'):
                ctx=dict(profile=dict(entity_type='character',entity_id=100,name='Tester',subtitle='Character'),
                    profile_tab='killboard',request=request(u.path),error=None)
                html=renderer.content('entity_profile.html',ctx)
                if u.path.startswith('/public/'):
                    source=public.resolve('/character/100?tab=killboard')
                    html=public.sanitize(html,policy,source.source,interactive=True)
                    html=renderer.content('public_page.html',dict(snapshot_html=html,public_target=source,public_policy=policy,
                        public_site=True,show_app_layout=True))
                route.fulfill(status=200,content_type='text/html',body=html)
            elif u.path=='/public/read':
                query=parse_qs(u.query);path=query['path'][0]
                public.read_target(path,public.resolve(query['source'][0]))
                calls.append(path)
                route.fulfill(status=200,content_type='text/html',body=public.sanitize(fragment(path),policy,'/character/100?tab=killboard',interactive=True))
            elif u.path=='/api/character/100/killmails':
                calls.append(u.path+'?'+u.query)
                route.fulfill(status=200,content_type='text/html',body=fragment(u.path+'?'+u.query))
            else:
                route.fulfill(status=200,content_type='application/json',body='[]')
        except Exception as exc:
            errors.append(str(exc));route.fulfill(status=500,body='fixture error')
    try:
        with sync_playwright() as pw:
            browser=pw.chromium.launch(args=['--no-sandbox'])
            page=browser.new_page(viewport={'width':1600,'height':1000})
            page.route('http://testserver/**',respond)
            page.route('https://images.evetech.net/**',lambda route:route.abort())
            page.on('pageerror',lambda error:errors.append(str(error)))
            for path in ('/character/100?tab=killboard','/public/character/100?tab=killboard'):
                page.goto('http://testserver'+path)
                root=page.locator('#entity-killmails')
                box=root.locator('[data-killmail-include-assist]')
                expect(box).not_to_be_checked()
                expect(root.locator('.killmail-row-kill,.killmail-row-loss')).to_have_count(2)
                box.check()
                expect(root.locator('.killmail-row-defense-assist')).to_have_count(1)
                expect(box).to_be_checked()
                root.get_by_text('Next',exact=True).first.click()
                expect(root.locator('.killmail-row-assist')).to_have_count(2)
                expect(box).to_be_checked()
                assert 'include_assist=1' in calls[-1] and 'page=2' in calls[-1]
                page.locator('[data-killboard-filters]').evaluate("el=>el.dispatchEvent(new CustomEvent('killboard:apply',{detail:{params:new URLSearchParams()}}))")
                expect(root.locator('.killmail-row-loss')).to_have_count(1)
                expect(box).to_be_checked()
                box.uncheck()
                expect(root.locator('.killmail-row-kill,.killmail-row-loss')).to_have_count(2)
                expect(root.locator('.killmail-row-assist,.killmail-row-defense-assist')).to_have_count(0)
                expect(box).not_to_be_checked()
            assert not errors,errors
            browser.close()
    finally:
        case.doCleanups()
    print('Private/public shared checkbox, default off, assist colors, pagination and filter persistence: OK')


if __name__=='__main__':main()
