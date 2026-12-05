"""CCP PKCE and character-scoped Companion sessions. No CCP secret or refresh storage."""
import base64
import hashlib
import hmac
import json
import re
import secrets
import threading
import time
from urllib.parse import urlencode, urlsplit
from urllib.request import Request, urlopen

import jwt
from psycopg2.extras import RealDictCursor
from . import combat_timeline as store

CLIENT_ID = '0835cd05a5cd4786a91af6df68ef2e0b'
ORIGIN = 'https://www.eveosint.com'
CALLBACK = ORIGIN + '/auth/eve/callback'
METADATA = 'https://login.eveonline.com/.well-known/oauth-authorization-server'
STATE_COOKIE = 'eveosint_eve_state'
TOKEN = re.compile(r'^evc_[A-Za-z0-9_-]{43}$')
STATE = re.compile(r'^[A-Za-z0-9_-]{43}$')
_metadata = None
_keys = None
_until = 0
_metadata_lock = threading.Lock()


class InvalidAuth(ValueError):
    pass


def digest(value):
    return hashlib.sha256(value.encode()).hexdigest()


def json_request(url, data=None):
    req = Request(url, data=data, headers={'Accept': 'application/json',
        'User-Agent': 'EVEOSINT-Companion-SSO/1',
        **({'Content-Type': 'application/x-www-form-urlencoded'} if data is not None else {})})
    with urlopen(req, timeout=8) as response:
        body = response.read(1024*1024+1)
    if len(body)>1024*1024:
        raise InvalidAuth('SSO response too large')
    return json.loads(body)


def metadata():
    global _metadata, _keys, _until
    with _metadata_lock:
        if _metadata is None or time.monotonic()>=_until:
            data=json_request(METADATA)
            for field in ('authorization_endpoint','token_endpoint','jwks_uri'):
                url=urlsplit(data[field])
                if url.scheme!='https' or url.hostname!='login.eveonline.com' or url.username or url.port not in (None,443):
                    raise InvalidAuth('Invalid CCP discovery')
            _metadata=data
            _keys=jwt.PyJWKClient(data['jwks_uri'], lifespan=300, timeout=8)
            _until=time.monotonic()+300
        return _metadata


def verify_token(token):
    metadata()
    header=jwt.get_unverified_header(token)
    if header.get('alg') not in ('RS256','ES256'):
        raise InvalidAuth('Invalid signing algorithm')
    key=_keys.get_signing_key_from_jwt(token)
    claims=jwt.decode(token,key.key,algorithms=['RS256','ES256'],audience=CLIENT_ID,
        options={'require':['exp','iat','iss','aud','sub','name','owner']},leeway=15)
    if claims['iss'] not in ('login.eveonline.com','https://login.eveonline.com','https://login.eveonline.com/'):
        raise InvalidAuth('Invalid issuer')
    if not isinstance(claims['aud'],list) or 'EVE Online' not in claims['aud']:
        raise InvalidAuth('Invalid audience')
    match=re.fullmatch(r'CHARACTER:EVE:([1-9][0-9]{0,12})',claims['sub'])
    if not match or not isinstance(claims['owner'],str) or not claims['owner'] or len(claims['owner'])>256:
        raise InvalidAuth('Invalid identity')
    store.text(claims['name'],128,False)
    return dict(character_id=int(match[1]),name=claims['name'],owner_hash=claims['owner'])


def session_owner(token, kind=None):
    if not isinstance(token,str) or not TOKEN.fullmatch(token):
        return None
    with store.connection() as conn,conn.cursor() as cur:
        cur.execute('''SELECT owner FROM devencour.collector_sessions
            WHERE digest=%s AND expires_at>clock_timestamp() AND (%s IS NULL OR kind=%s)''',
            (digest(token),kind,kind))
        row=cur.fetchone()
    return row[0] if row else None


def characters(owner):
    with store.connection() as conn,conn.cursor(cursor_factory=RealDictCursor) as cur:
        cur.execute('SELECT character_id,name FROM devencour.collector_identities WHERE owner=%s ORDER BY name',(owner,))
        return [dict(row) for row in cur.fetchall()]


def new_session(cur,owner,kind):
    token='evc_'+secrets.token_urlsafe(32)
    cur.execute('''INSERT INTO devencour.collector_sessions(digest,owner,kind,expires_at)
        VALUES(%s,%s,%s,clock_timestamp()+interval '30 days')''',(digest(token),owner,kind))
    return token


def begin(kind,owner=None,proof_digest=None):
    store.check_writing()
    if kind!='device' or not isinstance(proof_digest,str) or not store.HEX.fullmatch(proof_digest):
        raise InvalidAuth('Invalid connection request')
    state=secrets.token_urlsafe(32)
    verifier=secrets.token_urlsafe(32)
    with store.connection() as conn,conn.cursor() as cur:
        cur.execute('DELETE FROM devencour.collector_oauth WHERE expires_at<clock_timestamp()')
        cur.execute('DELETE FROM devencour.collector_sessions WHERE expires_at<clock_timestamp()')
        cur.execute('SELECT count(*) FROM devencour.collector_oauth')
        if cur.fetchone()[0]>=5000:
            raise InvalidAuth('Too many pending connections')
        cur.execute('''INSERT INTO devencour.collector_oauth(digest,verifier,proof_digest,owner,kind)
            VALUES(%s,%s,%s,%s,%s)''',(digest(state),verifier,proof_digest,owner,kind))
    return state


