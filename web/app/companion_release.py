"""Public Companion release information and collector compatibility gate."""
from pathlib import Path
import re
from fastapi.responses import JSONResponse

VERSION = '020'
MINIMUM_VERSION = '020'
FILENAME = f'EVEOSINT-Companion-{VERSION}.exe'
BINARY = Path(__file__).resolve().parents[1] / 'static' / 'companion' / FILENAME
DOWNLOAD_PAGE = 'https://www.eveosint.com/public/downloads'
HEADER = 'X-EVEOSINT-Companion-Version'
# Updated alongside the built, versioned download asset.
SHA256 = '4f12f45c87df70657f6bb7acf25494a664ed00900783d6117f99c0a7086b404c'


def require_version(request):
    value = request.headers.get(HEADER, '')
    if not re.fullmatch(r'[0-9]{3}', value) or not int(MINIMUM_VERSION) <= int(value) <= int(VERSION):
        return JSONResponse(dict(status='upgrade_required', companion_version=VERSION,
            minimum_companion_version=MINIMUM_VERSION, download_url=DOWNLOAD_PAGE,
            message='Update EVEOSINT Companion before sending data.'), status_code=426,
            headers={'Cache-Control': 'no-store'})
    return None


def metadata():
    return dict(companion_version=VERSION, minimum_companion_version=MINIMUM_VERSION,
                download_url=DOWNLOAD_PAGE)
