"""Synthetic healing observations only. No game logs or production access."""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
from scripts.test_combat_timeline import store
from scripts import test_killmail_forensics as f

healing=f.load('combat_healing')
TIME=datetime(2026,10,20,20,0,tzinfo=timezone.utc)


def char(cid,name):
    return f.entities._entity_ref('character',cid,name)


def km():
    ship=f.entities._killmail_type_ref(587,'Rifter','ship',64)
    return dict(killmail_id=123,killmail_time=TIME,killmail_hash='test',date_label='2026-10-20 20:00:00 UTC',
        victim=dict(character=char(100,'Victim'),damage_taken=5000),victim_ship=ship,
        attackers=[dict(character=char(200,'Attacker'),ship=ship,damage_done=4900,damage_percent_value=98,attacker_index=0),
                   dict(character=char(201,'Logi'),ship=ship,damage_done=100,damage_percent_value=2,attacker_index=1)],
        attackers_count=2,location={},fitting_sections=[],fitting_bands=[],slot_layout={},items=[],dropped_items=[],destroyed_items=[],
        total_attacker_damage=5000,final_blow=None,top_damage=None,value_label='1 M',value_title='1,000,000 ISK',inventory_value_totals={})


def event(n=1,at=None,kind='shield_in',amount=100,observer='Victim',source=None,target=None):
    return dict(event_id=hashlib.sha256(str(n).encode()).hexdigest(),occurred_at=(at or TIME-timedelta(seconds=30)).strftime('%Y-%m-%dT%H:%M:%SZ'),
        kind=kind,amount=amount,observer=observer,source=source or dict(name='Logi',character_id=201),target=target or dict(name='Victim',character_id=100),weapon='Remote Shield Booster')


class HealingTests(unittest.TestCase):
    def test_exact_30_minute_window_and_no_post_death_heals(self):
        rows=healing.collect(km(),[event(1,TIME-timedelta(minutes=30)),event(2,TIME),event(3,TIME-timedelta(minutes=30,seconds=1)),event(4,TIME+timedelta(seconds=1))])
        self.assertEqual(len(rows),1);self.assertEqual(rows[0]['total'],200)

    def test_sender_receiver_deduplicate_without_dropping_identical_cycles(self):
        a=event(1);b=event(2,kind='shield_out',observer='Logi');c=event(3)
        rows=healing.collect(km(),[a,b,c,deepcopy(a)])
        self.assertEqual(rows[0]['total'],200)
        self.assertEqual(rows[0]['percent'],100)

    def test_only_victim_healing_counts_and_zero_capacitor_excluded(self):
        rows=healing.collect(km(),[event(1,kind='armor_out',amount=80,observer='Logi',target=dict(name='Attacker',character_id=200)),
            event(2,kind='hull_in',amount=20),event(3,amount=0),event(4,kind='capacitor_in',amount=900),
            event(5,target=dict(name='Unrelated',character_id=999)),event(6,target=dict(name='Logi',character_id=201))])
        self.assertEqual(rows[0]['total'],20);self.assertEqual(rows[0]['armor'],0);self.assertEqual(rows[0]['hull'],20)
        self.assertEqual({r['side'] for r in rows[0]['recipients']},{'Victim'})

    def test_lookup_by_name_when_peer_id_missing_and_never_substitute_conflicting_id(self):
        rows=healing.collect(km(),[event(1,target=dict(name='victim')),event(2,target=dict(name='Victim',character_id=999))])
        self.assertEqual(rows[0]['total'],100)

    def test_missing_observations_leave_original_km_template_unchanged(self):
        renderer=f.load('public_page_renderer')
        html=renderer.content('killmail_detail.html',dict(combat_debug=True,killmail=km(),error=None,healers=[]))
        self.assertNotIn('aria-label="Healing participants"',html)
        self.assertIn('id="attackers-list"',html)

    def test_healer_template_uses_attacker_style_english_badge_and_escapes_names(self):
        rows=healing.enrich(km(),healing.collect(km(),[event()]))
        rows[0]['character']=dict(name='<script>bad()</script>')
        renderer=f.load('public_page_renderer')
        html=renderer.content('killmail_detail.html',dict(combat_debug=True,killmail=km(),error=None,healers=rows))
        self.assertIn('attacker-row healer-row',html)
        self.assertIn('Top Healer',html)
        self.assertNotIn('30 minutes before destruction',html)
        self.assertIn('&lt;script&gt;bad()&lt;/script&gt;',html)
        self.assertIn('100 HP',html)
        self.assertLess(html.index('aria-label="Healing participants"'),html.index('Victim & fitting'))


    def test_outside_km_healer_gets_portrait_ship_corporation_and_alliance(self):
        source=dict(name='Outside Logi',ship='Test Logi Ship',corporation='LOGI',alliance='ALLY')
        rows=healing.collect(km(),[event(source=source)])
        class Connection:
            def __init__(self): self.readonly=False;self.sql=''
            def set_session(self,readonly): self.readonly=readonly
            def __enter__(self): return self
            def __exit__(self,*args): pass
            def cursor(self): return self
            def execute(self,sql,params): self.sql=sql
            def close(self): pass
            def rollback(self): pass
            def fetchall(self):
                if 'entities.characters' in self.sql: return [(301,'Outside Logi',None)]
                if 'sde_types' in self.sql: return [(302,'Test Logi Ship',None)]
                if 'entities.corporations' in self.sql: return [(303,'Test Corporation','LOGI')]
                return [(304,'Test Alliance','ALLY')]
        conn=Connection()
        with patch.object(healing,'db',return_value=conn): row=healing.enrich(km(),rows)[0]
        self.assertTrue(conn.readonly)
        self.assertIn('/characters/301/portrait',row['character']['image_url'])
        self.assertEqual(row['character']['url'],'/character/301')
        self.assertIn('/types/302/icon',row['ships'][0]['image_url'])
        self.assertEqual(row['corporation']['url'],'/corporation/303')
        self.assertEqual(row['alliance']['url'],'/alliance/304')
        html=f.load('public_page_renderer').content('killmail_healers.html',dict(healers=[row]))
        self.assertIn('/characters/301/portrait',html)
        self.assertIn('/types/302/icon',html)
        self.assertIn('100 HP',html)
        self.assertNotIn('To:',html)

    def test_standard_killmail_shows_recorded_support_and_activity(self):
        mail=km();mail['recorded_activity']=dict(damage_hp=12345,healing_hp=100,capacitor_gj=90)
        rows=healing.enrich(mail,healing.collect(mail,[event()]))
        html=f.load('public_page_renderer').content('killmail_detail.html',dict(killmail=mail,error=None,
            healers=rows,batteries=rows,assists=rows,battery_assists=rows))
        self.assertEqual(html.count('data-healing="1"'),4)
        self.assertIn('aria-label="Victim recorded activity"',html)
        self.assertIn('12,345',html)
        self.assertNotIn('>TEST<',html)
        self.assertIn('id="attackers-list"',html)

    def test_metadata_failure_keeps_healing_visible(self):
        rows=healing.collect(km(),[event(source=dict(name='Outside Logi',ship='Test Logi Ship'))])
        with patch.object(healing,'db',side_effect=RuntimeError('lookup unavailable')):
            row=healing.enrich(km(),rows)[0]
        html=f.load('public_page_renderer').content('killmail_healers.html',dict(healers=[row]))
        self.assertIn('Outside Logi',html)
        self.assertIn('100 HP',html)
        self.assertIn('Test Logi Ship',html)