def authorize_url(state):
    if not STATE.fullmatch(state):
        raise InvalidAuth('Invalid state')
    with store.connection() as conn,conn.cursor() as cur:
        cur.execute('''SELECT verifier FROM devencour.collector_oauth
            WHERE digest=%s AND expires_at>clock_timestamp() AND status='pending' ''',(digest(state),))
        row=cur.fetchone()
    if not row:
        raise InvalidAuth('Expired connection')
    challenge=base64.urlsafe_b64encode(hashlib.sha256(row[0].encode()).digest()).decode().rstrip('=')
    return metadata()['authorization_endpoint']+'?'+urlencode(dict(response_type='code',client_id=CLIENT_ID,
        redirect_uri=CALLBACK,state=state,scope='',code_challenge=challenge,code_challenge_method='S256'))


def callback(state,code):
    store.check_writing()
    if not STATE.fullmatch(state) or not isinstance(code,str) or not 1<=len(code)<=4096:
        raise InvalidAuth('Invalid callback')
    with store.connection() as conn,conn.cursor(cursor_factory=RealDictCursor) as cur:
        cur.execute('''UPDATE devencour.collector_oauth SET status='processing'
            WHERE digest=%s AND status='pending' AND expires_at>clock_timestamp() RETURNING *''',(digest(state),))
        flow=cur.fetchone()
    if not flow:
        raise InvalidAuth('Expired or used connection')
    payload=urlencode(dict(grant_type='authorization_code',code=code,client_id=CLIENT_ID,
        redirect_uri=CALLBACK,code_verifier=flow['verifier'])).encode()
    identity=verify_token(json_request(metadata()['token_endpoint'],payload)['access_token'])
    # Never store CCP access/refresh tokens. The local session has no ESI privileges.
    store.check_writing()
    with store.connection() as conn,conn.cursor() as cur:
        # Serializes concurrent first logins for the same character.
        cur.execute('SELECT pg_advisory_xact_lock(%s)',(identity['character_id'],))
        cur.execute('SELECT owner,owner_hash FROM devencour.collector_identities WHERE character_id=%s FOR UPDATE',
            (identity['character_id'],))
        previous=cur.fetchone()
        owner=flow['owner']
        if owner is None and previous and hmac.compare_digest(previous[1].encode(),identity['owner_hash'].encode()):
            owner=previous[0]
        if owner is None:
            cur.execute('INSERT INTO devencour.collector_accounts DEFAULT VALUES RETURNING owner')
            owner=cur.fetchone()[0]
        cur.execute('''INSERT INTO devencour.collector_identities(character_id,owner,owner_hash,name)
            VALUES(%s,%s,%s,%s) ON CONFLICT(character_id) DO UPDATE SET
            owner=excluded.owner,owner_hash=excluded.owner_hash,name=excluded.name,verified_at=clock_timestamp()''',
            (identity['character_id'],owner,identity['owner_hash'],identity['name']))
        cur.execute('UPDATE devencour.collector_oauth SET status=%s,result_owner=%s,verifier=%s WHERE digest=%s',
            ('complete',owner,'',digest(state)))
    return identity['name']


def poll(state,proof):
    store.check_writing()
    if not isinstance(state,str) or not isinstance(proof,str) or not STATE.fullmatch(state) or not STATE.fullmatch(proof):
        raise InvalidAuth('Invalid device proof')
    with store.connection() as conn,conn.cursor(cursor_factory=RealDictCursor) as cur:
        cur.execute('SELECT * FROM devencour.collector_oauth WHERE digest=%s AND expires_at>clock_timestamp() FOR UPDATE',
            (digest(state),))
        flow=cur.fetchone()
        if not flow or flow['kind']!='device' or not hmac.compare_digest(flow['proof_digest'],digest(proof)):
            raise InvalidAuth('Invalid device proof')
        if flow['status']!='complete':
            return dict(status='pending')
        token=new_session(cur,flow['result_owner'],'device')
        cur.execute('DELETE FROM devencour.collector_oauth WHERE digest=%s',(digest(state),))
    return dict(status='connected',token=token,characters=characters(flow['result_owner']))


def revoke_session(token):
    with store.connection() as conn,conn.cursor() as cur:
        cur.execute('DELETE FROM devencour.collector_sessions WHERE digest=%s',(digest(token),))


def authorize_records(owner,body,summary):
    records=[store.validate_summary(store.parse_json(body))] if summary else [
        store.validate_event(store.parse_json(line)) for line in body.splitlines() if line.strip()]
    allowed={r['character_id']:r['name'].casefold() for r in characters(owner)}
    for row in records:
        name=row['character_name'] if summary else row['observer']
        if allowed.get(row['character_id'])!=name.casefold():
            raise InvalidAuth('Character not authorized')
