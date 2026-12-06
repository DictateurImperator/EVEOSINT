"""Offline CCP identity checks and isolated PostgreSQL collector authorization."""
import asyncio
import base64
import hashlib
import json
import os
import secrets
import sys
import time
import types
import unittest
from urllib.parse import parse_qs,urlsplit
from unittest.mock import patch

import jwt
from cryptography.hazmat.primitives.asymmetric import rsa
from fastapi import FastAPI
from fastapi.testclient import TestClient
from starlette.requests import Request
from starlette.responses import Response
from scripts import test_combat_dev as base

sso=sys.modules[base.f.PACKAGE+'.eve_sso']
auth_routes=base.f.load('routes_eve_sso')

class JWTTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.key=rsa.generate_private_key(public_exponent=65537,key_size=2048)
    def claims(self):
        return dict(exp=int(time.time())+600,iat=int(time.time()),iss='https://login.eveonline.com',
                    aud=[sso.CLIENT_ID,'EVE Online'],sub='CHARACTER:EVE:123',name='Test Pilot',owner='owner-hash')
    def verify(self,claims):
        token=jwt.encode(claims,self.key,algorithm='RS256',headers={'kid':'test'})
        keys=types.SimpleNamespace(get_signing_key_from_jwt=lambda _:types.SimpleNamespace(key=self.key.public_key()))
        with patch.object(sso,'metadata'),patch.object(sso,'_keys',keys):return sso.verify_token(token)
    def test_signature_audience_issuer_expiry_and_character(self):
        self.assertEqual(self.verify(self.claims())['character_id'],123)
        for field,value in [('iss','https://evil.invalid'),('aud',['other','EVE Online']),
            ('aud',[sso.CLIENT_ID]),('exp',int(time.time())-600),('sub','CORPORATION:EVE:123'),('owner','')]:
            with self.subTest(field=field,value=value),self.assertRaises((sso.InvalidAuth,jwt.PyJWTError)):
                self.verify(dict(self.claims(),**{field:value}))
        with self.assertRaises(jwt.MissingRequiredClaimError):
            self.verify({k:v for k,v in self.claims().items() if k!='owner'})
        unsigned=jwt.encode(self.claims(),key='',algorithm='none')
        with patch.object(sso,'metadata'),self.assertRaises(sso.InvalidAuth):sso.verify_token(unsigned)
        forged=jwt.encode(self.claims(),rsa.generate_private_key(public_exponent=65537,key_size=2048),algorithm='RS256')
        keys=types.SimpleNamespace(get_signing_key_from_jwt=lambda _:types.SimpleNamespace(key=self.key.public_key()))
        with patch.object(sso,'metadata'),patch.object(sso,'_keys',keys),self.assertRaises(jwt.InvalidSignatureError):sso.verify_token(forged)