class SharedKillmailRouteTests(unittest.TestCase):
    def setUp(self):
        import ast
        from fastapi import APIRouter, Request
        from fastapi.responses import HTMLResponse
        from unittest.mock import Mock
        source = f.ROOT / 'web/app/routes_entities.py'
        module = ast.parse(source.read_text())
        module.body = [node for node in module.body if isinstance(node, ast.FunctionDef) and node.name == 'kill_profile']
        self.mail = km()
        self.rows = healing.enrich(self.mail, healing.collect(self.mail, [event()]))
        self.ns = dict(__name__=f.PACKAGE+'.routes_entities', __package__=f.PACKAGE,
            router=APIRouter(), Request=Request, HTMLResponse=HTMLResponse,
            EntityError=f.entities.EntityError, templates=f.templates,
            get_killmail_detail=Mock(return_value=self.mail), require_login=lambda request: None,
            app_context=lambda **kwargs: dict(kwargs, show_app_layout=False),
            get_killmail_location_previews=lambda location: {})
        exec(compile(module, str(source), 'exec'), self.ns)
        self.request = Request(dict(type='http', method='GET', path='/kill/123', headers=[],
            query_string=b'', scheme='http', server=('testserver',80)))

    def support(self, mail):
        mail['recorded_activity'] = dict(damage_hp=12345, healing_hp=100, capacitor_gj=90)
        return dict(healers=self.rows, batteries=self.rows, assists=self.rows, battery_assists=self.rows)

    def test_shared_handler_loads_support_once_without_mutating_official_km(self):
        with patch.object(healing, 'get_support', side_effect=self.support) as support:
            response = self.ns['kill_profile'](self.request, 123)
        self.assertEqual(response.status_code, 200)
        support.assert_called_once()
        self.assertNotIn('recorded_activity', self.mail)
        self.assertIn('recorded_activity', response.context['killmail'])
        self.assertEqual(response.body.count(b'data-healing="1"'), 4)
        self.assertIn(b'12,345 HP', response.body)
        self.assertNotIn(b'>TEST<', response.body)

    def test_public_gateway_reuses_same_handler_and_support_panels(self):
        import sys
        from types import ModuleType
        renderer = f.load('public_page_renderer')
        public = f.load('public_pages')
        modules = {f.PACKAGE+'.'+name: ModuleType(f.PACKAGE+'.'+name)
            for name in ('routes_entities','routes_home','routes_superintel','routes_admin_rankings')}
        modules[f.PACKAGE+'.routes_entities'].kill_profile = self.ns['kill_profile']
        with patch.dict(sys.modules, modules), patch.object(healing, 'get_support', side_effect=self.support) as support:
            html = renderer.render(self.request, public.resolve('/kill/123'))
        support.assert_called_once()
        visible = public.sanitize(html, {'killboard': {'enabled': True}}, '/kill/123', interactive=True)
        self.assertEqual(visible.count('data-healing="1"'), 4)
        self.assertIn('Logi', visible)
        self.assertIn('100 HP', visible)
        self.assertIn('12,345 HP', visible)
        self.assertIn('aria-label="Victim recorded activity"', visible)
        self.assertNotIn('>TEST<', visible)
        self.assertNotIn('recorded_activity', self.mail)


if __name__=='__main__':unittest.main()
