"""SSO for the Companion only: never grants website/Admin permissions."""
import hmac
from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import RedirectResponse, JSONResponse
from . import eve_sso as sso
from . import combat_timeline as store
from .main_objects import templates
from .companion_release import require_version

router=APIRouter()
HEADERS={'Cache-Control':'no-store','Referrer-Policy':'no-referrer'}


def page(request,**context):
    return templates.TemplateResponse(request=request,name='companion_account.html',
        context=dict(title='EVEOSINT Companion',show_app_layout=False,**context),headers=HEADERS)


def set_state(response,state):
    response.set_cookie(sso.STATE_COOKIE,state,max_age=600,secure=True,httponly=True,samesite='lax',path='/auth/eve')
    return response


@router.get('/auth/eve/device/start/{state}')
def device_start(request: Request,state: str):
    if store.MAINTENANCE.exists():
        raise HTTPException(503)
    try:
        url=sso.authorize_url(state)
    except sso.InvalidAuth:
        raise HTTPException(400)
    return set_state(RedirectResponse(url,303,headers=HEADERS),state)


@router.get('/auth/eve/callback')
def callback(request: Request,state: str='',code: str='',error: str=''):
    cookie=request.cookies.get(sso.STATE_COOKIE,'')
    if not sso.STATE.fullmatch(state) or not hmac.compare_digest(state,cookie) or error:
        return page(request,connected=False,characters=[],message='Connection cancelled or expired. Please start again.')
    if store.MAINTENANCE.exists():
        raise HTTPException(503)
    try:
        name=sso.callback(state,code)
    except Exception:
        # Never log authorization codes, CCP tokens or their error responses.
        response=page(request,connected=False,characters=[],message='CCP connection failed or expired. Please start again.')
    else:
        response=page(request,message=f'{name} authenticated. You can return to the Windows application.')
    response.delete_cookie(sso.STATE_COOKIE,path='/auth/eve',secure=True,httponly=True,samesite='lax')
    return response


async def small_json(request):
    body=bytearray()
    async for chunk in request.stream():
        body.extend(chunk)
        if len(body)>4096: raise HTTPException(413)
    try:
        data=store.parse_json(bytes(body))
        if not isinstance(data,dict): raise ValueError()
        return data
    except (ValueError,UnicodeError):
        raise HTTPException(400)


@router.post('/collector/auth/start')
async def device_begin(request: Request):
    from starlette.concurrency import run_in_threadpool
    if store.MAINTENANCE.exists(): raise HTTPException(503)
    upgrade=require_version(request)
    if upgrade is not None: return upgrade
    data=await small_json(request)
    auth=request.headers.get('authorization','')
    identity=await run_in_threadpool(sso.session_owner,auth[7:],'device') if auth.startswith('Bearer ') else None
    if auth and identity is None: raise HTTPException(401)
    try:
        state=await run_in_threadpool(sso.begin,'device',identity,data.get('proof_digest'))
    except store.Maintenance:
        raise HTTPException(503)
    except sso.InvalidAuth:
        raise HTTPException(400)
    return JSONResponse(dict(state=state,authorization_url=sso.ORIGIN+'/auth/eve/device/start/'+state),headers=HEADERS)


@router.post('/collector/auth/poll')
async def device_poll(request: Request):
    from starlette.concurrency import run_in_threadpool
    if store.MAINTENANCE.exists(): raise HTTPException(503)
    upgrade=require_version(request)
    if upgrade is not None: return upgrade
    data=await small_json(request)
    try:
        result=await run_in_threadpool(sso.poll,data.get('state',''),data.get('proof',''))
    except store.Maintenance:
        raise HTTPException(503)
    except (sso.InvalidAuth,TypeError):
        raise HTTPException(403)
    return JSONResponse(result,headers=HEADERS)


@router.post('/collector/auth/logout')
def device_logout(request: Request):
    if store.MAINTENANCE.exists(): raise HTTPException(503)
    auth=request.headers.get('authorization','')
    if not auth.startswith('Bearer ') or sso.session_owner(auth[7:],'device') is None:
        raise HTTPException(401)
    sso.revoke_session(auth[7:])
    return JSONResponse({'status':'disconnected'},headers=HEADERS)
