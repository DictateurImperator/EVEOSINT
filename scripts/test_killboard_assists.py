"""Opt-in character assists, using synthetic data on an explicit disposable PG socket."""
from datetime import datetime, timedelta, timezone
import json
import unittest
from unittest.mock import patch
import psycopg2
from scripts import test_combat_dev as base
from scripts.test_killmail_forensics import entities
from scripts.test_combat_healing import f

T = datetime(2026, 10, 20, 20, tzinfo=timezone.utc)


class AssistPolicyTests(unittest.TestCase):
    def test_default_and_request_parsing(self):
        from starlette.requests import Request
        filters = f.load('killmail_filters')
        self.assertFalse(entities._normalize_killmail_filters({})['include_assist'])
        req = Request(dict(type='http', query_string=b'include_assist=1', headers=[]))
        self.assertTrue(entities._normalize_killmail_filters(filters.killmail_filters_from_request(req))['include_assist'])
        with self.assertRaises(entities.EntityError):
            entities._normalize_killmail_filters({'include_assist': 'anything'})

    def test_public_link_accepts_assists_only_on_killboard_not_leaderboard(self):
        public = f.load('public_pages')
        target = public.resolve('/character/100?tab=killboard&include_assist=1')
        self.assertIn('include_assist=1', target.source)
        public.read_target('/api/character/100/killmails?include_assist=1&page=2', target)
        with self.assertRaises(ValueError):
            public.resolve('/leaderboard?include_assist=1')