@unittest.skipUnless(base.DSN,'Requires disposable PostgreSQL socket')
class SSODatabaseTests(unittest.TestCase):
    setUpClass=classmethod(base.PostgreSQLTests.setUpClass.__func__)
    setUp=base.PostgreSQLTests.setUp
    rows=base.PostgreSQLTests.rows
    def login(self,character=123,name='Test Pilot',owner=None,owner_hash='original'):
        proof=secrets.token_urlsafe(32)
        state=sso.begin('device',owner,sso.digest(proof))
        with patch.object(sso,'metadata',return_value={'token_endpoint':'https://login.eveonline.com/token'}),\
             patch.object(sso,'json_request',return_value={'access_token':'not-stored','refresh_token':'not-stored'}),\
             patch.object(sso,'verify_token',return_value=dict(character_id=character,name=name,owner_hash=owner_hash)):
            self.assertEqual(sso.callback(state,'one-use-code'),name)
            with self.assertRaises(sso.InvalidAuth):sso.callback(state,'one-use-code')
        return sso.poll(state,proof)
    def test_pkce_hashed_state_proof_and_single_use_session(self):
        proof=secrets.token_urlsafe(32);state=sso.begin('device',None,sso.digest(proof))
        row=self.rows('SELECT digest,verifier,proof_digest FROM devencour.collector_oauth')[0]
        self.assertEqual(row[0],sso.digest(state));self.assertNotEqual(row[0],state)
        with patch.object(sso,'metadata',return_value={'authorization_endpoint':'https://login.eveonline.com/authorize'}):
            query=parse_qs(urlsplit(sso.authorize_url(state)).query)
        challenge=base64.urlsafe_b64encode(hashlib.sha256(row[1].encode()).digest()).decode().rstrip('=')
        self.assertEqual(query['code_challenge'],[challenge]);self.assertEqual(query['code_challenge_method'],['S256'])
        self.assertEqual(query['redirect_uri'],[sso.CALLBACK]);self.assertNotIn('client_secret',query)
        with self.assertRaises(sso.InvalidAuth):sso.poll(state,secrets.token_urlsafe(32))
        self.assertEqual(sso.poll(state,proof),{'status':'pending'})
        result=self.login();token=result['token'];owner=sso.session_owner(token,'device')
        self.assertLess(owner,0);self.assertEqual(result['characters'],[dict(character_id=123,name='Test Pilot')])
        saved=self.rows('SELECT digest FROM devencour.collector_sessions')[0][0]
        self.assertEqual(saved,sso.digest(token));self.assertNotEqual(saved,token)
        self.assertNotIn('not-stored',str(self.rows('SELECT * FROM devencour.collector_oauth')))
        self.assertIsNone(sso.session_owner('evt_'+'a'*43))
        sso.revoke_session(token);self.assertIsNone(sso.session_owner(token))
    def test_multiple_characters_relogin_and_transfer(self):
        first=self.login();owner=sso.session_owner(first['token'])
        again=self.login();self.assertEqual(sso.session_owner(again['token']),owner)
        added=self.login(456,'Second Pilot',owner=owner)
        self.assertEqual(len(added['characters']),2)
        transferred=self.login(owner_hash='new-owner')
        self.assertNotEqual(sso.session_owner(transferred['token']),owner)
        self.assertEqual(sso.characters(owner),[dict(character_id=456,name='Second Pilot')])
        with self.assertRaises(sso.InvalidAuth):sso.authorize_records(owner,base.encoded([base.event()]),False)
    def test_intake_validates_entire_batch_before_writing_and_keeps_peers(self):
        result=self.login();token=result['token']
        app=FastAPI();app.include_router(base.routes.router);app.include_router(auth_routes.router)
        original=base.event();bad=dict(base.event(2),character_id=456,observer='Other Pilot')
        def post(client,records,path='/collector/combat-events'):
            body=base.encoded(records,path.endswith('death-summaries'))
            return client.post(path,content=body,headers={'Authorization':'Bearer '+token,'Idempotency-Key':hashlib.sha256(body).hexdigest()})
        with TestClient(app,headers={'X-EVEOSINT-Companion-Version':'021'}) as client:
            self.assertEqual(post(client,[original,bad]).status_code,403)
            self.assertEqual(self.rows('SELECT count(*) FROM devencour.raw_events'),[(0,)])
            self.assertEqual(post(client,[original]).status_code,200)
            self.assertEqual(self.rows("SELECT payload->'source'->>'name' FROM devencour.raw_events"),[('Test Logi',)])
            self.assertEqual(post(client,base.summary(),'/collector/death-summaries').status_code,200)
            self.assertEqual(post(client,dict(base.summary(3),character_id=456),'/collector/death-summaries').status_code,403)
            self.assertEqual(client.get('/collector/status',headers={'Authorization':'Bearer '+token}).json()['characters'],result['characters'])
            self.assertEqual(client.get('/collector/status',headers={'Authorization':'Bearer evt_'+'a'*43}).status_code,401)
            for path in ['/auth/eve','/auth/eve/login','/auth/eve/account']:
                self.assertEqual(client.get(path).status_code,404)
            self.assertEqual(client.post('/collector/auth/logout',headers={'Authorization':'Bearer '+token}).status_code,200)
            self.assertEqual(post(client,[original]).status_code,401)
    def test_browser_state_cookie_and_proof_bind_the_device(self):
        app=FastAPI();app.include_router(auth_routes.router)
        proof=secrets.token_urlsafe(32)
        with TestClient(app,base_url=sso.ORIGIN,headers={'X-EVEOSINT-Companion-Version':'021'}) as client:
            self.assertEqual(client.post('/collector/auth/start',json={'proof_digest':123}).status_code,400)
            r=client.post('/collector/auth/start',json={'proof_digest':sso.digest(proof)})
            self.assertEqual(r.status_code,200);state=r.json()['state']
            with patch.object(sso,'metadata',return_value={'authorization_endpoint':'https://login.eveonline.com/authorize'}):
                redirect=client.get('/auth/eve/device/start/'+state,follow_redirects=False)
            self.assertEqual(redirect.status_code,303);self.assertIn('HttpOnly',redirect.headers['set-cookie'])
            client.cookies.clear()
            with patch.object(sso,'callback',side_effect=AssertionError('Missing browser proof')):
                self.assertIn('cancelled',client.get('/auth/eve/callback',params={'state':state,'code':'test'}).text)
            client.cookies.set(sso.STATE_COOKIE,state)
            with patch.object(sso,'callback',return_value='<Pilot>'):
                r=client.get('/auth/eve/callback',params={'state':state,'code':'test'})
                self.assertIn('&lt;Pilot&gt;',r.text)
                self.assertNotIn('test_session',r.headers.get('set-cookie',''))
            self.assertEqual(client.post('/collector/auth/poll',json={'state':state,'proof':None}).status_code,403)
            base.store.MAINTENANCE.touch()
            with patch.object(sso,'begin',side_effect=AssertionError('maintenance')):
                self.assertEqual(client.post('/collector/auth/start',json={}).status_code,503)

class AuditTests(unittest.TestCase):
    def test_audit_kept_without_oauth_credentials(self):
        fake=types.ModuleType(base.f.PACKAGE+'.audit');fake.audit_log=lambda *a,**k:None
        with patch.dict(sys.modules,{fake.__name__:fake}):audit=base.f.load('audit_middleware')
        for path,query in [('/auth/eve/callback',b'code=SECRET_CODE&state=SECRET_STATE'),('/auth/eve/device/start/SECRET_STATE',b'')]:
            request=Request(dict(type='http',method='GET',path=path,query_string=query,headers=[]))
            async def next_response(_):return Response(status_code=200)
            with patch.object(audit,'get_current_user',return_value={'id':1,'username':'Admin'}),patch.object(audit,'audit_log') as log:
                asyncio.run(audit.audit_page_view_middleware(request,next_response))
                self.assertEqual(log.call_count,1)
                self.assertNotIn('SECRET',str(log.call_args.kwargs))
