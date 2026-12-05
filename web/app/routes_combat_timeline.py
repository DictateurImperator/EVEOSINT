"""Admin-only timeline and authenticated, bounded desktop collector intake."""
import zlib
from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import JSONResponse
from starlette.concurrency import run_in_threadpool
from .auth import require_login, require_permission_or_redirect
from .main_objects import templates
from . import combat_timeline as store
from . import combat_killmail_links as links
from .eve_sso import authorize_records, InvalidAuth
from .companion_release import require_version, metadata as companion_metadata

router = APIRouter()


def admin(request, permission='admin.jobs.view'):
    user = require_login(request)
    redirect = require_permission_or_redirect(user, permission)
    return user, redirect


@router.get('/admin/debug/combat/events')
def events(request: Request, observer: str='', kind: str='', before: str='', date_from: str='', date_to: str=''):
    user, redirect = admin(request)
    if redirect: return redirect
    try: payload=links.attach_links(store.timeline(observer,kind,before,date_from,date_to))
    except ValueError: raise HTTPException(400, 'Invalid timeline filter')
    return JSONResponse(payload,headers={'Cache-Control':'no-store'})


def active_collector(token):
    from .eve_sso import session_owner
    return session_owner(token, 'device')


@router.get('/admin/debug/combat/killmails')
def killmails(request: Request, observer: str='', page: int=1, date_from: str='', date_to: str='', month: str='', side: str='both', killmail_id: str=''):
    user, redirect = admin(request)
    if redirect: return redirect
    try:
        payload=links.report(observer,page,date_from,date_to,month,side,killmail_id)
        kb=links.killboard_page(payload,side)
        payload['html']=templates.env.get_template('entity_killmails_fragment.html').render(killmail_page=kb,killmail_public=False)
    except ValueError: raise HTTPException(400, 'Invalid observer')
    return JSONResponse(payload,headers={'Cache-Control':'no-store'})


@router.post('/admin/debug/combat/recalculate')
def recalculate(request: Request):
    user, redirect = admin(request, 'admin.jobs.run')
    if redirect: return redirect
    from . import combat_support
    if store.MAINTENANCE.exists(): return maintenance_response()
    if not combat_support.start(): raise HTTPException(409,'A recalculation is already running.')
    return JSONResponse({'status':'running'},status_code=202,headers={'Cache-Control':'no-store'})


@router.get('/admin/debug/combat/recalculate')
def recalculation_status(request: Request):
    user, redirect = admin(request)
    if redirect: return redirect
    from .combat_support import status
    return JSONResponse(status(),headers={'Cache-Control':'no-store'})


@router.get('/admin/debug/combat/replays')
def replay_list(request: Request):
    user, redirect = admin(request)
    if redirect: return redirect
    return JSONResponse({'requests':store.replay_requests(user['id'])},headers={'Cache-Control':'no-store'})


@router.post('/admin/debug/combat/replays')
async def replay_create(request: Request):
    user, redirect = admin(request,'admin.jobs.run')
    if redirect: return redirect
    try:
        p=await request.json()
        ident=await run_in_threadpool(store.request_replay,user['id'],p['date_from'],p['date_to'],p.get('character_id'))
    except store.Maintenance: return maintenance_response()
    except (ValueError,KeyError,TypeError): raise HTTPException(400,'Invalid replay period')
    return JSONResponse({'id':ident},headers={'Cache-Control':'no-store'})


@router.delete('/admin/debug/combat/replays/{request_id}')
def replay_cancel(request: Request,request_id: int):
    user, redirect = admin(request,'admin.jobs.run')
    if redirect: return redirect
    try: store.cancel_replay(user['id'],request_id)
    except store.Maintenance: return maintenance_response()
    return JSONResponse({'status':'cancelled'})


def maintenance_response():
    return JSONResponse({'status':'paused'},status_code=503,
        headers={'Cache-Control':'no-store','Retry-After':'5','X-EVEOSINT-Maintenance':'1'})


@router.get('/collector/status')
async def collector_status(request: Request):
    if store.MAINTENANCE.exists(): return maintenance_response()
    auth=request.headers.get('authorization','')
    owner=await run_in_threadpool(active_collector,auth[7:]) if auth.startswith('Bearer ') else None
    if owner is None: raise HTTPException(401)
    upgrade=require_version(request)
    if upgrade is not None: return upgrade
    requests=await run_in_threadpool(store.replay_requests,owner)
    from .eve_sso import characters
    allowed=await run_in_threadpool(characters,owner)
    return JSONResponse({'version':2,'status':'ready','characters':allowed,'replay_requests':requests,**companion_metadata()},headers={'Cache-Control':'no-store'})


@router.post('/collector/combat-events')
@router.post('/collector/death-summaries')
async def collect(request: Request):
    if store.MAINTENANCE.exists(): return maintenance_response()
    auth=request.headers.get('authorization','')
    if not auth.startswith('Bearer '): raise HTTPException(401)
    owner=await run_in_threadpool(active_collector, auth[7:])
    if owner is None: raise HTTPException(401)
    upgrade=require_version(request)
    if upgrade is not None: return upgrade
    body=bytearray()
    encoding=request.headers.get('content-encoding','identity').lower()
    if encoding not in ('identity','gzip'): raise HTTPException(415)
    decoder=zlib.decompressobj(16+zlib.MAX_WBITS) if encoding=='gzip' else None
    wire_size=0
    try:
        async for chunk in request.stream():
            if store.MAINTENANCE.exists(): return maintenance_response()
            wire_size+=len(chunk)
            if wire_size>store.MAX_BODY: raise HTTPException(413)
            body.extend(decoder.decompress(chunk,store.MAX_BODY+1-len(body)) if decoder else chunk)
            if len(body)>store.MAX_BODY or (decoder and decoder.unconsumed_tail): raise HTTPException(413)
        if decoder and (not decoder.eof or decoder.unused_data): raise ValueError('Invalid gzip')
        await run_in_threadpool(authorize_records,owner,bytes(body),request.url.path.endswith('/death-summaries'))
        ack=await run_in_threadpool(store.receive,owner,bytes(body),request.headers.get('idempotency-key',''),request.url.path.endswith('/death-summaries'))
    except store.Maintenance: return maintenance_response()
    except InvalidAuth: raise HTTPException(403,'Character not authorized')
    except store.EventConflict: raise HTTPException(409,'Conflicting observation')
    except (ValueError,UnicodeError,zlib.error): raise HTTPException(422,'Invalid telemetry batch')
    return JSONResponse(ack,headers={'Cache-Control':'no-store'})


@router.get('/admin/debug/combat/kill/{killmail_id}')
def killmail_test(request: Request, killmail_id: int):
    user, redirect = admin(request)
    if redirect: return redirect
    from .routes_entities import kill_profile
    response=kill_profile(request,killmail_id)
    if not hasattr(response,'context'): return response
    from .combat_healing import get_support
    # Keep experimental annotations off the standard handler and its data object.
    killmail=response.context.get('killmail')
    if killmail: killmail=dict(killmail)
    support=get_support(killmail)
    return templates.TemplateResponse(request=request,name='killmail_detail.html',
        context=dict(response.context,killmail=killmail,combat_debug=True,**support))