@unittest.skipUnless(base.DSN, 'Requires explicit disposable PostgreSQL socket')
class AssistDatabaseTests(unittest.TestCase):
    setUpClass = classmethod(base.PostgreSQLTests.setUpClass.__func__)

    def setUp(self):
        base.PostgreSQLTests.setUp(self)
        with base.store.connection() as conn, conn.cursor() as cur:
            cur.execute('DROP SCHEMA IF EXISTS rawkm CASCADE; DROP SCHEMA IF EXISTS entities CASCADE; CREATE SCHEMA rawkm; CREATE SCHEMA entities')
            cur.execute('''CREATE TABLE entities.characters(character_id bigint PRIMARY KEY,name text);
                CREATE TABLE entities.corporations(corporation_id bigint PRIMARY KEY,name text,ticker text);
                CREATE TABLE entities.alliances(alliance_id bigint PRIMARY KEY,name text,ticker text);
                INSERT INTO entities.characters VALUES(100,'Tester'),(200,'Victim');
                INSERT INTO entities.corporations VALUES(10,'Logi Corp','LOGI'),(20,'Victim Corp','VIC');
                INSERT INTO entities.alliances VALUES(30,'Victim Alliance','V'),(40,'Logi Alliance','ALL');
                CREATE TABLE rawkm.killmails(killmail_id bigint,killmail_time timestamptz,solar_system_id bigint,
                    victim_ship_type_id bigint,victim_damage_taken int,victim_character_id bigint,
                    victim_corporation_id bigint,victim_alliance_id bigint,estimated_value_cents bigint,
                    PRIMARY KEY(killmail_id,killmail_time)) PARTITION BY RANGE(killmail_time);
                CREATE TABLE rawkm.killmails_2026_10 PARTITION OF rawkm.killmails
                    FOR VALUES FROM ('2026-10-01') TO ('2026-11-01');
                CREATE TABLE rawkm.killmail_attackers(killmail_id bigint,killmail_time timestamptz,
                    character_id bigint,corporation_id bigint,alliance_id bigint,ship_type_id bigint,
                    weapon_type_id bigint,damage_done int,final_blow boolean,attacker_index int)
                    PARTITION BY RANGE(killmail_time);
                CREATE TABLE rawkm.killmail_attackers_2026_10 PARTITION OF rawkm.killmail_attackers
                    FOR VALUES FROM ('2026-10-01') TO ('2026-11-01')''')
            for id in range(1, 10):
                cur.execute('INSERT INTO rawkm.killmails VALUES(%s,%s,30000142,587,5000,%s,20,30,10000)',
                            (id, T-timedelta(minutes=id), 100 if id==1 else 200))
            for id in (1, 2):
                cur.execute('INSERT INTO rawkm.killmail_attackers VALUES(%s,%s,100,10,40,588,589,100,true,0)', (id, T-timedelta(minutes=id)))
            for id, side, resource in [(1,'defense','healing'),(1,'attack','healing'),(2,'defense','healing'),
                    (2,'attack','healing'),(3,'defense','healing'),(3,'attack','capacitor'),(4,'defense','capacitor'),
                    (5,'attack','healing'),(6,'attack','capacitor'),(7,'attack','healing'),(8,'attack','capacitor')]:
                source = dict(name='Tester',corporation='LOGI',alliance='ALL',ship='Basilisk')
                if id!=6: source['character_id'] = 999 if id==7 else 100
                if id==8: source['name']='Stale name'
                cur.execute('INSERT INTO devencour.killmail_support(killmail_id,side,resource,supporter_key,amount,source) VALUES(%s,%s,%s,%s,100,%s::jsonb)',
                    (id,side,resource,'tester',json.dumps(source)))

    def entries(self, **filters):
        page = filters.pop('page', 1); per_page = filters.pop('per_page', 100)
        with base.store.connection() as conn:
            conn.set_session(readonly=True)
            return entities._filtered_entity_killmail_page_entries(conn,'character',100,page,per_page,
                entities._normalize_killmail_filters(filters))

    def test_opt_in_priority_identity_and_pagination(self):
        rows, *_ = self.entries()
        self.assertEqual([(side,id) for side,id,_ in rows], [('loss',1),('kill',2)])
        rows, *_ = self.entries(include_assist='1')
        self.assertEqual([(side,id) for side,id,_ in rows],
            [('loss',1),('kill',2),('defense_assist',3),('defense_assist',4),('assist',5),('assist',6),('assist',8)])
        first, more, *_ = self.entries(include_assist='1',per_page=3)
        second, more2, *_ = self.entries(include_assist='1',per_page=3,page=2)
        last, more3, *_ = self.entries(include_assist='1',per_page=3,page=3)
        self.assertTrue(more); self.assertTrue(more2); self.assertFalse(more3)
        self.assertEqual(first+second+last, rows)
        self.assertEqual([id for _,id,_ in self.entries(include_assist='1',participation='kills')[0]], [2,5,6,8])
        self.assertEqual([id for _,id,_ in self.entries(include_assist='1',participation='losses')[0]], [1,3,4])

    def test_filters_and_monthly_search_preserve_support(self):
        rows, *_ = self.entries(include_assist='1',scan_month='2026-10-01')
        self.assertEqual([id for _,id,_ in rows], [1,2,3,4,5,6,8])
        for monthly in ({}, {'scan_month':'2026-10-01'}):
            with self.subTest(monthly=monthly):
                self.assertEqual([id for _,id,_ in self.entries(include_assist='1',affiliation_corporation_ids=['10'],**monthly)[0]], [2,3,4,5,6,8])
                self.assertEqual([id for _,id,_ in self.entries(include_assist='1',affiliation_alliance_ids=['30'],**monthly)[0]], [1])
                self.assertEqual(self.entries(include_assist='1',date_from='2026-10-21',**monthly)[0], [])

    def test_visible_page_hydration_excludes_assists_from_true_isk_credit(self):
        with base.store.connection() as conn:
            conn.set_session(readonly=True)
            with patch.object(entities,'_lookup_type_names',return_value={}), patch.object(entities,'_lookup_system_locations',return_value={}), patch.object(entities,'_add_entity_true_values') as credit:
                rows, pagination = entities._character_killmails(conn,100,filters={'include_assist':'1'})
        self.assertEqual([r['killmail_id'] for r in rows], [1,2,3,4,5,6,8])
        self.assertEqual([r['killmail_id'] for r in credit.call_args.args[3]], [1,2])
        self.assertEqual(rows[3]['support'], dict(healing_hp=0,capacitor_gj=100,ship='Basilisk'))
        self.assertFalse(pagination['has_next'])
        renderer=f.load('public_page_renderer')
        html=renderer.content('entity_killmails_fragment.html',dict(killmail_page=dict(character_id=100,include_assist=True,
            killmail_groups=entities._group_killmails_by_date(rows),killmail_pagination=pagination)))
        self.assertEqual(html.count('class="killmail-row-loss"'),1)
        self.assertEqual(html.count('class="killmail-row-kill"'),1)
        self.assertEqual(html.count('class="killmail-row-defense-assist"'),2)
        self.assertEqual(html.count('class="killmail-row-assist"'),3)
        self.assertIn('100 GJ',html)
        self.assertNotIn('Lost ship</span>\n              </td>\n              <td>\n',html.split('Kill assist')[1])

    def test_missing_support_table_keeps_official_results(self):
        with base.store.connection() as conn,conn.cursor() as cur:
            cur.execute('DROP TABLE devencour.killmail_support')
        self.assertEqual([id for _,id,_ in self.entries(include_assist='1')[0]], [1,2])


if __name__ == '__main__':
    unittest.main()
