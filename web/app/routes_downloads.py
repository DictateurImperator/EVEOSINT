"""One Downloads page shared by authenticated and public visitors."""
from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import FileResponse
from .auth import require_login
from .layout import app_context
from .main_objects import templates
from . import companion_release as release

router = APIRouter()


@router.get('/downloads')
@router.get('/public/downloads')
def downloads(request: Request):
    user = require_login(request)
    if user and not request.url.path.startswith('/public/'):
        context = app_context(request=request, user=user, title='EVEOSINT · Downloads',
                              active_module='downloads', active_menu_key='downloads')
    else:
        from .routes_public_pages import _public_layout
        from . import public_pages
        context = _public_layout(request, public_pages.settings())
    context.update(title='EVEOSINT · Downloads', companion_version=release.VERSION,
                   companion_filename=release.FILENAME, companion_sha256=release.SHA256,
                   companion_download='/downloads/windows/'+release.FILENAME)
    return templates.TemplateResponse(request=request, name='downloads.html', context=context,
                                      headers={'Cache-Control': 'no-store', 'Vary': 'Cookie'})


@router.get('/downloads/windows/{filename}')
def windows_download(filename: str):
    if filename != release.FILENAME or not release.BINARY.is_file():
        raise HTTPException(404)
    return FileResponse(release.BINARY, filename=release.FILENAME,
                        media_type='application/vnd.microsoft.portable-executable',
                        headers={'Cache-Control': 'public, max-age=86400, immutable',
                                 'X-Content-Type-Options': 'nosniff'})
